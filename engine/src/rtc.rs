// Send H.264 directly from our encoder. Only the handshake uses the gateway.
use std::{
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    time::{Duration, Instant},
};

use anyhow::{Context, Result, bail, ensure};
use axum::extract::ws::{Message, WebSocket};
use bytes::Bytes;
use serde::Deserialize;
use tokio::{sync::Notify, time::timeout};
use webrtc::{
    api::{
        APIBuilder,
        interceptor_registry::{configure_rtcp_reports, configure_twcc_receiver_only},
        media_engine::{MIME_TYPE_H264, MediaEngine},
    },
    ice_transport::ice_server::RTCIceServer,
    interceptor::{
        nack::{generator::Generator, responder::Responder},
        registry::Registry,
    },
    peer_connection::{
        RTCPeerConnection,
        configuration::RTCConfiguration,
        peer_connection_state::RTCPeerConnectionState,
        sdp::{sdp_type::RTCSdpType, session_description::RTCSessionDescription},
    },
    rtcp::payload_feedbacks::{
        full_intra_request::FullIntraRequest, picture_loss_indication::PictureLossIndication,
    },
    rtp::{
        codecs::h264::H264Payloader,
        extension::{HeaderExtension, playout_delay_extension::PlayoutDelayExtension},
        packet::Packet,
        packetizer::{Packetizer, new_packetizer},
        sequence::new_random_sequencer,
    },
    rtp_transceiver::{
        RTCPFeedback,
        rtp_codec::{
            RTCRtpCodecCapability, RTCRtpCodecParameters, RTCRtpHeaderExtensionCapability,
            RTCRtpHeaderExtensionParameters, RTPCodecType,
        },
    },
    track::track_local::track_local_static_rtp::TrackLocalStaticRTP,
};

use super::{Controls, INPUT_LIMIT, Options, capture::Frame, stream};

const RTP_MTU: usize = 1160;

// Budget half a second plus 25% burst allowance at ~1,000 payload bytes
// per packet. The responder takes a power-of-two exponent, not a count.
fn history_log2(kbps: u32) -> u8 {
    let packets = (u64::from(kbps) * 625).div_ceil(8 * 1000);
    packets.clamp(512, 8192).next_power_of_two().ilog2() as u8
}

// Mirror webrtc-rs 0.14's default chain, changing only the NACK history.
// configure_nack installs an unconfigurable 8,192-slot responder.
fn interceptors(media: &mut MediaEngine, kbps: u32) -> Result<Registry> {
    for parameter in ["", "pli"] {
        media.register_feedback(
            RTCPFeedback {
                typ: "nack".into(),
                parameter: parameter.into(),
            },
            RTPCodecType::Video,
        );
    }
    let mut registry = Registry::new();
    registry.add(Box::new(
        Responder::builder().with_log2_size(history_log2(kbps)),
    ));
    registry.add(Box::new(Generator::builder()));
    Ok(configure_twcc_receiver_only(
        configure_rtcp_reports(registry),
        media,
    )?)
}

const LOW_DELAY: HeaderExtension = HeaderExtension::PlayoutDelay(PlayoutDelayExtension {
    min_delay: 0,
    max_delay: 0,
});

// TrackLocalStaticRTP uses the one-byte header format for a three-byte hint.
// Never force an unoffered extension or send an invalid ID in that format.
fn negotiated_delay(params: &[RTCRtpHeaderExtensionParameters]) -> bool {
    params
        .iter()
        .any(|p| p.uri == LOW_DELAY.uri() && (1..=14).contains(&p.id))
}

#[derive(Deserialize)]
struct Offer {
    offer: RTCSessionDescription,
}

