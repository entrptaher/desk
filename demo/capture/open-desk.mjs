// Open the Desk link in the capture browser, start the stream and report what
// the client shows. Usage: node open-desk.mjs /path/to/launch.log [screenshot.png]
import fs from 'node:fs'
import { execFileSync } from 'node:child_process'
import { page, connect, evaluate, geometry, click, sleep, viewportOrigin } from './cdp.mjs'

const log = fs.readFileSync(process.argv[2], 'utf8')
const link = (log.match(/https:\/\/\S+/) || [])[0]
if (!link) throw new Error('no link in ' + process.argv[2])
const shotPath = process.argv[3]

const target = await page()
const client = await connect(target)
await client.send('Page.enable')
// The desktop must stay 1920x1080 at 96 DPI even when Chrome renders at 2x, so
// the client is told the page is 1x while the capture keeps crisp browser UI.
if (process.env.DPR_OVERRIDE) {
  await client.send('Page.addScriptToEvaluateOnNewDocument', {
    source: `Object.defineProperty(window, 'devicePixelRatio', { get: () => ${Number(process.env.DPR_OVERRIDE)}, configurable: true })`,
  })
}
await client.send('Page.navigate', { url: link })

const playButton = `(() => { const b = [...document.querySelectorAll('button, [role=button], div')]
  .find((e) => (e.innerText || '').trim() === 'Play Stream')
  if (!b) return null
  const r = b.getBoundingClientRect()
  return { x: r.x + r.width / 2, y: r.y + r.height / 2 } })()`

let started = false
let clicks = 0
let lastClick = 0
const origin = await viewportOrigin(client)
const cursor = process.env.CURSOR ?? '/tmp/desk-take/cursor'
const glide = (x, y) => {
  try {
    execFileSync(cursor, ['glide', String(Math.round(origin.x + x)), String(Math.round(origin.y + y)), '18', '12'], { stdio: 'ignore' })
  } catch {
    // the pointer is decoration; the click still lands through the debugger
  }
}
for (let i = 0; i < Number(process.env.TRIES ?? 180) && !started; i++) {
  await sleep(1000)
  const point = await evaluate(client, playButton).catch(() => null)
  if (point && clicks < 2 && Date.now() - lastClick > 2500) {
    glide(point.x, point.y)
    await sleep(300)
    await click(client, point.x, point.y)
    clicks += 1
    lastClick = Date.now()
    console.log('clicked Play Stream')
  }
  const state = await evaluate(client, `(() => { const v = document.querySelector('video');
    if (!v) return null
    const q = v.getVideoPlaybackQuality()
    return { frames: q.totalVideoFrames, dropped: q.droppedVideoFrames, ready: v.readyState } })()`).catch(() => null)
  if (state && state.frames > 20) started = true
}

const g = await geometry(client)
console.log(JSON.stringify(g))
console.log(JSON.stringify(await evaluate(client, `(() => { const v = document.querySelector('video')
  const q = v.getVideoPlaybackQuality()
  return { title: document.title, ready: v.readyState, frames: q.totalVideoFrames, dropped: q.droppedVideoFrames,
    objectFit: getComputedStyle(v).objectFit, text: (document.body.innerText || '').slice(0, 120) } })()`)))
if (shotPath) {
  const shot = await client.send('Page.captureScreenshot', { format: 'png' })
  fs.writeFileSync(shotPath, Buffer.from(shot.data, 'base64'))
}
client.close()
