// Save a screenshot of the Desk tab as the browser renders it.
// Usage: [WAIT=ms] node shot.mjs out.png
import fs from 'node:fs'
import { deskTab, connect, sleep } from './cdp.mjs'

const target = await deskTab()
const client = await connect(target)
await sleep(Number(process.env.WAIT ?? 0))
const shot = await client.send('Page.captureScreenshot', { format: 'png' })
fs.writeFileSync(process.argv[2], Buffer.from(shot.data, 'base64'))
client.close()
