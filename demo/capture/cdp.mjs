// Minimal Chrome DevTools Protocol client for the Desk capture.
// The debugging port stays on loopback and belongs to a throwaway profile.
import { setTimeout as sleep } from 'node:timers/promises'

const HOST = '127.0.0.1'
export const PORT = Number(process.env.CDP_PORT || 9333)

export { sleep }

export async function list() {
  const res = await fetch(`http://${HOST}:${PORT}/json/list`, { redirect: 'error', signal: AbortSignal.timeout(5000) })
  return res.json()
}

export async function connect(target) {
  const url = new URL(target.webSocketDebuggerUrl)
  if (url.protocol !== 'ws:' || url.hostname !== HOST || Number(url.port) !== PORT) throw new Error('unexpected debugger address')
  const socket = new WebSocket(url)
  let id = 0
  const pending = new Map()
  const listeners = new Set()
  socket.addEventListener('message', (event) => {
    const message = JSON.parse(event.data)
    if (message.id && pending.has(message.id)) {
      const { resolve, reject, timer } = pending.get(message.id)
      pending.delete(message.id)
      clearTimeout(timer)
      if (message.error) reject(new Error(message.error.message))
      else resolve(message.result)
      return
    }
    if (message.method) for (const listener of listeners) listener(message)
  })
  await new Promise((ok, fail) => { socket.onopen = ok; socket.onerror = fail })
  const send = (method, params = {}, timeout = 20000) => new Promise((resolve, reject) => {
    const n = ++id
    const timer = setTimeout(() => { pending.delete(n); reject(new Error(`timeout: ${method}`)) }, timeout)
    pending.set(n, { resolve, reject, timer })
    socket.send(JSON.stringify({ id: n, method, params }))
  })
  return { send, on: (listener) => listeners.add(listener), close: () => socket.close() }
}

export async function page(match = () => true) {
  const pages = await list()
  const found = pages.find((p) => p.type === 'page' && match(p))
  if (!found) throw new Error('no matching tab: ' + JSON.stringify(pages.map((p) => [p.type, p.title, p.url])))
  return found
}

export const deskTab = () => page((p) => p.title === 'Desk' || p.url.includes('.instabox.tech/'))

export async function evaluate(client, expression) {
  const { result, exceptionDetails } = await client.send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
  if (exceptionDetails) throw new Error('evaluate failed: ' + JSON.stringify(exceptionDetails).slice(0, 400))
  return result.value
}

export async function geometry(client) {
  return evaluate(client, `(() => { const v = document.querySelector('video')
    return { screenX, screenY, outerWidth, outerHeight, innerWidth, innerHeight,
      dpr: devicePixelRatio, zoom: visualViewport ? visualViewport.scale : null,
      video: v ? { w: v.videoWidth, h: v.videoHeight, x: v.getBoundingClientRect().x, y: v.getBoundingClientRect().y,
        width: v.getBoundingClientRect().width, height: v.getBoundingClientRect().height } : null } })()`)
}

export async function setWindow(client, bounds) {
  const { windowId } = await client.send('Browser.getWindowForTarget')
  await client.send('Browser.setWindowBounds', { windowId, bounds: { windowState: 'normal', ...bounds } })
  await sleep(400)
}

// Screen position of the page viewport, in points. The page reports zeros for
// window coordinates once it has navigated, so the window bounds are used.
export async function viewportOrigin(client) {
  const { windowId } = await client.send('Browser.getWindowForTarget')
  const { bounds } = await client.send('Browser.getWindowBounds', { windowId })
  const g = await geometry(client)
  return { x: bounds.left ?? 0, y: (bounds.top ?? 0) + (bounds.height - g.innerHeight) }
}

// Size the window until the page viewport is exactly width x height.
export async function fitViewport(client, width, height, left = 0, top = 25) {
  let outer = { width, height: height + 120 }
  for (let attempt = 0; attempt < 6; attempt++) {
    await setWindow(client, { left, top, ...outer })
    const g = await geometry(client)
    if (g.innerWidth === width && g.innerHeight === height) return g
    outer = { width: outer.width + (width - g.innerWidth), height: outer.height + (height - g.innerHeight) }
  }
  throw new Error('could not fit the viewport: ' + JSON.stringify(await geometry(client)))
}

const KEYS = {
  Enter: { code: 'Enter', keyCode: 13, text: '\r' },
  Tab: { code: 'Tab', keyCode: 9, text: '\t' },
  Backspace: { code: 'Backspace', keyCode: 8 },
  Escape: { code: 'Escape', keyCode: 27 },
  ' ': { code: 'Space', keyCode: 32, text: ' ' },
  equal: { key: '=', code: 'Equal', keyCode: 187 },
  minus: { key: '-', code: 'Minus', keyCode: 189 },
  plus: { key: '+', code: 'Equal', keyCode: 187 },
  zero: { key: '0', code: 'Digit0', keyCode: 48 },
}

