// Drive the remote desktop through the Desk tab, one step per argument, so a
// recorded take can be scripted with explicit waits.
//   node act.mjs 'wait:1500' 'click:32,1050' 'wait:800' 'click:389,607'
//     'wait:2500' 'keys:Control+Shift+plus' 'type:uname -srm && nproc' 'enter'
// Steps: keys:<Chord>, type:<text>, enter, wait:<ms>, click:<x>,<y>,
//        dblclick:<x>,<y>, glide:<x>,<y>
// Clicks and glides also move the real macOS cursor to the same spot, so the
// pointer is visible in a screen recording.
import { execFileSync } from 'node:child_process'
import { deskTab, connect, type, press, combo, click, doubleClick, sleep, viewportOrigin } from './cdp.mjs'

const steps = process.argv.slice(2)
const target = await deskTab()
const client = await connect(target)
const origin = await viewportOrigin(client)
const cursor = process.env.CURSOR ?? '/tmp/desk-take/cursor'
const delay = Number(process.env.TYPE_DELAY ?? 70)
const glide = (x, y) => execFileSync(cursor, [
  'glide', String(Math.round(origin.x + x)), String(Math.round(origin.y + y)), '18', '12',
], { stdio: 'ignore' })

for (const step of steps) {
  const cut = step.indexOf(':')
  const name = cut === -1 ? step : step.slice(0, cut)
  const value = cut === -1 ? '' : step.slice(cut + 1)
  if (name === 'keys') await combo(client, value.split('+'))
  else if (name === 'type') await type(client, value, { delay })
  else if (name === 'enter') await press(client, 'Enter')
  else if (name === 'wait') await sleep(Number(value))
  else if (name === 'glide') {
    const [x, y] = value.split(',').map(Number)
    glide(x, y)
  } else if (name === 'click') {
    const [x, y] = value.split(',').map(Number)
    glide(x, y)
    await sleep(180)
    await click(client, x, y)
  } else if (name === 'dblclick') {
    const [x, y] = value.split(',').map(Number)
    glide(x, y)
    await sleep(180)
    await doubleClick(client, x, y)
  } else throw new Error('unknown step: ' + step)
  console.log('done', step.slice(0, 40))
}
client.close()
