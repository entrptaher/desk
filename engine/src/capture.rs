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
// recovery normally comes from PLI or x264's own active-frame key interval.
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
    fn desk_encoder_frame(enc: *mut c_void, bgrx: *const u8, idr: i32, data: *mut *const u8)
    -> i32;
    fn desk_encoder_close(enc: *mut c_void);
}

struct Encoder {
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
        // SAFETY: the handle is live and uniquely borrowed. The caller
        // guarantees the pixel buffer, and data is an out-parameter.
        let len =
            unsafe { desk_encoder_frame(self.handle.as_ptr(), pixels, i32::from(idr), &mut data) };
        ensure!(len > 0 && !data.is_null(), "x264 failed to return a frame");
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
    tx: mpsc::Sender<Bytes>,
    stop: Arc<AtomicBool>,
    keyframe: Arc<AtomicBool>,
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
    let mut first = true;
    let mut dirty = true;
    let mut remaining = 0;
    while !stop.load(Ordering::Relaxed) && !tx.is_closed() {
        while let Some(event) = conn.poll_for_event()? {
            match event {
                Event::DamageNotify(_) => dirty = true,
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
        if now < next {
            thread::sleep((next - now).min(Duration::from_millis(20)));
            continue;
        }
        if tracker.is_some()
            && remaining == 0
            && !dirty
            && now < refresh
            && !keyframe.load(Ordering::Relaxed)
        {
            wait_for_change(&conn, refresh - now)?;
            continue;
        }
        // Reserve *before* capture. Skipping a compressed P-frame here
        // would leave all subsequent frames referencing unseen pixels.
        let Ok(slot) = tx.try_reserve() else {
            thread::sleep(Duration::from_millis(1));
            continue;
        };
        let idr = keyframe.swap(false, Ordering::Relaxed) || now >= refresh;
        let repeat = can_repeat(tracker.is_some(), remaining, dirty, idr);
        if let Some(id) = tracker.filter(|_| !repeat) {
            // Clear before GetImage on this connection so any later change
            // creates another event, including changes while we encode.
            conn.damage_subtract(id, x11rb::NONE, x11rb::NONE)?;
        }
        let format = ImageFormat::Z_PIXMAP;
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
            // SAFETY: checked the vector size and keep the reply alive.
            unsafe { encoder.encode(reply.data.as_ptr(), idr)? }
        };
        slot.send(frame);
        remaining = followups(remaining, dirty || idr);
        dirty = false;
        if now >= refresh {
            refresh = refresh_after(now, first);
            first = false;
        }
        next = next_frame(next, now, period);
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
