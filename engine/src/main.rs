mod capture;
mod input;
mod rtc;

use std::{
    collections::VecDeque,
    net::Ipv4Addr,
    sync::{
        Arc, LazyLock,
        atomic::{AtomicBool, Ordering},
    },
    time::{Duration, Instant},
};

use anyhow::{Context, Result, bail, ensure};
use axum::{
    Router,
    extract::{
        State, WebSocketUpgrade,
        ws::{Message, WebSocket},
    },
    http::{HeaderMap, StatusCode, Uri, header},
    response::{Html, IntoResponse, Response},
    routing::get,
    serve::ListenerExt,
};
use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD};
use bytes::Bytes;
use futures_util::{SinkExt, StreamExt};
use serde::Deserialize;
use subtle::ConstantTimeEq;
use tokio::{
    net::TcpListener,
    sync::{Notify, Semaphore, mpsc},
    time::{interval, timeout},
};

const USAGE: &str = "desk-rs [--port 0] [--origin https://host] [--fps 60] [--bitrate 12000]\n\
                     Ports 0–65535 (0 chooses a free loopback port). FPS 1–120. Bitrate 500–100000 kbps.\n\
                     Keep the entire URL private. Anyone with it can control your X11 desktop.";
const SIGNAL_LIMIT: usize = 64 * 1024;
const INPUT_LIMIT: usize = 2048;

static TRACE: LazyLock<Option<Instant>> =
    LazyLock::new(|| (std::env::var("DESK_TRACE").as_deref() == Ok("1")).then(Instant::now));

fn trace_enabled() -> bool {
    TRACE.is_some()
}

fn trace_us(at: Instant) -> u64 {
    TRACE.map_or(0, |epoch| {
        at.saturating_duration_since(epoch).as_micros() as u64
    })
}

#[derive(Debug)]
struct Options {
    port: u16,
    origin: Option<String>,
    fps: u32,
    bitrate: u32,
}

impl Options {
    fn parse(args: impl Iterator<Item = String>) -> Result<Self> {
        let mut options = Self {
            port: 0,
            origin: None,
            fps: 60,
            bitrate: 12000,
        };
        let mut seen = std::collections::HashSet::new();
        let mut args = args;
        while let Some(arg) = args.next() {
            let (key, value) = match arg.split_once('=') {
                Some((key, value)) => (key, value.to_owned()),
                None => (arg.as_str(), args.next().context(USAGE)?),
            };
            ensure!(seen.insert(key.to_owned()), "duplicate option");
            match key {
                "--port" => options.port = value.parse().context("invalid port")?,
                "--fps" => options.fps = value.parse().context("invalid fps")?,
                "--bitrate" => options.bitrate = value.parse().context("invalid bitrate")?,
                "--origin" => {
                    let uri: Uri = value.parse().context("invalid origin")?;
                    let authority = uri.authority().context("missing origin host")?;
                    ensure!(
                        uri.scheme_str() == Some("https")
                            && !authority.as_str().contains('@')
                            && !authority.host().is_empty()
                            && value.strip_suffix('/').unwrap_or(&value)
                                == format!("https://{authority}")
                            && (authority.as_str() == authority.host()
                                || uri.port_u16().is_some_and(|n| n > 0)),
                        "expected a bare HTTPS origin"
                    );
                    let name = if uri.port_u16() == Some(443) {
                        authority.host()
                    } else {
                        authority.as_str()
                    };
                    options.origin = Some(format!("https://{}", name.to_ascii_lowercase()));
                }
                _ => bail!(USAGE),
            }
        }
        ensure!((1..=120).contains(&options.fps), "fps must be 1–120");
        ensure!(
            (500..=100000).contains(&options.bitrate),
            "bitrate must be 500–100000 kbps"
        );
        Ok(options)
    }
}

struct Server {
    origin: String,
    token: String,
    options: Options,
    slot: Semaphore,
}

