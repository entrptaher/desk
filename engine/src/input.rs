//! XTEST input for one authenticated desktop session, on its own blocking thread.
use anyhow::{Result, ensure};
use serde::Deserialize;
use std::{
    collections::HashMap,
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
};
use tokio::sync::mpsc::Receiver;
use x11rb::{
    CURRENT_TIME,
    connection::Connection,
    protocol::{
        xproto::{
            BUTTON_PRESS_EVENT, BUTTON_RELEASE_EVENT, ConnectionExt as _, KEY_PRESS_EVENT,
            KEY_RELEASE_EVENT, MOTION_NOTIFY_EVENT, Window,
        },
        xtest::ConnectionExt as _,
    },
    rust_connection::RustConnection,
};

#[derive(Debug, Deserialize)]
#[serde(tag = "type", rename_all = "lowercase", deny_unknown_fields)]
enum Event {
    Move {
        x: u16,
        y: u16,
    },
    Button {
        x: u16,
        y: u16,
        button: u8,
        down: bool,
    },
    Wheel {
        x: u16,
        y: u16,
        dx: i8,
        dy: i8,
    },
    Key {
        code: String,
        down: bool,
    },
    Release,
}

// KeyboardEvent.code, resolved through the X server's keymap. Never accept a
// raw keycode from the network. The remote desktop handles modifier state.
fn keysym(code: &str) -> Option<u32> {
    match code.as_bytes() {
        [b'K', b'e', b'y', c @ b'A'..=b'Z'] => return Some(c.to_ascii_lowercase().into()),
        [b'D', b'i', b'g', b'i', b't', c @ b'0'..=b'9'] => return Some((*c).into()),
        [b'F', b'1'..=b'9'] | [b'F', b'1', b'0'..=b'9'] | [b'F', b'2', b'0'..=b'4'] => {
            return Some(0xffbd + code[1..].parse::<u32>().ok()?);
        }
        _ => {}
    }
    Some(match code {
        "Backspace" => 0xff08,
        "Tab" => 0xff09,
        "Enter" => 0xff0d,
        "Escape" => 0xff1b,
        "Delete" => 0xffff,
        "Insert" => 0xff63,
        "Home" => 0xff50,
        "ArrowLeft" => 0xff51,
        "ArrowUp" => 0xff52,
        "ArrowRight" => 0xff53,
        "ArrowDown" => 0xff54,
        "PageUp" => 0xff55,
        "PageDown" => 0xff56,
        "End" => 0xff57,
        "ShiftLeft" => 0xffe1,
        "ShiftRight" => 0xffe2,
        "ControlLeft" => 0xffe3,
        "ControlRight" => 0xffe4,
        "CapsLock" => 0xffe5,
        "AltLeft" => 0xffe9,
        "AltRight" => 0xffea,
        "MetaLeft" => 0xffeb,
        "MetaRight" => 0xffec,
        "ContextMenu" => 0xff67,
        "NumLock" => 0xff7f,
        "NumpadEnter" => 0xff8d,
        "NumpadAdd" => 0xffab,
        "NumpadSubtract" => 0xffad,
        "NumpadMultiply" => 0xffaa,
        "NumpadDivide" => 0xffaf,
        "Numpad0" => 0xff9e,
        "Numpad1" => 0xff9c,
        "Numpad2" => 0xff99,
        "Numpad3" => 0xff9b,
        "Numpad4" => 0xff96,
        "Numpad5" => 0xff9d,
        "Numpad6" => 0xff98,
        "Numpad7" => 0xff95,
        "Numpad8" => 0xff97,
        "Numpad9" => 0xff9a,
        "NumpadDecimal" => 0xff9f,
        "Space" => 32,
        "Backquote" => 96,
        "Minus" => 45,
        "Equal" => 61,
        "BracketLeft" => 91,
        "BracketRight" => 93,
        "Backslash" => 92,
        "Semicolon" => 59,
        "Quote" => 39,
        "Comma" => 44,
        "Period" => 46,
        "Slash" => 47,
        _ => return None,
    })
}

// Fixed-point, inclusive screen coordinates. Rounding preserves every
// original pixel when the desktop is displayed at native size.
fn pixel(value: u16, size: u16) -> i16 {
    ((u32::from(value) * u32::from(size - 1) + 32767) / 65535) as i16
}

#[derive(Clone, Copy, PartialEq)]
enum Held {
    Key(u8),
    Button(u8),
}

impl Held {
    fn send(self, input: &Input, down: bool) -> Result<()> {
        let (event, detail) = match self {
            Self::Key(key) => (
                if down {
                    KEY_PRESS_EVENT
                } else {
                    KEY_RELEASE_EVENT
                },
                key,
            ),
            Self::Button(btn) => (
                if down {
                    BUTTON_PRESS_EVENT
                } else {
                    BUTTON_RELEASE_EVENT
                },
                btn,
            ),
        };
        // Only real key/button transitions (including wheel steps) reach here.
        // Flag before XTEST so capture sees the hint on the resulting damage.
        input.urgent.store(true, Ordering::Relaxed);
        input
            .x
            .xtest_fake_input(event, detail, CURRENT_TIME, 0, 0, 0, 0)?;
        Ok(())
    }
}

struct Input {
    urgent: Arc<AtomicBool>,
    x: RustConnection,
    root: Window,
    width: u16,
    height: u16,
    keys: HashMap<u32, u8>,
    held: Vec<Held>,
}

