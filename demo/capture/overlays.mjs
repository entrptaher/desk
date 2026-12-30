// Render the video overlays with headless Chrome. Values come from the
// measurement taken during the recorded take, never from an earlier run.
// Usage: node overlays.mjs --out DIR --fps 43 --rtt 268 [--route "direct UDP"]
//        [--host "St. Louis, US"] [--viewer "Comilla, BD"]
import fs from 'node:fs'
import path from 'node:path'
import { execFileSync } from 'node:child_process'

const args = process.argv.slice(2)
const opt = (name, fallback) => {
  const i = args.indexOf('--' + name)
  return i === -1 ? fallback : args[i + 1]
}
const out = opt('out', '/tmp/desk-take/overlays')
const fps = opt('fps', '--')
const rtt = opt('rtt', '--')
const route = opt('route', 'direct UDP')
const host = opt('host', 'host')
const viewer = opt('viewer', 'viewer')
const chrome = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'

fs.mkdirSync(out, { recursive: true })

const base = `*{box-sizing:border-box;margin:0;padding:0}
html,body{width:1920px;height:1080px;overflow:hidden}
body{font-family:system-ui,-apple-system,"SF Pro Display","Helvetica Neue",sans-serif;color:#f3f6fa;
  -webkit-font-smoothing:antialiased}
.muted{color:#97a4b6}
.accent{color:#5eead4}
code{font-family:"SF Mono",ui-monospace,Menlo,monospace}`

const card = (body) => `<!doctype html><meta charset="utf-8"><style>${base}
body{background:#0a0d13;display:flex;align-items:center;padding:0 150px}
h1{font-size:88px;line-height:1.08;font-weight:680;letter-spacing:-.02em}
.sub{margin-top:44px;font-size:32px;font-weight:450}
.rule{width:96px;height:6px;background:#5eead4;border-radius:3px;margin-bottom:52px}
</style>${body}`

const pill = (body) => `<!doctype html><meta charset="utf-8"><style>${base}
body{background:transparent}
.tag{position:absolute;left:56px;bottom:52px;display:flex;align-items:center;gap:20px;
  background:rgba(10,13,19,.88);border:1px solid rgba(255,255,255,.14);border-radius:18px;
  padding:18px 30px 18px 20px}
.num{font-size:30px;font-weight:700;background:#5eead4;color:#06110f;border-radius:12px;
  width:52px;height:52px;display:flex;align-items:center;justify-content:center}
.txt{font-size:34px;font-weight:600;letter-spacing:-.01em}
</style>${body}`

const hud = `<!doctype html><meta charset="utf-8"><style>${base}
body{background:transparent}
.box{position:absolute;right:56px;bottom:52px;background:rgba(10,13,19,.9);
  border:1px solid rgba(255,255,255,.14);border-radius:20px;padding:26px 34px 24px}
.row{display:flex;gap:56px;align-items:flex-end}
.big{font-size:64px;font-weight:700;letter-spacing:-.02em;line-height:1}
.unit{font-size:28px;font-weight:600;margin-left:8px}
.cap{font-size:22px;margin-top:10px;letter-spacing:.02em}
.foot{margin-top:20px;padding-top:16px;border-top:1px solid rgba(255,255,255,.12);font-size:21px}
</style><div class="box">
  <div class="row">
    <div><div class="big">${fps}<span class="unit accent">fps</span></div><div class="cap muted">frames shown</div></div>
    <div><div class="big">${rtt}<span class="unit accent">ms</span></div><div class="cap muted">round trip</div></div>
  </div>
  <div class="foot muted">${route} &middot; ${host} &rarr; ${viewer} &middot; measured during this segment</div>
</div>`

const pages = {
  'title.png': card(`<div><div class="rule"></div>
    <h1>One command turns a Linux box<br>into a desktop in your browser.</h1>
    <div class="sub muted">Recorded end to end &mdash; box in ${host}; browser in ${viewer}.</div></div>`),
  'end.png': card(`<div><div class="rule"></div>
    <h1>One command.<br>A desktop in your browser.</h1>
    <div class="sub"><code>./desk-instabox my-box</code></div>
    <div class="sub muted" style="margin-top:18px">The link controls the desktop. <code>desk stop</code> revokes it.</div></div>`),
  'beat1.png': pill(`<div class="tag"><div class="num">1</div><div class="txt">Run one command</div></div>`),
  'beat2.png': pill(`<div class="tag"><div class="num">2</div><div class="txt">Open the link</div></div>`),
  'beat3.png': pill(`<div class="tag"><div class="num">3</div><div class="txt">Work in it</div></div>`),
  'hud.png': hud,
}

for (const [name, html] of Object.entries(pages)) {
  const file = path.join(out, name.replace(/\.png$/, '.html'))
  fs.writeFileSync(file, html)
  execFileSync(chrome, [
    '--headless=new', '--disable-gpu', '--hide-scrollbars', '--no-first-run',
    '--force-device-scale-factor=1', '--window-size=1920,1080',
    '--default-background-color=00000000',
    `--screenshot=${path.join(out, name)}`,
    'file://' + file,
  ], { stdio: ['ignore', 'ignore', 'ignore'] })
  console.log('wrote', path.join(out, name))
}
