#!/usr/bin/env node
// Node 22+. Run beside profile/DevToolsActivePort, or set CDP_PORT.
// node measure.js 45 > samples.jsonl
// Video frames and drops are interval counts. Times are Chrome's epoch ms
// and monotonic seconds. Rates use the measured interval, not a 1 s assumption.
const fs = require('node:fs')
const { setTimeout: sleep } = require('node:timers/promises')

// Executed in the Desk tab by CDP. Keep references on the remote object,
// never on the page's globals. No stats report leaves the browser.
function makeSampler() {
  const peers = this
  let start, prev
  return async function sample() {
    const v = Array.from(document.querySelectorAll('video')).sort((a,b) =>
      b.videoWidth*b.videoHeight - a.videoWidth*a.videoHeight)[0]
    if (!v) throw Error('no video')
    const track = v.srcObject?.getVideoTracks?.()[0]
    const connected = peers.filter(pc => pc.connectionState === 'connected' ||
      ['connected','completed'].includes(pc.iceConnectionState))
    const pc = connected.find(p => track && p.getReceivers().some(r => r.track === track))
      || connected.find(p => p.getReceivers().some(r => r.track?.kind === 'video'))
    const report = pc && await pc.getStats().catch(() => null)
    const stats = report ? Array.from(report.values()) : []
    const video = stats.filter(s => s.type === 'inbound-rtp' && (s.kind ?? s.mediaType) === 'video')
      .sort((a,b) => (b.framesDecoded ?? 0) - (a.framesDecoded ?? 0))[0]
    const transport = report?.get(video?.transportId) ||
      stats.find(s => s.type === 'transport' && s.selectedCandidatePairId)
    const pair = report?.get(transport?.selectedCandidatePairId) ||
      stats.find(s => s.type === 'candidate-pair' && s.selected === true)
    const local = report?.get(pair?.localCandidateId)
    const remote = report?.get(pair?.remoteCandidateId)
    const kinds = [local?.candidateType, remote?.candidateType]
    const proto = local?.protocol ?? remote?.protocol
    const rtt = pair?.currentRoundTripTime
    const q = v.getVideoPlaybackQuality()
    const time = performance.now(), timestamp = Date.now()
    const b = v.getBoundingClientRect()
    const shown = q.totalVideoFrames - q.droppedVideoFrames
    const visible = !document.hidden && b.width > 0 && b.height > 0
    const decoded = video?.framesDecoded
    const prior = prev
    prev = {v, pc, time, shown, dropped:q.droppedVideoFrames, visible, decoded, id:video?.id}
    if (!prior) { start = time; return null }
    const interval = (time-prior.time)/1000
    const valid = prior.v === v && visible && prior.visible && interval > 0 &&
      shown >= prior.shown && q.droppedVideoFrames >= prior.dropped
    const presented = valid ? shown-prior.shown : null
    const decodedFps = pc && pc === prior.pc && video?.id === prior.id &&
      decoded >= prior.decoded && interval > 0 ? (decoded-prior.decoded)/interval : null
    return {
      timestamp, elapsed:(time-start)/1000, interval,
      fps:valid ? presented/interval : null, presented,
      dropped:valid ? q.droppedVideoFrames-prior.dropped : null, decodedFps,
      rttMs:Number.isFinite(rtt) ? rtt*1000 : null,
      route:kinds.includes('relay') ? 'relay' :
        kinds.every(k => ['host','srflx','prflx'].includes(k)) ? 'direct' : null,
      protocol:['udp','tcp'].includes(proto) ? proto : null,
      source:[v.videoWidth,v.videoHeight], bounds:[b.x,b.y,b.width,b.height],
      width:innerWidth, height:innerHeight, dpr:devicePixelRatio, zoom:visualViewport?.scale ?? null,
      visible, ready:v.readyState
    }
  }
}

async function main() {
  const seconds = Number(process.argv[2] ?? 45)
  if (!Number.isFinite(seconds) || seconds <= 0) throw Error()
  const port = Number(process.env.CDP_PORT || fs.readFileSync('profile/DevToolsActivePort','utf8').split('\n')[0])
  if (!Number.isInteger(port) || port < 1 || port > 65535) throw Error()
  const pages = await (await fetch('http://127.0.0.1:'+port+'/json/list',
    {redirect:'error',signal:AbortSignal.timeout(5000)})).json()
  const page = pages.find(p => p.type === 'page' &&
    (p.title === 'Desk' || p.url.includes('.instabox.tech/')))
  const address = new URL(page.webSocketDebuggerUrl)
  if (address.protocol !== 'ws:' || address.hostname !== '127.0.0.1' || Number(address.port) !== port) throw Error()
  const socket = new WebSocket(address)
  let id = 0
  async function ask(method, params) {
    const request = ++id
    return new Promise((resolve,reject) => {
      const timer = setTimeout(() => reject(Error()), 12000)
      function receive(event) {
        const message = JSON.parse(event.data)
        if (message.id !== request) return
        clearTimeout(timer)
        socket.removeEventListener('message', receive)
        if (message.error || message.result?.exceptionDetails) reject(Error())
        else resolve(message.result)
      }
      socket.addEventListener('message',receive)
      socket.send(JSON.stringify({id:request,method,params}))
    })
  }
  try {
    await new Promise((ok,fail) => {
      socket.onopen=ok
      socket.onerror=fail
    })
    const {result:proto} = await ask('Runtime.evaluate',{expression:'RTCPeerConnection.prototype'})
    const {objects} = await ask('Runtime.queryObjects',{prototypeObjectId:proto.objectId})
    const {result:fn} = await ask('Runtime.callFunctionOn',{objectId:objects.objectId,
      functionDeclaration:makeSampler.toString()})
    const sample = async () => (await ask('Runtime.callFunctionOn',{objectId:fn.objectId,
      functionDeclaration:'function(){return this()}', awaitPromise:true, returnByValue:true})).result.value
    await sample()
    let elapsed = 0
    for (let n = 1; ; n++) {
      const target = Math.min(n*0.25,seconds)
      await sleep(Math.max(1,(target-elapsed)*1000))
      const row = await sample()
      process.stdout.write(JSON.stringify(row)+'\n')
      elapsed = row.elapsed
      if (elapsed >= seconds || target === seconds) break
      n = Math.max(n,Math.floor(elapsed))
    }
  } finally {
    socket.close()
  }
}
main().catch(() => {
  console.error('Sampling failed. Check the local CDP port and connected Desk tab.')
  process.exitCode = 1
})