impl Input {
    fn new(urgent: Arc<AtomicBool>) -> Result<Self> {
        let (x, screen) = x11rb::connect(None)?;
        x.xtest_get_version(2, 2)?.reply()?;
        let setup = x.setup();
        let screen = &setup.roots[screen];
        let root = screen.root;
        let (width, height) = (screen.width_in_pixels, screen.height_in_pixels);
        ensure!(
            (1..=32768).contains(&width) && (1..=32768).contains(&height),
            "Invalid X11 screen dimensions"
        );
        let first = setup.min_keycode;
        let keymap = x
            .get_keyboard_mapping(first, setup.max_keycode - first + 1)?
            .reply()?;
        let mut keys = HashMap::new();
        let stride = usize::from(keymap.keysyms_per_keycode);
        ensure!(stride > 0, "Empty X11 keymap");
        for (code, syms) in (first..=setup.max_keycode).zip(keymap.keysyms.chunks_exact(stride)) {
            keys.entry(syms[0]).or_insert(code);
        }
        Ok(Self {
            urgent,
            x,
            root,
            width,
            height,
            keys,
            held: vec![],
        })
    }

    fn move_to(&self, x: u16, y: u16) -> Result<()> {
        self.x.xtest_fake_input(
            MOTION_NOTIFY_EVENT,
            0,
            CURRENT_TIME,
            self.root,
            pixel(x, self.width),
            pixel(y, self.height),
            0,
        )?;
        Ok(())
    }

    fn change(&mut self, item: Held, down: bool) -> Result<()> {
        match (down, self.held.iter().position(|i| *i == item)) {
            (true, None) => self.held.push(item),
            (false, Some(i)) => {
                self.held.remove(i);
            }
            _ => return Ok(()),
        }
        item.send(self, down)
    }

    fn release(&mut self) -> Result<()> {
        while let Some(item) = self.held.pop() {
            item.send(self, false)?;
        }
        self.x.flush()?;
        Ok(())
    }

    fn handle(&mut self, e: Event) -> Result<()> {
        match e {
            Event::Move { x, y } => self.move_to(x, y)?,
            Event::Button { x, y, button, down } => {
                let Some(&b) = [1, 2, 3, 8, 9].get(usize::from(button)) else {
                    return Ok(());
                };
                self.move_to(x, y)?;
                self.change(Held::Button(b), down)?;
            }
            Event::Wheel { x, y, dx, dy } => {
                self.move_to(x, y)?;
                for (steps, b) in [
                    (dy, if dy < 0 { 4 } else { 5 }),
                    (dx, if dx < 0 { 6 } else { 7 }),
                ] {
                    for _ in 0..steps.unsigned_abs().min(5) {
                        Held::Button(b).send(self, true)?;
                        Held::Button(b).send(self, false)?;
                    }
                }
            }
            Event::Key { code, down } => {
                if let Some(&key) = keysym(&code).and_then(|s| self.keys.get(&s)) {
                    self.change(Held::Key(key), down)?;
                }
            }
            Event::Release => return self.release(),
        }
        self.x.flush()?;
        Ok(())
    }
}

impl Drop for Input {
    fn drop(&mut self) {
        let _ = self.release();
    }
}

fn parse(raw: &str) -> Option<Event> {
    if raw.len() > 256 {
        return None;
    }
    serde_json::from_str(raw).ok()
}

pub fn run(mut rx: Receiver<String>, urgent: Arc<AtomicBool>) -> Result<()> {
    let mut input = Input::new(urgent)?;
    while let Some(raw) = rx.blocking_recv() {
        if let Some(event) = parse(&raw) {
            input.handle(event)?;
        }
    }
    input.release()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn native_pixels_round_trip() {
        for size in [1, 1920, 1080, 4096, 32768] {
            for i in 0..size {
                let encoded = (i as f64 * 65535.0 / f64::from((size - 1).max(1))).round() as u16;
                assert_eq!(pixel(encoded, size), i as i16);
            }
        }
    }
    #[test]
    fn hotkeys_and_invalid_codes() {
        assert_eq!(keysym("ControlLeft"), Some(0xffe3));
        assert_eq!(keysym("KeyA"), Some(97));
        assert_eq!(keysym("Digit2"), Some(50));
        assert_eq!(keysym("Digit1"), Some(49));
        assert_eq!(keysym("Backspace"), Some(0xff08));
        assert_eq!(keysym("Enter"), Some(0xff0d));
        assert_eq!(keysym("F12"), Some(0xffc9));
        for code in ["Keya", "Digit20", "F0", "F25", "127", "F０"] {
            assert_eq!(keysym(code), None)
        }
    }
    #[test]
    fn reject_unknown_or_unbounded_fields() {
        assert!(matches!(
            parse(r#"{"type":"move","x":0,"y":65535}"#),
            Some(Event::Move { x: 0, y: 65535 })
        ));
        for bad in [
            r#"{"type":"move","x":-1,"y":5}"#,
            r#"{"type":"move","x":65536,"y":0}"#,
            r#"{"type":"key","code":"KeyA","down":1}"#,
            r#"{"type":"button","x":5,"y":3,"down":true,"button":0,"raw":0}"#,
            "not json",
        ] {
            assert!(parse(bad).is_none());
        }
        assert!(parse(&" ".repeat(257)).is_none());
    }
}
