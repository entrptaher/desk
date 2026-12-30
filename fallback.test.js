const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {test} = require("node:test");
const vm = require("node:vm");

const script = readFileSync(__dirname + "/fallback.js", "utf8");

function page(quality, Peer = class extends EventTarget {
  connectionState = "new";
  receivers = [];
  getReceivers() { return this.receivers; }
  state(value) {
    this.connectionState = value;
    this.dispatchEvent(new Event("connectionstatechange"));
  }
  close() { this.connectionState = "closed"; }
}) {
  const timers = new Map(), requests = [];
  const window = Object.assign(new EventTarget(), {
    document: {currentScript: {dataset: {quality}}},
    location: {reload() { window.reloaded = true; }},
    __SELKIES_STREAMING_MODE__: "webrtc",
    RTCPeerConnection: Peer,
    fetch: async (path, options) => {
      requests.push([path, options.method, JSON.parse(options.body)]);
      return {ok: true};
    },
    setTimeout(cb, ms) { timers.set(cb, ms); return cb; },
    clearTimeout(cb) { timers.delete(cb); }
  });
  window.window = window;
  vm.runInNewContext(script, window);
  window.dispatchEvent(new Event("load"));
  async function tick(ms) {
    const due = [...timers].filter(([, delay]) => delay === ms);
    assert.equal(due.length, 1);
    const [callback] = due[0];
    timers.delete(callback);
    await callback();
  }
  return {window, timers, requests, tick};
}

async function stream(quality, hints = {jitterBufferTarget: null}) {
  const tab = page(quality);
  const peer = new tab.window.RTCPeerConnection();
  peer.state("connected");
  const receiver = {
    track: Object.assign(new EventTarget(), {kind: "video", readyState: "live"}),
    ...hints,
    getStats() {
      return new Map([
        ["private", {type: "local-candidate", address: "192.0.2.42"}],
        ["codec", {mimeType: "video/H264"}],
        ["v", {...video}]
      ]);
    }
  };
  const video = {
    id: "v", type: "inbound-rtp", kind: "video", codecId: "codec",
    framesDecoded: 0, packetsReceived: 1000, packetsLost: 11, freezeCount: 3,
    decoderImplementation: "test", powerEfficientDecoder: false,
    retransmittedPacketsReceived: 7
  };
  peer.receivers.push(receiver);
  peer.dispatchEvent(new Event("track"));
  await Promise.resolve();
  async function sample(lost = 0, freezes = 0, decoded = 30) {
    video.framesDecoded += decoded;
    video.packetsReceived += 100 - lost;
    video.packetsLost += lost;
    video.freezeCount += freezes;
    await tab.tick(1000);
  }
  return {...tab, peer, receiver, video, sample, stats: tab.window.__deskStats};
}

test("fast responds to sustained loss and recovers after three clean samples", async () => {
  const {receiver, stats, sample} = await stream("fast");
  assert.equal(receiver.jitterBufferTarget, 0);
  await sample(2);
  assert.deepEqual({...stats}, {
    quality: "fast", targetMs: 0, recovering: false, codec: "video/H264",
    decoder: "test", powerEfficientDecoder: false, retransmittedPacketsReceived: 7,
    freezeCount: 3, lossPercent: 2
  });
  await sample(1);
  assert.equal(receiver.jitterBufferTarget, 60);
  assert.equal(stats.recovering, true);
  await sample();
  await sample();
  assert.equal(stats.targetMs, 60);
  await sample();
  assert.equal(receiver.jitterBufferTarget, 0);
  assert.equal(stats.recovering, false);
});

test("legacy receiver uses seconds for repeated freezes and restores the default", async () => {
  const {receiver, sample} = await stream("text", {playoutDelayHint: null});
  await sample(0, 1);
  assert.equal(receiver.playoutDelayHint, null);
  await sample(0, 1);
  assert.equal(receiver.playoutDelayHint, 0.06);
  for (let i = 0; i < 3; i++) await sample();
  assert.equal(receiver.playoutDelayHint, null);
});

test("unsupported hints and idle updates do not report artificial targets or loss", async () => {
  const {sample, stats, tick} = await stream(undefined, {});
  assert.equal(stats.quality, "balanced");
  await sample(5);
  await sample(5);
  assert.equal(stats.targetMs, null);
  assert.equal(stats.recovering, false);
  await tick(1000);
  assert.equal(stats.lossPercent, null);
});

test("extra peers cannot switch a healthy desktop, disconnect rearms once", async () => {
  const {peer, window, requests, timers, tick} = await stream("fast");
  const stale = new window.RTCPeerConnection();
  stale.state("failed");
  assert.deepEqual([...timers.values()], [1000]);
  peer.state("disconnected");
  assert.deepEqual([...timers.values()], [12000]);
  peer.state("connected");
  stale.state("disconnected");
  await Promise.resolve();
  assert.deepEqual([...timers.values()], [1000]);
  peer.state("failed");
  await tick(12000);
  assert.deepEqual(requests, [["/api/switch", "POST", {mode: "websockets"}]]);
  assert.equal(window.reloaded, true);
  stale.state("failed");
  assert.equal(timers.size, 0);
});

test("close during getStats stops all work and discards stale reports", async () => {
  const {receiver, peer, tick, timers, window} = await stream("fast");
  let finish;
  receiver.getStats = () => new Promise(resolve => { finish = resolve; });
  const pending = tick(1000);
  peer.close();
  finish(new Map());
  await pending;
  assert.equal(timers.size, 0);
  assert.equal(window.__deskStats, undefined);
});

test("an ended video track clears its measurements and timer", async () => {
  const {receiver, timers, window} = await stream("fast");
  receiver.track.readyState = "ended";
  receiver.track.dispatchEvent(new Event("ended"));
  assert.equal(timers.size, 0);
  assert.equal(window.__deskStats, undefined);
});

test("a stalled connection has one timeout and a late connection avoids a reload", async () => {
  const {window, tick, timers} = page("fast");
  const peer = new window.RTCPeerConnection();
  peer.state("connecting");
  assert.deepEqual([...timers.values()], [12000]);
  const pending = tick(12000);
  peer.state("connected");
  await pending;
  assert.equal(window.reloaded, undefined);
});

test("missing WebRTC switches once, and WebSockets mode never switches", async () => {
  for (const mode of ["webrtc", "websockets"]) {
    const {window, tick, requests} = page("fast", null);
    window.__SELKIES_STREAMING_MODE__ = mode;
    await tick(12000);
    assert.equal(requests.length, mode === "webrtc" ? 1 : 0);
  }
});

test("isolated redraws after idle periods do not raise the latency target", async () => {
  const {stats, sample} = await stream("text");
  await sample(0, 1, 1);
  await sample(0, 1, 2);
  assert.equal(stats.recovering, false);
});