impl Server {
    fn accepts(&self, headers: &HeaderMap, websocket: bool) -> bool {
        let host = self.origin.split_once("://").unwrap().1;
        let mut origins = headers.get_all(header::ORIGIN).iter();
        let mut hosts = headers.get_all(header::HOST).iter();
        hosts.next().is_some_and(|h| h == host)
            && hosts.next().is_none()
            && origins
                .next()
                .map_or(!websocket, |v| v == self.origin.as_str())
            && origins.next().is_none()
    }
}

#[tokio::main(worker_threads = 2)]
async fn main() -> Result<()> {
    let args = std::env::args().skip(1).collect::<Vec<_>>();
    if args.len() == 1 && matches!(args.first().map(String::as_str), Some("-h" | "--help")) {
        println!("{USAGE}");
        return Ok(());
    }
    let options = Options::parse(args.into_iter())?;
    let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, options.port)).await?;
    let origin = options
        .origin
        .clone()
        .unwrap_or(format!("http://{}", listener.local_addr()?));
    let token = URL_SAFE_NO_PAD.encode(rand::random::<[u8; 24]>());
    println!("{origin}/#{token}");
    let state = Arc::new(Server {
        origin,
        token,
        options,
        slot: Semaphore::new(1),
    });
    let app = Router::new()
        .route("/", get(index))
        .route("/ws", get(upgrade))
        .with_state(state);
    axum::serve(
        listener.tap_io(|tcp| {
            let _ = tcp.set_nodelay(true);
        }),
        app,
    )
    .await?;
    Ok(())
}

async fn index(State(server): State<Arc<Server>>, headers: HeaderMap) -> Response {
    if !server.accepts(&headers, false) {
        return StatusCode::FORBIDDEN.into_response();
    }
    ([
        (header::CACHE_CONTROL, "private, no-store"),
        (header::X_FRAME_OPTIONS, "DENY"),
        (header::REFERRER_POLICY, "no-referrer"),
        (header::CONTENT_SECURITY_POLICY, "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self' ws: wss:; media-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'"),
    ], Html(include_str!("../viewer.html"))).into_response()
}

async fn upgrade(
    State(server): State<Arc<Server>>,
    headers: HeaderMap,
    ws: WebSocketUpgrade,
) -> Response {
    if !server.accepts(&headers, true) {
        return StatusCode::FORBIDDEN.into_response();
    }
    ws.write_buffer_size(0)
        .max_message_size(SIGNAL_LIMIT)
        .max_frame_size(SIGNAL_LIMIT)
        .on_upgrade(move |socket| session(server, socket))
}

#[derive(Deserialize, PartialEq, Debug, Clone, Copy)]
#[serde(rename_all = "lowercase")]
enum Mode {
    WebRtc,
    Ws,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Hello<'a> {
    token: &'a str,
    mode: Mode,
}

fn authenticate(expected: &str, raw: &str) -> Option<Mode> {
    let hello: Hello = serde_json::from_str(raw).ok()?;
    bool::from(expected.as_bytes().ct_eq(hello.token.as_bytes())).then_some(hello.mode)
}

