// Print the capture window geometry, optionally fitting the viewport first.
import { page, connect, fitViewport, geometry } from './cdp.mjs'

const width = Number(process.argv[2] ?? 0)
const height = Number(process.argv[3] ?? 0)
const target = await page()
const client = await connect(target)
const g = width && height ? await fitViewport(client, width, height) : await geometry(client)
console.log(JSON.stringify(g))
client.close()
