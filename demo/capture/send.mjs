// Type into the remote desktop through the Desk tab and press Enter.
// Usage: node send.mjs "text to type" [--enter]
import { deskTab, connect, type, press, sleep } from './cdp.mjs'

const text = process.argv[2] ?? ''
const enter = process.argv.includes('--enter')
const target = await deskTab()
const client = await connect(target)
await type(client, text, { delay: 70 })
if (enter) {
  await sleep(150)
  await press(client, 'Enter')
}
await sleep(500)
client.close()