pub(super) async fn session(ws: &mut WebSocket, options: &Options) -> Result<()> {
    let mut media = MediaEngine::default();
    let codec = RTCRtpCodecCapability {
        mime_type: MIME_TYPE_H264.into(),
        clock_rate: 90_000,
        sdp_fmtp_line: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
            .into(),
        ..Default::default()
    };
    media.register_codec(
        RTCRtpCodecParameters {
            capability: codec.clone(),
            payload_type: 125,
            ..Default::default()
        },
        RTPCodecType::Video,
    )?;
    media.register_header_extension(
        RTCRtpHeaderExtensionCapability {
            uri: LOW_DELAY.uri().into_owned(),
        },
        RTPCodecType::Video,
        None,
    )?;
    let interceptors = interceptors(&mut media, options.bitrate)?;
    let api = APIBuilder::new()
        .with_media_engine(media)
        .with_interceptor_registry(interceptors)
        .build();
    let pc = api
        .new_peer_connection(RTCConfiguration {
            ice_servers: vec![RTCIceServer {
                urls: vec!["stun:stun.l.google.com:19302".into()],
                ..Default::default()
            }],
            ..Default::default()
        })
        .await?;
    let mut peer = Peer {
        pc,
        track: Arc::new(TrackLocalStaticRTP::new(
            codec,
            "video".into(),
            "desktop".into(),
        )),
        packets: Packets::new(),
        extensions: vec![],
    };
    let result = stream(ws, options, Some(&mut peer)).await;
    peer.pc.close().await?;
    result
}

pub(super) struct Peer {
    pc: RTCPeerConnection,
    track: Arc<TrackLocalStaticRTP>,
    packets: Packets,
    extensions: Vec<HeaderExtension>,
}

impl Peer {
    pub(super) async fn connect(
        &mut self,
        ws: &mut WebSocket,
        controls: &Arc<Controls>,
        ended: &Arc<Notify>,
    ) -> Result<()> {
        let Some(Ok(Message::Text(raw))) = timeout(Duration::from_secs(8), ws.recv()).await? else {
            bail!("missing offer")
        };
        let Offer { offer } = serde_json::from_str(&raw)?;
        ensure!(offer.sdp_type == RTCSdpType::Offer, "expected offer");

        let ready = Arc::new(Notify::new());
        self.on_input(controls, ended, &ready);
        let failed = ended.clone();
        self.pc
            .on_peer_connection_state_change(Box::new(move |state| {
                if matches!(
                    state,
                    RTCPeerConnectionState::Failed
                        | RTCPeerConnectionState::Disconnected
                        | RTCPeerConnectionState::Closed
                ) {
                    failed.notify_one();
                }
                Box::pin(async {})
            }));
        let sender = self.pc.add_track(self.track.clone()).await?;
        self.pc.set_remote_description(offer).await?;
        let answer = self.pc.create_answer(None).await?;
        let mut gathered = self.pc.gathering_complete_promise().await;
        self.pc.set_local_description(answer).await?;
        // Use host candidates even if the STUN server is unreachable.
        tokio::select! {
            _ = timeout(Duration::from_millis(2500), gathered.recv()) => (),
            _ = ws.recv() => bail!("signaling interrupted"),
        }
        let answer = self
            .pc
            .local_description()
            .await
            .context("missing SDP answer")?;
        ws.send(Message::text(
            serde_json::json!({"answer": answer}).to_string(),
        ))
        .await?;

        // The ordered input channel opens after ICE and DTLS. Never capture for
        // a half-open session. A failed viewer can close signaling and retry.
        tokio::select! {
            result=timeout(Duration::from_secs(10), ready.notified())=> result?,
            _=ended.notified()=>bail!("connection failed"),
            _=ws.recv()=>bail!("signaling interrupted"),
        }
        let negotiated = sender.get_parameters().await;
        let low_delay = negotiated_delay(&negotiated.rtp_parameters.header_extensions);
        if low_delay {
            self.extensions.push(LOW_DELAY);
        }
        if std::env::var_os("DESK_STATS").is_some() {
            eprintln!("WebRTC playout-delay negotiated={low_delay}");
        }
        let keyframe = controls.keyframe.clone();
        tokio::spawn(async move {
            // RTCP also drives webrtc-rs's NACK interceptor. Closing the peer
            // stops the sender and ends this read loop.
            while let Ok((packets, _)) = sender.read_rtcp().await {
                if packets.iter().any(|p| {
                    p.as_any().is::<PictureLossIndication>() || p.as_any().is::<FullIntraRequest>()
                }) {
                    keyframe.store(true, Ordering::Relaxed);
                }
            }
        });
        Ok(())
    }