async fn session(server: Arc<Server>, mut ws: WebSocket) {
    let mode = match timeout(Duration::from_secs(5), ws.recv()).await {
        Ok(Some(Ok(Message::Text(raw)))) => authenticate(&server.token, &raw),
        _ => None,
    };
    let Some(mode) = mode else {
        let _ = ws.send(Message::text(r#"{"error":"unauthorized"}"#)).await;
        return;
    };
    // Allow a reconnect to wait for its previous session to release held keys.
    let Ok(Ok(_slot)) = timeout(Duration::from_secs(1), server.slot.acquire()).await else {
        let _ = ws.send(Message::text(r#"{"error":"busy"}"#)).await;
        return;
    };
    let pointer = mode == Mode::WebRtc;
    let ready = serde_json::json!({
        "ready": true, "pointer": pointer, "packedHover": pointer, "trace": trace_enabled()
    });
    if ws.send(Message::text(ready.to_string())).await.is_err() {
        return;
    }
    let result = match mode {
        Mode::Ws => stream(&mut ws, &server.options, None).await,
        Mode::WebRtc => rtc::session(&mut ws, &server.options).await,
    };
    if result.is_err() {
        // Never echo secrets or SDP supplied by the viewer.
        let _ = timeout(
            Duration::from_secs(1),
            ws.send(Message::text(r#"{"error":"stream unavailable"}"#)),
        )
        .await;
    }
}

struct Controls {
    input: input::Sender,
    keyframe: Arc<AtomicBool>,
}

impl Controls {
    async fn send(&self, raw: &str, hover: bool) -> Result<()> {
        ensure!(raw.len() <= INPUT_LIMIT, "input too large");
        if !hover && raw == r#"{"keyframe":true}"# {
            self.keyframe.store(true, Ordering::Relaxed);
        } else {
            self.input.send(raw, hover).await?;
        }
        Ok(())
    }
}

// BloodDesk's MIT-licensed src/net.blood uses the excess over the best
// observed RTT to detect queues. Here, use WS control frames to measure
// transport progress. A terminating proxy may respond before the browser.
const WS_TIMEOUT: Duration = Duration::from_secs(10);
const MAX_FLIGHT: u64 = 48;

struct Flight {
    fps: u32,
    window: u64,
    sent: u64,
    acked: u64,
    pending: VecDeque<(u64, Instant)>,
    floor: Duration,
    slow_since: Option<Instant>,
    constrained: bool,
    reductions: u64,
}

impl Flight {
    fn new(fps: u32) -> Self {
        Self {
            fps,
            window: 12,
            sent: 0,
            acked: 0,
            pending: VecDeque::new(),
            floor: Duration::MAX,
            slow_since: None,
            constrained: false,
            reductions: 0,
        }
    }

    fn available(&self) -> bool {
        self.sent - self.acked < self.window
    }

    fn mark(&mut self, now: Instant) -> Option<Bytes> {
        self.sent += 1;
        if self.sent.is_multiple_of(2) && self.available() {
            return None;
        }
        self.pending.push_back((self.sent, now));
        Some(Bytes::copy_from_slice(&self.sent.to_be_bytes()))
    }

    fn stale(&self, now: Instant) -> bool {
        self.pending
            .front()
            .is_some_and(|(_, start)| now.saturating_duration_since(*start) >= WS_TIMEOUT)
    }

    fn progress(&mut self, seq: u64, now: Instant) {
        let Some(pos) = self.pending.iter().position(|&(n, _)| n == seq) else {
            return;
        };
        let sent_at = self.pending[pos].1;
        let rtt = now.saturating_duration_since(sent_at);
        let busy = self.sent - self.acked >= self.window.saturating_sub(2);
        // A peer may answer only the latest ping. Its echo covers all
        // previous video because the WS stream is ordered.
        self.pending.drain(..=pos);
        self.acked = seq;
        self.floor = self.floor.min(rtt);
        let extra = rtt - self.floor;
        // A single large repaint can delay a whole batch of pongs. Require
        // pressure across probes sent at different times on a busy stream.
        if busy && extra > Duration::from_millis(40) {
            let since = *self.slow_since.get_or_insert(sent_at);
            let sustained = (self.floor / 2).max(Duration::from_millis(50));
            if !self.constrained && sent_at.saturating_duration_since(since) >= sustained {
                self.reductions += 1;
                self.constrained = true;
            }
        } else {
            self.slow_since = None;
            if !busy || extra < Duration::from_millis(20) {
                self.constrained = false;
            }
        }
        // Only trim the jitter margin. Halving the whole window can freeze
        // input feedback for half a round trip even after the queue drains.
        let base = (self.floor.as_secs_f64() * f64::from(self.fps)).ceil() as u64;
        let normal = base.saturating_add(3).clamp(4, MAX_FLIGHT);
        self.window = if self.constrained {
            (normal - 2).max(3)
        } else {
            normal
        };
    }
}

async fn stream(
    ws: &mut WebSocket,
    options: &Options,
    mut peer: Option<&mut rtc::Peer>,
) -> Result<()> {
    let (input, commands) = input::channel(128);
    let controls = Arc::new(Controls {
        input,
        keyframe: Arc::new(AtomicBool::new(true)),
    });
    let ended = Arc::new(Notify::new());
    if let Some(peer) = peer.as_deref_mut() {
        peer.connect(ws, &controls, &ended).await?;
    }

    let (frames, mut video) = mpsc::channel::<capture::Frame>(1);
    let stop = Arc::new(AtomicBool::new(false));
    let (fps, kbps) = (options.fps, options.bitrate);
    let cancel = stop.clone();
    let keyframe = controls.keyframe.clone();
    let urgent = Arc::new(AtomicBool::new(false));
    let wake = urgent.clone();
    let capture = tokio::task::spawn_blocking(move || {
        capture::run(fps, kbps, frames, cancel, keyframe, wake)
    });
    let input_task = tokio::task::spawn_blocking(move || input::run(commands, urgent));

    let result = {
        let (mut writer, mut reader) = ws.split();
        let via_ws = peer.is_none();
        let (ack_tx, mut ack_rx) = mpsc::channel::<(u64, Instant)>(MAX_FLIGHT as usize);
        let mut flight = Flight::new(fps);
        let send = async {
            let mut ordinal = 0_u64;
            let mut ping = interval(WS_TIMEOUT / 2);
            loop {
                tokio::select! {
                    // One extra encoded frame may wait in the channel. Its
                    // full slot stops capture before the next encode, so H.264
                    // references are never discarded under backpressure.
                    next = video.recv(), if !via_ws || flight.available() => {
                        let frame = next.context("capture stopped")?;
                        let start = trace_enabled().then(Instant::now);
                        let (rtp, end) = if let Some(peer) = peer.as_deref_mut() {
                            (peer.write(&frame).await?, Instant::now())
                        } else {
                            timeout(WS_TIMEOUT, async {
                                writer.send(Message::Binary(frame.data)).await?;
                                // Time the probe after the local write has completed.
                                let end = Instant::now();
                                if let Some(data) = flight.mark(end) {
                                    writer.send(Message::Ping(data)).await?;
                                }
                                Ok::<_, axum::Error>((0, end))
                            }).await??
                        };
                        if let Some(start) = start {
                            ordinal += 1;
                            eprintln!("desk_trace send capture_us={} start_us={} end_us={} rtp={rtp} ordinal={ordinal}",
                                trace_us(frame.captured_at), trace_us(start), trace_us(end));
                        }
                    }
                    Some((seq, now)) = ack_rx.recv(), if via_ws => flight.progress(seq, now),
                    _ = ping.tick() => {
                        ensure!(!flight.stale(Instant::now()), "video connection stalled");
                        if flight.pending.is_empty() {
                            timeout(WS_TIMEOUT, writer.send(Message::Ping(Bytes::new()))).await??;
                        }
                    },
                }
            }
        };
        let receive = async {
            while let Some(message) = timeout(Duration::from_secs(30), reader.next()).await? {
                match message? {
                    Message::Close(_) => break,
                    Message::Pong(data) if via_ws => {
                        if let Ok(bytes) = data.as_ref().try_into() {
                            let _ = ack_tx.try_send((u64::from_be_bytes(bytes), Instant::now()));
                        }
                    }
                    Message::Text(s) => controls.send(&s, false).await?,
                    Message::Binary(_) => bail!("unexpected binary input"),
                    _ => (),
                }
            }
            Ok(())
        };
        let outcome = tokio::select! {
            result = send => result,
            result = receive => result,
            _ = ended.notified() => Ok(()),
            _ = controls.input.closed() => Err(anyhow::anyhow!("input stopped")),
        };
        if via_ws && std::env::var_os("DESK_STATS").is_some() {
            eprintln!(
                "WS sent={} acked={} window={} reductions={} min_rtt_ms={:?}",
                flight.sent,
                flight.acked,
                flight.window,
                flight.reductions,
                (flight.acked > 0).then_some(flight.floor.as_millis())
            );
        }
        outcome
    };
    stop.store(true, Ordering::Relaxed);
    drop(video);
    drop(controls);
    let (capture, input) = tokio::join!(capture, input_task);
    capture?.inspect_err(|e| eprintln!("Desk capture failed: {e:#}"))?;
    input?.inspect_err(|_| eprintln!("Desk X11 input failed"))?;
    result
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ws_window_accepts_only_known_cumulative_progress() {
        let mut state = Flight::new(60);
        let start = Instant::now();
        assert_eq!(state.mark(start).unwrap().as_ref(), &1u64.to_be_bytes());
        assert!(state.mark(start).is_none());
        for seq in [0, 2, 3, u64::MAX] {
            state.progress(seq, start);
        }
        assert_eq!(state.acked, 0);
        while state.available() {
            state.mark(start);
        }
        assert_eq!(state.sent, 12);
        assert!(state.stale(start + WS_TIMEOUT));
        state.progress(12, start + Duration::from_millis(100));
        assert_eq!(state.window, 9);
        assert!(state.available());
        assert!(state.pending.is_empty());
        assert!(!state.stale(start + WS_TIMEOUT));
        state.progress(1, start + Duration::from_millis(110));
        assert_eq!(state.acked, 12);
    }

    #[test]
    fn ws_window_ignores_sparse_edits_and_bunched_pongs() {
        let mut state = Flight::new(60);
        let start = Instant::now();
        for (i, ms) in [324, 510, 490, 550, 562].into_iter().enumerate() {
            let at = start + Duration::from_secs(i as u64);
            while state.mark(at).is_none() {}
            state.progress(state.sent, at + Duration::from_millis(ms));
        }
        assert_eq!(state.window, 23);
        let at = start + Duration::from_secs(5);
        for i in 0..23 {
            state.mark(at + Duration::from_millis(16 * i));
        }
        for _ in 0..3 {
            let seq = state.pending[0].0;
            state.progress(seq, at + Duration::from_millis(500));
        }
        assert_eq!(state.window, 23);
        assert_eq!(state.reductions, 0);
    }

    #[test]
    fn ws_window_sheds_sustained_queues_but_recovers() {
        fn batch(state: &mut Flight, at: &mut Instant, ms: u64) {
            while state.available() {
                state.mark(*at);
            }
            *at += Duration::from_millis(ms);
            state.progress(state.sent, *at);
        }
        let mut state = Flight::new(60);
        let mut at = Instant::now();
        batch(&mut state, &mut at, 200);
        batch(&mut state, &mut at, 255);
        assert_eq!(state.window, 15);
        batch(&mut state, &mut at, 260);
        assert_eq!(state.window, 13);
        assert_eq!(state.reductions, 1);
        batch(&mut state, &mut at, 230);
        assert_eq!(state.window, 13);
        batch(&mut state, &mut at, 210);
        assert_eq!(state.window, 15);
        batch(&mut state, &mut at, 1);
        assert_eq!(state.window, 4);
        let mut very_slow = Flight::new(120);
        batch(&mut very_slow, &mut at, 2000);
        assert_eq!(very_slow.window, MAX_FLIGHT);
    }

    fn options(s: &str) -> Result<Options> {
        Options::parse(s.split_whitespace().map(str::to_owned))
    }

    #[test]
    fn parses_defaults_and_bounded_settings() {
        let o = options("").unwrap();
        assert_eq!((o.port, o.fps, o.bitrate), (0, 60, 12000));
        let o = options("--port=8873 --fps 120 --bitrate=500 --origin https://Example.test:443/")
            .unwrap();
        assert_eq!((o.port, o.fps, o.bitrate), (8873, 120, 500));
        assert_eq!(o.origin.as_deref(), Some("https://example.test"));
        for invalid in [
            "--fps 0",
            "--fps 121",
            "--fps",
            "--bitrate 100001",
            "--bitrate 0",
            "--port 99999",
            "--port 1 --port 2",
            "--unknown 1",
            "--origin http://example.test",
            "--origin https://u@example.test",
            "--origin https://example.test/a",
            "--origin https://example.test?x",
            "--origin https://example.test:65536",
            "--origin https://example.test:zero",
        ] {
            assert!(options(invalid).is_err(), "accepted {invalid}");
        }
    }

    #[test]
    fn handshake_requires_both_token_and_mode() {
        assert_eq!(
            authenticate("secret", r#"{"token":"secret","mode":"webrtc"}"#),
            Some(Mode::WebRtc)
        );
        assert_eq!(
            authenticate("secret", r#"{"mode":"ws","token":"secret"}"#),
            Some(Mode::Ws)
        );
        for raw in [
            r#"{"token":"invalid","mode":"ws"}"#,
            r#"{"token":"secret"}"#,
            r#"{"token":"secret","mode":"other"}"#,
            r#"{"token":"secret","mode":"ws","offer":"unexpected"}"#,
            r#"{"token":"secret","token":"wrong","mode":"webrtc"}"#,
            "secret",
        ] {
            assert_eq!(authenticate("secret", raw), None);
        }
    }

    #[test]
    fn rejects_cross_origin_and_ambiguous_upgrade_requests() {
        let server = Server {
            origin: "https://example.test:8443".into(),
            token: "test".into(),
            slot: Semaphore::new(1),
            options: options("").unwrap(),
        };
        let mut h = HeaderMap::new();
        h.insert(header::HOST, "example.test:8443".parse().unwrap());
        assert!(server.accepts(&h, false));
        assert!(!server.accepts(&h, true));
        for bad in [
            "https://example.test",
            "null",
            "http://example.test:8443",
            "https://other.test",
        ] {
            h.insert(header::ORIGIN, bad.parse().unwrap());
            assert!(!server.accepts(&h, true));
        }
        h.insert(header::ORIGIN, server.origin.parse().unwrap());
        assert!(server.accepts(&h, true));
        h.append(header::ORIGIN, server.origin.parse().unwrap());
        assert!(!server.accepts(&h, true));
        h.insert(header::ORIGIN, server.origin.parse().unwrap());
        h.insert(header::HOST, "other.test".parse().unwrap());
        assert!(!server.accepts(&h, true));
        assert!(!server.accepts(&h, false));
    }

    #[tokio::test]
    async fn input_release_survives_backpressure_and_disconnect() {
        let (input, mut rx) = input::channel(1);
        let controls = Arc::new(Controls {
            input,
            keyframe: Arc::new(AtomicBool::new(false)),
        });
        let weak = Arc::downgrade(&controls);
        controls.send(r#"{"keyframe":true}"#, false).await.unwrap();
        assert!(controls.keyframe.load(Ordering::Relaxed));
        assert!(
            controls
                .send(&"x".repeat(INPUT_LIMIT + 1), false)
                .await
                .is_err()
        );
        controls
            .send(r#"{"type":"key","code":"KeyA","down":true}"#, false)
            .await
            .unwrap();
        let (next, release) =
            tokio::join!(rx.recv(), controls.send(r#"{"type":"release"}"#, false));
        assert!(next.is_some());
        release.unwrap();
        drop(controls);
        assert!(weak.upgrade().is_none());
        assert!(rx.recv().await.is_some());
        assert!(rx.recv().await.is_none());
    }
}
