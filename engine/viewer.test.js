// Run the actual embedded viewer script without a server or a GUI.
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const script = fs.readFileSync(__dirname + '/viewer.html', 'utf8').split('<script>')[1].split('</script>')[0];
const token = 'a'.repeat(32);
function page({hash = '#' + token, search = ''} = {}) {
  const timers = new Map(), sockets = [], peers = [], chunks = [], urls = [];
  const tick = ms => {
    const found = Array.from(timers).filter(([,delay])=>delay===ms);
    for (const [fn] of found) { timers.delete(fn); fn(); }
    return found.length;
  };
  class Link extends EventTarget {
    static OPEN = 1;
    static CLOSED = 3;
    sent = [];
    readyState = 1;
    constructor(url) { super(); this.url = url; sockets.push(this); }
    send(raw) { this.sent.push(JSON.parse(raw)); }
    close() { this.readyState = 3; this.dispatchEvent(new Event('close')); }
    receive(value) { return this.onmessage({data:JSON.stringify(value)}); }
  }
  class Peer {
    iceGatheringState = 'complete';
    constructor() { peers.push(this); }
    createDataChannel(label, options) {
      assert.equal(label,'input');
      assert.equal(options.ordered,true);
      return this.channel = {readyState:'open', close(){}, send:(v)=>this.last=JSON.parse(v)};
    }
    addTransceiver(){return {};}
    createOffer(){return {type:'offer',sdp:'offer'};}
    setLocalDescription(o){this.localDescription=o;}
    setRemoteDescription(a){this.answer=a;}
    close(){this.closed=true;}
  }
  class Decoder {
    constructor(callbacks) { this.callbacks=callbacks; }
    configure(config) { this.config=config; }
    decode(chunk) {
      chunks.push({config:this.config,chunk});
      this.callbacks.output({displayWidth:1920,displayHeight:1080,close(){}});
    }
    close(){this.state='closed';}
  }
  const nodes = {};
  const document = Object.assign(new EventTarget(), {
    getElementById(id) {return nodes[id] ??= Object.assign(new EventTarget(), {
      hidden:true, setAttribute(){}, focus(){}, setPointerCapture(){}, play:()=>Promise.resolve(),
      getContext:()=>({drawImage(){}})
    });},
    querySelector:()=>({contains:()=>false,matches:()=>false,classList:{toggle(){}}})
  });
  const window = Object.assign(new EventTarget(), {RTCPeerConnection:Peer,VideoDecoder:Decoder});
  const ctx = {
    window,document,location:{protocol:'https:',host:'desk.test',pathname:'/',hash,search},
    history:{replaceState:(a,b,url)=>urls.push(url)}, URLSearchParams,
    setTimeout(fn,ms){timers.set(fn,ms);return fn;}, clearTimeout(fn){timers.delete(fn);},
    VideoDecoder:Decoder,EncodedVideoChunk:class {constructor(c){Object.assign(this,c);}},
    MediaStream:class {}, RTCPeerConnection:Peer, RTCRtpReceiver:{}, WebSocket:Link,
    innerWidth:1920,innerHeight:1080,performance
  };
  vm.runInNewContext(script,ctx);
  sockets[0]?.onopen();
  return {ctx,window,nodes,sockets,peers,chunks,urls,tick};
}

test('missing token does not open a connection',()=>{
  const {sockets,nodes}=page({hash:''});
  assert.equal(sockets.length,0);
  assert.match(nodes.notice.textContent,/private link/);
});
test('secret is removed and unauthorized sessions never downgrade',async()=>{
  const {urls,sockets,tick}=page();
  assert.deepEqual(urls,['/']);
  assert.equal(sockets[0].url,'wss://desk.test/ws');
  assert.deepEqual(sockets[0].sent,[{token,mode:'webrtc'}]);
  await sockets[0].receive({error:'unauthorized'});
  assert.equal(tick(12000),0);
  assert.equal(tick(300),0);
});
test('RTC requires a picture plus input. Blur releases keys',async()=>{
  const {sockets,peers,window,nodes,tick}=page();
  const socket=sockets[0];
  await socket.receive({ready:true});
  assert.equal(socket.sent[1].offer.type,'offer');
  await socket.receive({answer:{type:'answer'}});
  const peer=peers[0];
  assert.equal(peer.answer.type,'answer');
  peer.channel.onopen();
  assert.equal(socket.sent.length,2); // No signaling data during ICE handoff.
  assert.ok(!window.__deskMode);
  const receiver={jitterBufferTarget:null};
  peer.ontrack({track:{kind:'video'},receiver});
  nodes.stream.onloadeddata();
  assert.equal(receiver.jitterBufferTarget,0);
  assert.equal(window.__deskMode,'webrtc');
  assert.equal(tick(12000),0);
  window.dispatchEvent(Object.assign(new Event('keydown'),{code:'ControlLeft'}));
  assert.deepEqual(peer.last,{type:'key',code:'ControlLeft',down:true});
  window.dispatchEvent(new Event('blur'));
  assert.deepEqual(peer.last,{type:'release'});
  peer.connectionState='disconnected';peer.onconnectionstatechange();
  peer.connectionState='connected';peer.onconnectionstatechange();
  assert.equal(tick(3000),0);
});
test('a stalled peer closes before a single same-origin WS fallback',async()=>{
  const {sockets,peers,tick}=page();
  await sockets[0].receive({ready:true});
  assert.equal(tick(12000),1);
  assert.ok(peers[0].closed);
  assert.equal(sockets[0].readyState,3);
  assert.equal(tick(300),1);
  sockets[1].onopen();
  assert.deepEqual(sockets[1].sent,[{token,mode:'ws'}]);
  assert.equal(tick(12000),1);
  assert.equal(tick(300),0);
  assert.equal(sockets.length,2);
});
test('Annex B SPS and IDR initialize WS decoding; clicks account for letterbox bars',async()=>{
  const {sockets,nodes,ctx,chunks,window,urls}=page({search:'?mode=ws'});
  const socket=sockets[0];
  assert.deepEqual(urls,['/?mode=ws']);
  await socket.receive({ready:true});
  const frame=(...bytes)=>socket.onmessage({data:new Uint8Array(bytes).buffer});
  await frame(0,0,1,0x41,5);
  assert.deepEqual(socket.sent.at(-1),{keyframe:true});
  await frame(0,0,0,1,0x67,0x42,0xc0,0x28,0,0,1,0x68,1,0,0,1,0x65,1);
  await frame(0,0,1,0x41,5);
  assert.equal(chunks[0].config.codec,'avc1.42c028');
  assert.equal(chunks[0].chunk.type,'key');
  assert.equal(chunks[1].chunk.type,'delta');
  assert.equal(window.__deskMode,'websockets');
  ctx.innerHeight=1200;
  const ev={clientX:1919,clientY:1139,button:0};
  nodes.desktop.onpointerdown(ev);
  assert.deepEqual(socket.sent.at(-1),{type:'button',button:0,x:65535,y:65535,down:true});
  nodes.desktop.onpointerup({...ev,clientY:0});
  assert.deepEqual(socket.sent.at(-1),{type:'button',button:0,x:65535,y:0,down:false});
  const before=socket.sent.length;
  nodes.desktop.onpointerdown({...ev,clientY:0});
  assert.equal(socket.sent.length,before);
});