    fn on_input(&self, controls: &Arc<Controls>, ended: &Arc<Notify>, ready: &Arc<Notify>) {
        // Keep only a weak reference. Closing signaling must release pressed
        // keys even if the remote browser never closes its data channel.
        let controls = Arc::downgrade(controls);
        let input_seen = AtomicBool::new(false);
        let hover_seen = AtomicBool::new(false);
        let ready = ready.clone();
        let ended = ended.clone();
        self.pc.on_data_channel(Box::new(move |channel| {
            let hover = channel.label() == "hover";
            let seen = if hover { &hover_seen } else { &input_seen };
            if !matches!(channel.label(), "input" | "hover")
                || channel.ordered() == hover
                || channel.max_packet_lifetime().is_some()
                || channel.max_retransmits() != hover.then_some(0)
                || seen.swap(true, Ordering::Relaxed)
            {
                ended.notify_one();
                return Box::pin(async {});
            }
            if !hover {
                let open = ready.clone();
                let close = ended.clone();
                channel.on_open(Box::new(move || {
                    open.notify_one();
                    Box::pin(async {})
                }));
                channel.on_close(Box::new(move || {
                    close.notify_one();
                    Box::pin(async {})
                }));
            }
            let failed = ended.clone();
            let input = controls.clone();
            channel.on_message(Box::new(move |msg| {
                let input = input.clone();
                let failed = failed.clone();
                Box::pin(async move {
                    let Some(controls) = input.upgrade() else {
                        return;
                    };
                    if hover && !msg.is_string {
                        controls.input.packed_hover(&msg.data);
                        return;
                    }
                    if msg.is_string
                        && msg.data.len() <= INPUT_LIMIT
                        && let Ok(text) = std::str::from_utf8(&msg.data)
                        && controls.send(text, hover).await.is_ok()
                    {
                        return;
                    }
                    failed.notify_one();
                })
            }));
            Box::pin(async {})
        }));
    }

    pub(super) async fn write(&mut self, frame: &Frame) -> Result<u32> {
        let packets = self.packets.frame(&frame.data, frame.captured_at)?;
        let timestamp = packets.first().context("empty RTP frame")?.header.timestamp;
        for packet in packets {
            self.track
                .write_rtp_with_extensions(&packet, &self.extensions)
                .await?;
        }
        Ok(timestamp)
    }
}

// Damage-driven capture can pause for seconds between updates. Advance the
// 90 kHz RTP clock before packetizing the current picture, not the next one.
struct Packets {
    packetizer: Box<dyn Packetizer + Send + Sync>,
    epoch: Option<Instant>,
    ticks: u64,
}
impl Packets {
    fn new() -> Self {
        Self {
            packetizer: Box::new(new_packetizer(
                RTP_MTU,
                125,
                0,
                Box::new(H264Payloader::default()),
                Box::new(new_random_sequencer()),
                90_000,
            )),
            epoch: None,
            ticks: 0,
        }
    }
    fn frame(&mut self, data: &Bytes, captured_at: Instant) -> Result<Vec<Packet>> {
        // RFC 6184: timestamp the sampling instant. Relative to the first
        // sample, rounding errors cannot accumulate as encode times vary.
        if let Some(epoch) = self.epoch {
            let elapsed = captured_at.saturating_duration_since(epoch);
            let ticks = (elapsed.as_secs_f64() * 90_000.).round() as u64;
            let next = ticks.max(self.ticks + 1);
            self.packetizer.skip_samples((next - self.ticks) as u32);
            self.ticks = next;
        } else {
            self.epoch = Some(captured_at);
        }
        let mut packets = self.packetizer.packetize(data, 0)?;
        // The H.264 payloader borrows small NALs from the source Bytes,
        // while FU-A fragments already own their data. Don't let one small
        // slice pin an entire large access unit in the retransmission ring.
        if data.len() > RTP_MTU {
            let source = data.as_ptr_range();
            for packet in &mut packets {
                if source.contains(&packet.payload.as_ptr()) {
                    packet.payload = Bytes::copy_from_slice(&packet.payload);
                }
            }
        }
        Ok(packets)
    }
}

