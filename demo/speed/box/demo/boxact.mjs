// Drive the Desk tab from inside the client box with real X input, so the
// recording shows the pointer a person would move and the remote desktop gets a
// single input stream.
//   bun boxact.mjs 'ready:30000' 'wait:1500' 'click:32,967' 'drag:958,225;500,250'
// Steps: ready:<ms>, wait:<ms>, click:<x>,<y>, dblclick:<x>,<y>, keys:<Chord>,
//        type:<text>, enter, glide:<x,y;x,y>, drag:<x,y;x,y;...>
// Page coordinates: the video fills the page, so they are also the coordinates
// on the remote desktop. Env: DRAG_PX_PER_STEP, DRAG_DELAY, DRAG_SETTLE,
// DRAG_HOLD (seconds for the three timings).
import { execFileSync } from 'node:child_process'
import { deskTab, connect, sleep, evaluate, viewportOrigin } from './capture/cdp.mjs'

const steps = process.argv.slice(2)
let target
for (let attempt = 0; ; attempt++) {
  try {
    target = await deskTab()
    break
  } catch (error) {
    if (attempt >= 60) throw error
    await sleep(500)
  }
}
const client = await connect(target)
const origin = await viewportOrigin(client)
const at = (x, y) => `${Math.round(x + origin.x)} ${Math.round(y + origin.y)}`
const run = (lines) => execFileSync('xdotool', ['-'], {
  input: lines.join('\n') + '\n', stdio: ['pipe', 'ignore', 'ignore'],
})
const timing = (name, fallback) => Number(process.env[name] ?? fallback)
const stepsFor = (distance) =>
  Math.max(6, Math.round(distance / timing('DRAG_PX_PER_STEP', 15)))

async function ready(timeout) {
  const deadline = Date.now() + timeout
  while (Date.now() < deadline) {
    const state = await evaluate(client, `(() => { const v = document.querySelector('video')
      return v ? { w: v.videoWidth, h: v.videoHeight, state: v.readyState } : null })()`)
    if (state && state.w > 0 && state.state >= 2) return state
    await sleep(500)
  }
  throw new Error('no video within ' + timeout + ' ms')
}

function glide(points) {
  const delay = timing('DRAG_DELAY', 0.02)
  const [[fx, fy], [tx, ty]] = points
  const count = stepsFor(Math.hypot(tx - fx, ty - fy))
  const lines = []
  for (let i = 0; i <= count; i++) {
    const t = i / count
    lines.push(`mousemove ${at(fx + (tx - fx) * t, fy + (ty - fy) * t)}`, `sleep ${delay}`)
  }
  run(lines)
}

function drag(points) {
  const delay = timing('DRAG_DELAY', 0.02)
  const settle = timing('DRAG_SETTLE', 0)
  const hold = timing('DRAG_HOLD', 0.9)
  const [from, ...rest] = points
  const lines = [`mousemove ${at(from[0], from[1])}`, 'sleep 0.4', 'mousedown 1']
  let [px, py] = from
  for (const [x, y] of rest) {
    const count = stepsFor(Math.hypot(x - px, y - py))
    for (let i = 1; i <= count; i++) {
      const t = i / count
      lines.push(`mousemove ${at(px + (x - px) * t, py + (y - py) * t)}`, `sleep ${delay}`)
    }
    ;[px, py] = [x, y]
    lines.push(`sleep ${settle}`)
  }
  // The window only follows the pointer while the button is down, so hold at
  // the last point long enough for it to arrive before releasing.
  lines.push(`sleep ${hold}`, 'mouseup 1')
  run(lines)
}

for (const step of steps) {
  const cut = step.indexOf(':')
  const name = cut === -1 ? step : step.slice(0, cut)
  const value = cut === -1 ? '' : step.slice(cut + 1)
  if (name === 'ready') console.log('ready', JSON.stringify(await ready(Number(value))))
  else if (name === 'wait') await sleep(Number(value))
  else if (name === 'keys') run([`key ${value}`])
  else if (name === 'type') run([`type --delay 70 ${JSON.stringify(value)}`])
  else if (name === 'enter') run(['key Return'])
  else if (name === 'click') {
    const [x, y] = value.split(',').map(Number)
    run([`mousemove ${at(x, y)}`, 'sleep 0.15', 'click 1'])
  } else if (name === 'dblclick') {
    const [x, y] = value.split(',').map(Number)
    run([`mousemove ${at(x, y)}`, 'sleep 0.15', 'click --repeat 2 --delay 120 1'])
  } else if (name === 'glide') {
    glide(value.split(';').map((pair) => pair.split(',').map(Number)))
  } else if (name === 'drag') {
    drag(value.split(';').map((pair) => pair.split(',').map(Number)))
  } else throw new Error('unknown step: ' + step)
  console.log('done', step.slice(0, 48))
}
client.close()
