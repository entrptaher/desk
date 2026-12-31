//! One owner per session. X11, pixel conversion and H.264 run on the same
//! blocking thread. Only complete Annex B access units cross into async code.
use anyhow::{Context, Result, ensure};
use bytes::Bytes;
use std::{
    ffi::c_void,
    os::fd::AsRawFd,
    ptr::NonNull,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    thread,
    time::{Duration, Instant},
};
use tokio::sync::mpsc;
use x11rb::{
    connection::Connection,
    protocol::{
        Event,
        damage::{ConnectionExt as _, ReportLevel},
        shm::ConnectionExt as _,
        xproto::{
            ChangeWindowAttributesAux, ConnectionExt as _, EventMask, ImageFormat, ImageOrder,
            VisualClass,
        },
    },
    rust_connection::RustConnection,
};

pub struct Frame {
    pub data: Bytes,
    pub captured_at: Instant,
}

const STARTUP_RETRY: Duration = Duration::from_secs(2);
const SAFETY_REFRESH: Duration = Duration::from_secs(30);
// Design ideas only, independently implemented from Airhand's MIT notes:
// https://github.com/sqlpxc/airhand/blob/main/docs/architecture.md
// Keep an absolute cadence through short wake-up delays. Never try to
// recover lost time after an idle interval or a slow encode.
fn next_frame(due: Instant, started: Instant, period: Duration) -> Instant {
    if started.saturating_duration_since(due) > period / 4 {
        started + period
    } else {
        due + period
    }
}

fn repaint_window(period: Duration) -> Duration {
    (period / 4).min(Duration::from_millis(4))
}

// A repaint can arrive just before its nominal deadline. Borrow a bounded
// amount from that frame only. next_frame still advances the original deadline,
// so early arrivals cannot increase the sustained capture rate.
fn capture_wait(due: Instant, now: Instant, period: Duration, repaint: bool) -> Duration {
    let wait = due.saturating_duration_since(now);
    if repaint {
        wait.saturating_sub(repaint_window(period))
    } else {
        wait
    }
}

// Input-triggered wake inspired by BloodDesk v3.4.5 (MIT), src/net.blood.
// A single input may trigger several incremental paints before the full
// update. Advance only real damage, never cached follow-ups. Retain each
// nominal deadline: the lead never accumulates beyond 1.5 frame periods.
const INPUT_WINDOW: Duration = Duration::from_millis(96);
const INPUT_PAINTS: u8 = 6;
const PAINT_GRACE: Duration = Duration::from_millis(6);

struct InputWake {
    last: Instant,
    until: Instant,
    paints: u8,
}

impl InputWake {
    fn new(now: Instant) -> Self {
        Self {
            last: now,
            until: now,
            paints: 0,
        }
    }

    fn hint(&mut self, now: Instant) {
        self.until = now + INPUT_WINDOW;
        self.paints = INPUT_PAINTS;
    }

    fn wait(&self, due: Instant, now: Instant, period: Duration, repaint: bool) -> Duration {
        if !repaint || self.paints == 0 || now >= self.until {
            return capture_wait(due, now, period, repaint);
        }
        // Give subsequent paints time to coalesce into one capture.
        let gap = if self.paints >= INPUT_PAINTS - 1 {
            (period / 4).min(Duration::from_millis(2))
        } else {
            (period / 3).min(Duration::from_millis(6))
        };
        let lead = match INPUT_PAINTS - self.paints {
            0 => period - gap,
            1 => period + period / 4,
            _ => period + period / 2,
        };
        due.saturating_duration_since(now)
            .saturating_sub(lead)
            .max((self.last + gap).saturating_duration_since(now))
    }

    // Do not start encoding the old picture while the application handles
    // a click. The X11 poll wakes immediately if the real repaint arrives.
    fn defer_repeat(&self, now: Instant) -> Duration {
        if self.paints != INPUT_PAINTS {
            return Duration::ZERO;
        }
        self.until
            .saturating_duration_since(now)
            .saturating_sub(INPUT_WINDOW - PAINT_GRACE)
    }