#[test]
fn nack_history_scales_with_rate_and_stays_bounded() {
    for (kbps, expected) in [(500, 512), (12000, 1024), (24000, 2048), (100000, 8192)] {
        assert_eq!(1u32 << history_log2(kbps), expected);
    }
    assert_eq!(history_log2(u32::MAX), 13);
}

#[test]
fn small_nal_does_not_retain_a_large_frame() {
    let mut data = vec![0, 0, 0, 1, 0x41, 8, 9, 0, 0, 0, 1, 0x41];
    data.extend([7; 3000]);
    let data = Bytes::from(data);
    let packets = Packets::new().frame(&data, Instant::now()).unwrap();
    assert_eq!(packets[0].payload.as_ref(), &[0x41, 8, 9]);
    assert!(packets.len() > 2);
    assert!(
        packets
            .iter()
            .all(|p| !data.as_ptr_range().contains(&p.payload.as_ptr()))
    );
}

#[test]
fn rtp_fragments_keep_one_timestamp_and_idle_gap() {
    let mut packets = Packets::new();
    let mut nal = vec![0, 0, 0, 1, 0x65];
    nal.extend([7; 3000]);
    let data = Bytes::from(nal);
    let start = Instant::now();
    let frame = packets.frame(&data, start).unwrap();
    assert!(frame.len() > 1);
    for (i, p) in frame.iter().enumerate() {
        assert_eq!(p.header.timestamp, frame[0].header.timestamp);
        assert_eq!(p.header.marker, i + 1 == frame.len());
        assert!(p.payload.len() <= 1148);
    }
    let next = packets
        .frame(&data, start + Duration::from_secs(2))
        .unwrap();
    assert_eq!(
        next[0]
            .header
            .timestamp
            .wrapping_sub(frame[0].header.timestamp),
        180000
    );
    assert_eq!(
        next[0].header.sequence_number,
        frame.last().unwrap().header.sequence_number.wrapping_add(1)
    );
}

#[test]
fn playout_hint_requires_matching_negotiated_extension() {
    let mut params = RTCRtpHeaderExtensionParameters {
        uri: "urn:ietf:params:rtp-hdrext:sdes:mid".to_owned(),
        id: 6,
    };
    assert!(!negotiated_delay(&[]));
    assert!(!negotiated_delay(std::slice::from_ref(&params)));
    params.uri = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay".to_owned();
    assert!(negotiated_delay(std::slice::from_ref(&params)));
    params.id = 15;
    assert!(!negotiated_delay(&[params]));
}

#[test]
fn capture_clock_resists_rounding_drift_and_encodes_repeated_instants() {
    let mut packets = Packets::new();
    let data = Bytes::from_static(&[0, 0, 0, 1, 0x65, 1]);
    let start = Instant::now();
    let base = packets.frame(&data, start).unwrap()[0].header.timestamp;
    let mut timestamp = 0;
    for us in [1, 2, 16_683, 33_366, 50_049, 66_732, 83_415, 100_098] {
        let sample = start + Duration::from_micros(us);
        let t = packets.frame(&data, sample).unwrap()[0]
            .header
            .timestamp
            .wrapping_sub(base);
        assert!(t > timestamp);
        timestamp = t;
    }
    assert_eq!(timestamp, 9009);
}