function charKey(ch) {
  if (KEYS[ch]) return KEYS[ch]
  const upper = ch.toUpperCase()
  const code = /[A-Z]/.test(upper) ? `Key${upper}` : /[0-9]/.test(ch) ? `Digit${ch}` : undefined
  const keyCode = /[A-Z]/.test(upper) ? upper.charCodeAt(0) : /[0-9]/.test(ch) ? ch.charCodeAt(0) : 0
  return { code, keyCode, text: ch }
}

export async function type(client, text, { delay = 60 } = {}) {
  for (const ch of text) {
    const k = charKey(ch)
    const base = { key: ch, code: k.code, windowsVirtualKeyCode: k.keyCode, nativeVirtualKeyCode: k.keyCode }
    await client.send('Input.dispatchKeyEvent', { type: k.text ? 'keyDown' : 'rawKeyDown', ...base, text: k.text })
    await client.send('Input.dispatchKeyEvent', { type: 'keyUp', ...base })
    await sleep(delay)
  }
}

export async function press(client, key) {
  const k = KEYS[key]
  if (!k) throw new Error('unknown key ' + key)
  const base = { key, code: k.code, windowsVirtualKeyCode: k.keyCode, nativeVirtualKeyCode: k.keyCode }
  await client.send('Input.dispatchKeyEvent', { type: k.text ? 'keyDown' : 'rawKeyDown', ...base, text: k.text })
  await client.send('Input.dispatchKeyEvent', { type: 'keyUp', ...base })
}

const MODIFIERS = {
  Control: { code: 'ControlLeft', keyCode: 17, bit: 2 },
  Alt: { code: 'AltLeft', keyCode: 18, bit: 1 },
  Shift: { code: 'ShiftLeft', keyCode: 16, bit: 8 },
  Meta: { code: 'MetaLeft', keyCode: 91, bit: 4 },
}

// Press a chord such as Control+Alt+t. The last part is the key itself.
export async function combo(client, parts) {
  const chord = parts.map((part) => {
    const modifier = MODIFIERS[part]
    if (modifier) return { key: part, code: modifier.code, keyCode: modifier.keyCode, bit: modifier.bit }
    const k = charKey(part)
    return { key: k.key ?? part, code: k.code, keyCode: k.keyCode, bit: 0 }
  })
  let mask = 0
  const held = []
  for (const event of chord) {
    mask |= event.bit
    held.push(event)
    await client.send('Input.dispatchKeyEvent', {
      type: 'rawKeyDown', key: event.key, code: event.code,
      windowsVirtualKeyCode: event.keyCode, nativeVirtualKeyCode: event.keyCode, modifiers: mask,
    })
  }
  for (const event of held.reverse()) {
    mask &= ~event.bit
    await client.send('Input.dispatchKeyEvent', {
      type: 'keyUp', key: event.key, code: event.code,
      windowsVirtualKeyCode: event.keyCode, nativeVirtualKeyCode: event.keyCode, modifiers: mask,
    })
  }
}

export async function mouse(client, type, x, y, { button = 'none', buttons = 0, clickCount = 0 } = {}) {
  await client.send('Input.dispatchMouseEvent', { type, x, y, button, buttons, clickCount, pointerType: 'mouse' })
}

export async function click(client, x, y) {
  await mouse(client, 'mouseMoved', x, y)
  await mouse(client, 'mousePressed', x, y, { button: 'left', buttons: 1, clickCount: 1 })
  await mouse(client, 'mouseReleased', x, y, { button: 'left', buttons: 0, clickCount: 1 })
}

export async function doubleClick(client, x, y) {
  await mouse(client, 'mouseMoved', x, y)
  for (const clickCount of [1, 2]) {
    await mouse(client, 'mousePressed', x, y, { button: 'left', buttons: 1, clickCount })
    await mouse(client, 'mouseReleased', x, y, { button: 'left', buttons: 0, clickCount })
  }
}

export async function drag(client, path, { steps = 30, delay = 16 } = {}) {
  const [from, ...rest] = path
  await mouse(client, 'mouseMoved', from[0], from[1])
  await mouse(client, 'mousePressed', from[0], from[1], { button: 'left', buttons: 1, clickCount: 1 })
  for (const [x, y] of rest) {
    const [px, py] = [from[0], from[1]]
    for (let i = 1; i <= steps; i++) {
      const t = i / steps
      await mouse(client, 'mouseMoved', px + (x - px) * t, py + (y - py) * t, { button: 'left', buttons: 1 })
      await sleep(delay)
    }
    from[0] = x
    from[1] = y
  }
  const last = rest[rest.length - 1] || from
  await mouse(client, 'mouseReleased', last[0], last[1], { button: 'left', buttons: 0, clickCount: 1 })
}