    fn captured(&mut self, at: Instant, dirty: bool) {
        self.last = at;
        if dirty {
            self.paints = self.paints.saturating_sub(1);
        }
    }
}

// A slightly late repaint should replace a scheduled copy. Fix the grace
// window to the nominal deadline so a poll wakeup never restarts it.
fn idle_wait(
    due: Instant,
    now: Instant,
    period: Duration,
    remaining: u8,
    refresh: Instant,
) -> Duration {
    let wake = if remaining == 0 {
        refresh
    } else {
        (due + repaint_window(period)).min(refresh)
    };
    wake.saturating_duration_since(now)
}

#[derive(Default)]
struct Timing {
    frames: u32,
    repeats: u32,
    read: Duration,
    total: Duration,
    blocked: Duration,
}

impl Timing {
    fn report(&mut self, elapsed: Duration) {
        let fresh = self.frames - self.repeats;
        let mean_ms = |t: Duration, n: u32| t.as_secs_f64() * 1000. / n.max(1) as f64;
        eprintln!(
            "capture elapsed_s={:.2} fresh={fresh} repeats={} mean_read_ms={:.3} mean_encode_ms={:.3} blocked_ms={:.2}",
            elapsed.as_secs_f64(),
            self.repeats,
            mean_ms(self.read, fresh),
            mean_ms(self.total - self.read, self.frames),
            self.blocked.as_secs_f64() * 1000.,
        );
        *self = Self::default();
    }
}

// The last converted I420 picture can only stand in for an explicit tail
// frame. Without XDamage there is no way to know if the desktop changed.
fn can_repeat(tracking: bool, remaining: u8, dirty: bool, idr: bool) -> bool {
    tracking && remaining != 0 && !dirty && !idr
}

// Keep the decoder fed after an isolated repaint. These are ordinary frames,
// not keyframe requests. A new change restarts the tail without queuing work.
fn followups(remaining: u8, changed: bool) -> u8 {
    if changed {
        4
    } else {
        remaining.saturating_sub(1)
    }
}

// Retry the initial IDR once while the viewer binds its track. Subsequent
// recovery comes from PLI, decoder requests or the safety interval.
fn refresh_after(now: Instant, first: bool) -> Instant {
    now + if first { STARTUP_RETRY } else { SAFETY_REFRESH }
}

fn frame_size(width: u16, height: u16) -> Result<usize> {
    ensure!(
        width >= 16
            && height >= 16
            && width.is_multiple_of(2)
            && height.is_multiple_of(2)
            && width <= 4096
            && height <= 4096
            && width as usize * height as usize <= 4096 * 2160,
        "X11 display must have even dimensions, maximum 4096 by 2160 or equivalent"
    );
    Ok(width as usize * height as usize * 4)
}

// The X server allocates a private MIT-SHM 1.2 segment and passes us its fd.
// Mapping it read-only avoids a public System V shared memory object.
struct Shared {
    id: u32,
    addr: *mut c_void,
    size: usize,
}

impl Shared {
    fn new(conn: &RustConnection, size: usize) -> Result<Self> {
        let version = conn.shm_query_version()?.reply()?;
        ensure!(
            (version.major_version, version.minor_version) >= (1, 2),
            "old MIT-SHM"
        );
        let id = conn.generate_id()?;
        let fd = conn
            .shm_create_segment(id, size.try_into()?, false)?
            .reply()?
            .shm_fd;
        // SAFETY: size is the requested (bounded) segment size. No Rust
        // reference aliases the mapping. The fd may close after mmap.
        let addr = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                size,
                libc::PROT_READ,
                libc::MAP_SHARED,
                fd.as_raw_fd(),
                0,
            )
        };
        ensure!(addr != libc::MAP_FAILED, "MIT-SHM mapping failed");
        Ok(Self { id, addr, size })
    }
}

impl Drop for Shared {
    fn drop(&mut self) {
        // SAFETY: this struct uniquely owns the mapping. The server releases
        // the segment and the damage subscription when its connection closes.
        unsafe {
            libc::munmap(self.addr, self.size);
        }
    }
}

unsafe extern "C" {
    fn desk_encoder_open(w: i32, h: i32, fps: i32, kbps: i32, threads: i32) -> *mut c_void;
    fn desk_encoder_frame(
        enc: *mut c_void,
        bgrx: *const u8,
        idr: i32,
        moving: i32,
        data: *mut *const u8,
    ) -> i32;
    fn desk_encoder_close(enc: *mut c_void);
}

// Wait for consecutive substantial updates before trading detail for motion.
// Ignore tiny skip pictures on servers without XDamage. The first cached
// follow-up restores still quality and subsequent ones refine the picture.
const MOTION_STREAK: u8 = 3;

fn update_streak(previous: u8, frame_bytes: usize, raw_bytes: usize, repeat: bool) -> u8 {
    if repeat || frame_bytes < (raw_bytes / 16384).max(96) {
        0
    } else {
        (previous + 1).min(MOTION_STREAK)
    }
}

struct Encoder {
    streak: u8,
    handle: NonNull<c_void>,
    size: usize,
}

impl Encoder {
    fn new(w: u16, h: u16, fps: u32, kbps: u32) -> Result<Self> {
        let size = frame_size(w, h)?;
        ensure!(
            (1..=120).contains(&fps) && (100..=200_000).contains(&kbps),
            "invalid video rate"
        );
        let threads = thread::available_parallelism().map_or(1, |v| v.get().min(4));
        // SAFETY: the validated dimensions and rates fit the C interface.
        let raw = unsafe {
            desk_encoder_open(w.into(), h.into(), fps as i32, kbps as i32, threads as i32)
        };
        Ok(Self {
            streak: 0,
            handle: NonNull::new(raw).context("cannot initialize x264")?,
            size,
        })
    }

    fn repeat(&mut self) -> Result<Bytes> {
        // SAFETY: a null pointer requests reuse of initialized I420 planes.
        // The native encoder rejects this request before its first frame.
        unsafe { self.encode(std::ptr::null(), false) }
    }

    // SAFETY: for non-null pixels, the caller must provide self.size readable bytes of packed BGRX
    // and must prevent mutations until this call returns.
    unsafe fn encode(&mut self, pixels: *const u8, idr: bool) -> Result<Bytes> {
        let mut data = std::ptr::null();
        let repeat = pixels.is_null();
        let moving = !repeat && self.streak == MOTION_STREAK;
        // SAFETY: the handle is live and uniquely borrowed. The caller
        // guarantees the pixel buffer, and data is an out-parameter.
        let len = unsafe {
            desk_encoder_frame(
                self.handle.as_ptr(),
                pixels,
                i32::from(idr),
                i32::from(moving),
                &mut data,
            )
        };
        ensure!(len > 0 && !data.is_null(), "x264 failed to return a frame");
        self.streak = update_streak(self.streak, len as usize, self.size, repeat);
        // SAFETY: x264 owns these contiguous bytes until the next encode.
        // Copy the compressed frame before releasing the mutable borrow.
        Ok(Bytes::copy_from_slice(unsafe {
            std::slice::from_raw_parts(data, len as usize)
        }))
    }
}
impl Drop for Encoder {
    fn drop(&mut self) {
        // SAFETY: this owner is the only user of the encoder handle.
        unsafe {
            desk_encoder_close(self.handle.as_ptr());
        }
    }
}

fn damage(conn: &RustConnection, root: u32) -> Result<u32> {
    conn.damage_query_version(1, 1)?.reply()?;
    let id = conn.generate_id()?;
    conn.damage_create(id, root, ReportLevel::NON_EMPTY)?
        .check()?;
    Ok(id)
}

fn wait_for_change(conn: &RustConnection, timeout: Duration) -> Result<()> {
    let mut fd = libc::pollfd {
        fd: conn.stream().as_raw_fd(),
        events: libc::POLLIN,
        revents: 0,
    };
    // SAFETY: one valid descriptor, borrowed until poll returns.
    if unsafe { libc::poll(&mut fd, 1, timeout.as_millis().clamp(1, 25) as i32) } < 0 {
        let e = std::io::Error::last_os_error();
        if e.kind() != std::io::ErrorKind::Interrupted {
            return Err(e.into());
        }
    }
    Ok(())
}

pub fn run(
    fps: u32,
    bitrate_kbps: u32,
    tx: mpsc::Sender<Frame>,
    stop: Arc<AtomicBool>,
    keyframe: Arc<AtomicBool>,
    urgent: Arc<AtomicBool>,
) -> Result<()> {
    let (conn, index) = x11rb::connect(None).context("open X11 DISPLAY")?;
    let setup = conn.setup();
    let screen = setup.roots.get(index).context("invalid X11 screen")?;
    let visual = screen
        .allowed_depths
        .iter()
        .flat_map(|d| &d.visuals)
        .find(|v| v.visual_id == screen.root_visual)
        .context("missing X11 root visual")?;
    ensure!(
        screen.root_depth == 24
            && setup.image_byte_order == ImageOrder::LSB_FIRST
            && setup
                .pixmap_formats
                .iter()
                .any(|f| f.depth == 24 && f.bits_per_pixel == 32)
            && visual.class == VisualClass::TRUE_COLOR
            && (visual.red_mask, visual.green_mask, visual.blue_mask) == (0xff0000, 0xff00, 0xff),
        "X11 capture requires little-endian 24-bit TrueColor in 32-bit pixels"
    );
    let root = screen.root;
    conn.change_window_attributes(
        root,
        &ChangeWindowAttributesAux::new().event_mask(EventMask::STRUCTURE_NOTIFY),
    )?
    .check()?;
    let geo = conn.get_geometry(root)?.reply()?;
    let (w, h) = (geo.width, geo.height);
    let mut encoder = Encoder::new(w, h, fps, bitrate_kbps)?;
    let shared = Shared::new(&conn, encoder.size).ok();
    let tracker = damage(&conn, root).ok();
    eprintln!(
        "capture {w}x{h} target={fps} shm={} damage={} encoder=x264",
        shared.is_some(),
        tracker.is_some()
    );
    let period = Duration::from_secs_f64(1. / fps as f64);
    let mut next = Instant::now();
    let mut refresh = next;
    let mut wake = InputWake::new(next);
    let trace = crate::trace_enabled();
    let mut damage_us = 0;
    let mut first = true;
    let mut dirty = true;
    let mut remaining = 0;
    let mut timing = (std::env::var("DESK_STATS").as_deref() == Ok("1")).then(Timing::default);
    let mut since = next;
    while !stop.load(Ordering::Relaxed) && !tx.is_closed() {
        while let Some(event) = conn.poll_for_event()? {
            match event {
                Event::DamageNotify(_) => {
                    if trace && damage_us == 0 {
                        damage_us = crate::trace_us(Instant::now());
                    }
                    dirty = true;
                }
                Event::ConfigureNotify(ev) if ev.window == root => {
                    ensure!(
                        (ev.width, ev.height) == (w, h),
                        "display resized, reconnect to capture the new geometry"
                    );
                }
                Event::Error(e) => anyhow::bail!("X11 capture error: {e:?}"),
                _ => {}
            }
        }
        let now = Instant::now();
        if let Some(stats) = &mut timing
            && now - since >= Duration::from_secs(5)
        {
            stats.report(now - since);
            since = now;
        }
        if urgent.swap(false, Ordering::Relaxed) {
            wake.hint(now);
        }
        let wait = wake.wait(next, now, period, tracker.is_some() && dirty);
        if !wait.is_zero() {
            if tracker.is_some() && !dirty {
                // Wake for new damage even when a repeat is scheduled later.
                wait_for_change(&conn, wait)?;
            } else {
                // A pending damage event suppresses further XDamage notifications.
                // Check for new input quickly while waiting on that repaint.
                let max_sleep_ms = if tracker.is_some() { 2 } else { 20 };
                thread::sleep(wait.min(Duration::from_millis(max_sleep_ms)));
            }
            continue;
        }
        if tracker.is_some() && !dirty && !keyframe.load(Ordering::Relaxed) {
            let mut idle = idle_wait(next, now, period, remaining, refresh);
            if remaining > 0 {
                idle = idle.max(
                    wake.defer_repeat(now)
                        .min(refresh.saturating_duration_since(now)),
                );
            }
            if !idle.is_zero() {
                wait_for_change(&conn, idle)?;
                continue;
            }
        }
        // Reserve *before* capture. Skipping a compressed P-frame here
        // would leave all subsequent frames referencing unseen pixels.
        let Ok(slot) = tx.try_reserve() else {
            thread::sleep(Duration::from_millis(1));
            if let Some(stats) = &mut timing {
                stats.blocked += now.elapsed();
            }
            continue;
        };
        let idr = keyframe.swap(false, Ordering::Relaxed) || now >= refresh;
        let repeat = can_repeat(tracker.is_some(), remaining, dirty, idr);
        // Once x264 consumes a picture, never discard its reference frame.
        if repeat && urgent.load(Ordering::Relaxed) {
            continue;
        }
        if let Some(id) = tracker.filter(|_| !repeat) {
            // Clear before GetImage on this connection so any later change
            // creates another event, including changes while we encode.
            conn.damage_subtract(id, x11rb::NONE, x11rb::NONE)?;
        }
        let format = ImageFormat::Z_PIXMAP;
        let captured_at = Instant::now();
        let mut read_at = captured_at;
        let frame = if repeat {
            encoder.repeat()?
        } else if let Some(shm) = &shared {
            let reply = conn
                .shm_get_image(root, 0, 0, w, h, 0xffffff, format.into(), shm.id, 0)?
                .reply()?;
            ensure!(
                reply.depth == 24 && reply.size as usize == encoder.size,
                "invalid MIT-SHM frame"
            );
            if trace || timing.is_some() {
                read_at = Instant::now();
            }
            // SAFETY: the reply completes the server write. The next
            // request using this segment happens after encode returns.
            unsafe { encoder.encode(shm.addr.cast(), idr)? }
        } else {
            let reply = conn
                .get_image(format, root, 0, 0, w, h, 0xffffff)?
                .reply()?;
            ensure!(
                reply.depth == 24 && reply.data.len() == encoder.size,
                "invalid X11 frame"
            );
            if trace || timing.is_some() {
                read_at = Instant::now();
            }
            // SAFETY: checked the vector size and keep the reply alive.
            unsafe { encoder.encode(reply.data.as_ptr(), idr)? }
        };
        let encoded_at = (trace || timing.is_some()).then(Instant::now);
        let bytes = frame.len();
        slot.send(Frame {
            data: frame,
            captured_at,
        });
        if let Some(encoded_at) = encoded_at {
            if let Some(stats) = &mut timing {
                stats.frames += 1;
                stats.repeats += u32::from(repeat);
                stats.read += read_at - captured_at;
                stats.total += encoded_at - captured_at;
            }
            if trace {
                eprintln!(
                    "desk_trace frame damage_us={damage_us} capture_us={} read_us={} encoded_us={} repeat={} bytes={bytes}",
                    crate::trace_us(captured_at),
                    crate::trace_us(read_at),
                    crate::trace_us(encoded_at),
                    u8::from(repeat),
                );
                damage_us = 0;
            }
        }
        wake.captured(captured_at, dirty);
        remaining = followups(remaining, dirty || idr);
        dirty = false;
        if now >= refresh {
            refresh = refresh_after(now, first);
            first = false;
        }
        // Only a repeat incurred the intentional grace. Keep the actual
        // timestamp on the frame and the original cadence for new damage.
        let scheduled = if repeat {
            captured_at - repaint_window(period)
        } else {
            captured_at
        };
        next = next_frame(next, scheduled, period);
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn deadlines_absorb_jitter_and_restart_after_stalls() {
        let start = Instant::now();
        let period = Duration::from_micros(16_667);
        let mut due = start;
        for _ in 0..600 {
            due = next_frame(due, due + Duration::from_micros(350), period);
        }
        assert_eq!(due, start + period * 600);
        let late = due + period * 3;
        assert_eq!(next_frame(due, late, period), late + period);
    }

    #[test]
    fn earlier_damage_does_not_borrow_time_from_later_frames() {
        let start = Instant::now();
        let period = Duration::from_millis(16);
        let mut due = start + period;
        let mut at = start;
        for _ in 0..600 {
            let initial_wait = capture_wait(due, at, period, true);
            assert!(initial_wait >= period * 3 / 4);
            at += initial_wait;
            assert_eq!(capture_wait(due, at, period, true), Duration::ZERO);
            assert_eq!(capture_wait(due, at, period, false), period / 4);
            due = next_frame(due, at, period);
        }
        assert_eq!(due, start + period * 601);
        let slow = Duration::from_secs(1);
        assert_eq!(
            capture_wait(at + slow, at, slow, true),
            Duration::from_millis(996)
        );
    }

    #[test]
    fn jittered_repaints_preempt_repeats_without_drift() {
        let start = Instant::now();
        let period = Duration::from_nanos(16_666_667);
        let refresh = start + SAFETY_REFRESH;
        let mut due = start + period;
        let jitter = Duration::from_millis(1);
        for i in 1..=600 {
            let now = start + period * i;
            let arrival = if i % 2 == 0 {
                now + jitter
            } else {
                now - jitter
            };
            assert!(arrival < due + idle_wait(due, due, period, 4, refresh));
            assert!(capture_wait(due, arrival, period, true).is_zero());
            assert!(!can_repeat(true, 4, true, false));
            due = next_frame(due, arrival, period);
        }
        assert_eq!(due, start + period * 601);
    }

    #[test]
    fn repeat_grace_is_bounded_and_respects_idle_and_refresh() {
        let due = Instant::now();
        let period = Duration::from_nanos(16_666_667);
        let refresh = due + SAFETY_REFRESH;
        let grace = Duration::from_millis(4);
        assert_eq!(idle_wait(due, due, period, 4, refresh), grace);
        let almost = due + grace - Duration::from_micros(1);
        assert_eq!(
            idle_wait(due, almost, period, 1, refresh),
            Duration::from_micros(1)
        );
        assert!(idle_wait(due, due + grace, period, 1, refresh).is_zero());
        assert_eq!(idle_wait(due, due, period, 0, refresh), SAFETY_REFRESH);
        assert!(idle_wait(due, due, period, 1, due).is_zero());
        assert_eq!(idle_wait(due, due, period, 1, due + grace / 2), grace / 2);
        let fast = Duration::from_millis(8);
        assert_eq!(idle_wait(due, due, fast, 1, refresh), fast / 4);
    }

    #[test]
    fn input_advances_a_bounded_burst_and_preserves_the_frame_clock() {
        let now = Instant::now();
        let period = Duration::from_millis(16);
        let due = now + period;
        let mut wake = InputWake::new(now);
        wake.hint(now);
        assert_eq!(wake.wait(due, now, period, false), period);
        assert_eq!(wake.wait(due, now, period, true), Duration::from_millis(2));
        let first = now + Duration::from_millis(7);
        assert!(wake.wait(due, first, period, true).is_zero());
        wake.captured(first, true);
        let second = now + Duration::from_millis(12);
        assert!(wake.wait(due + period, second, period, true).is_zero());
        wake.captured(second, true);
        let mut deadline = due + period * 2;
        for (elapsed_ms, wait_ms) in [(19, 5), (34, 6), (52, 4), (74, 0)] {
            let paint = now + Duration::from_millis(elapsed_ms);
            let wait = wake.wait(deadline, paint, period, true);
            assert_eq!(wait, Duration::from_millis(wait_ms));
            assert_eq!(
                wake.wait(deadline, paint, period, false),
                capture_wait(deadline, paint, period, false)
            );
            wake.captured(paint + wait, true);
            deadline = next_frame(deadline, paint + wait, period);
        }
        assert_eq!(deadline, now + period * 7);
        assert_eq!(
            wake.wait(deadline, wake.last, period, true),
            capture_wait(deadline, wake.last, period, true)
        );
    }

    #[test]
    fn incremental_redraw_after_idle_preempts_later_deadlines() {
        let now = Instant::now();
        let period = Duration::from_nanos(16_666_667);
        let mut wake = InputWake::new(now - period);
        let mut due = now;
        wake.hint(now);
        for ms in [0, 10, 17, 36, 55, 81] {
            let paint = now + Duration::from_millis(ms);
            assert!(wake.wait(due, paint, period, true).is_zero());
            wake.captured(paint, true);
            due = next_frame(due, paint, period);
        }
    }

    #[test]
    fn successive_paints_are_spaced_and_cannot_build_up_credit() {
        let now = Instant::now();
        let period = Duration::from_nanos(16_666_667);
        let mut due = now + period;
        let mut wake = InputWake::new(now);
        for i in 0..600 {
            if i % u32::from(INPUT_PAINTS) == 0 {
                wake.hint(wake.last);
            }
            let wait = wake.wait(due, wake.last, period, true);
            if wake.paints < INPUT_PAINTS - 1 {
                assert!(wait >= period / 3);
            }
            let at = wake.last + wait;
            assert!(due.saturating_duration_since(at) <= period + period / 2);
            wake.captured(at, true);
            due = next_frame(due, at, period);
        }
        assert_eq!(due, now + 601 * period);
    }

    #[test]
    fn repeats_yield_to_input_until_damage_or_short_timeout() {
        let now = Instant::now();
        let mut wake = InputWake::new(now);
        assert!(wake.defer_repeat(now).is_zero());
        wake.hint(now);
        assert_eq!(wake.defer_repeat(now), PAINT_GRACE);
        assert!(wake.defer_repeat(now + PAINT_GRACE).is_zero());
        wake.hint(now);
        wake.captured(now + Duration::from_millis(1), true);
        assert!(wake.defer_repeat(now + Duration::from_millis(2)).is_zero());
    }

    #[test]
    fn delayed_damage_keeps_hint_across_repeat_but_expired_hint_does_nothing() {
        let now = Instant::now();
        let period = Duration::from_millis(16);
        let mut wake = InputWake::new(now);
        wake.hint(now);
        wake.captured(now + period, false);
        let paint = now + period + Duration::from_millis(6);
        assert!(wake.wait(now + period * 2, paint, period, true).is_zero());
        let expired = now + INPUT_WINDOW;
        assert_eq!(
            wake.wait(expired + period, expired, period, true),
            capture_wait(expired + period, expired, period, true)
        );
    }

    #[test]
    fn input_spam_cannot_bypass_minimum_gap_or_frame_budget() {
        let now = Instant::now();
        let period = Duration::from_millis(16);
        let mut due = now + period;
        let mut wake = InputWake::new(now);
        for i in 0..600 {
            if i % 2 == 0 {
                wake.hint(wake.last);
            }
            let wait = wake.wait(due, wake.last, period, true);
            assert!(wait >= Duration::from_millis(2));
            let at = wake.last + wait;
            wake.captured(at, true);
            due = next_frame(due, at, period);
        }
        assert_eq!(due, now + period * 601);
        assert!(wake.last >= now + period * 598);
    }

    #[test]
    fn repeat_requires_clean_tracked_tail() {
        assert!(can_repeat(true, 4, false, false));
        assert!(!can_repeat(false, 4, false, false));
        assert!(!can_repeat(true, 0, false, false));
        assert!(!can_repeat(true, 4, true, false));
        assert!(!can_repeat(true, 4, false, true));
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn converted_frame_can_repeat_before_new_pixels() -> Result<()> {
        let mut codec = Encoder::new(160, 90, 60, 2000)?;
        assert!(codec.repeat().is_err());
        let mut pixels = vec![0u8; codec.size];
        // SAFETY: the vector contains one complete packed frame.
        let first = unsafe { codec.encode(pixels.as_ptr(), true)? };
        let repeat = codec.repeat()?;
        pixels.fill(255);
        // SAFETY: only the contents of the vector changed.
        let changed = unsafe { codec.encode(pixels.as_ptr(), false)? };
        assert_ne!(first, repeat);
        assert_ne!(changed, repeat);
        assert!(
            repeat
                .windows(4)
                .any(|v| v[..3] == [0, 0, 1] && v[3] & 31 == 1)
        );
        Ok(())
    }

    #[test]
    fn isolated_paints_and_repeats_keep_still_quality() {
        let size = 1920 * 1080 * 4;
        let mut count = 0;
        for _ in 0..MOTION_STREAK {
            assert!(count < MOTION_STREAK);
            count = update_streak(count, 8000, size, false);
        }
        assert_eq!(count, MOTION_STREAK);
        assert_eq!(update_streak(count, 8000, size, false), MOTION_STREAK);
        assert_eq!(update_streak(count, 8000, size, true), 0);
        assert_eq!(update_streak(count, 200, size, false), 0);
    }
    #[test]
    fn changes_restart_a_bounded_tail_then_allow_idle() {
        let mut left = followups(0, true);
        assert_eq!(left, 4);
        left = followups(left, false);
        assert_eq!(left, 3);
        left = followups(left, true);
        for expected in [3, 2, 1, 0, 0] {
            left = followups(left, false);
            assert_eq!(left, expected);
        }
    }

    #[test]
    fn refresh_retries_once_then_backs_off() {
        let start = Instant::now();
        let retry = refresh_after(start, true);
        assert_eq!(retry - start, Duration::from_secs(2));
        let later = refresh_after(retry, false);
        assert_eq!(later - retry, Duration::from_secs(30));
    }

    #[test]
    fn reject_odd_or_excessive_dimensions() {
        assert_eq!(frame_size(1920, 1080).unwrap(), 8294400);
        for (w, h) in [
            (0, 0),
            (1919, 1080),
            (1920, 1079),
            (4096, 4096),
            (65534, 16),
        ] {
            assert!(frame_size(w, h).is_err());
        }
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn annex_b_idr_contains_headers_after_refresh() -> Result<()> {
        let mut codec = Encoder::new(160, 90, 60, 2000)?;
        let mut pixels = vec![0u8; codec.size];
        for (i, force) in [true, false, true].into_iter().enumerate() {
            pixels[0] = i as u8;
            // SAFETY: owned packed frame with exactly the validated size.
            let frame = unsafe { codec.encode(pixels.as_ptr(), force)? };
            let types: Vec<_> = frame
                .windows(4)
                .filter(|v| v[..3] == [0, 0, 1])
                .map(|v| v[3] & 31)
                .collect();
            if force {
                assert!(
                    types.contains(&7) && types.contains(&8) && types.contains(&5),
                    "{types:?}"
                );
            } else {
                assert!(types.contains(&1), "{types:?}");
            }
        }
        Ok(())
    }
}
