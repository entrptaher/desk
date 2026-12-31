// Run the actual embedded viewer script without a server or a GUI.
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const script = fs.readFileSync(__dirname + '/viewer.html', 'utf8').split('<script>')[1].split('</script>')[0];
const token = 'a'.repeat(32);
function page({hash = '#' + token, search = ''} = {}) {
  const timers = new Map(), sockets = [], peers = [], chunks = [], urls = [], decoders = [];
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
      if (label==='hover') {
        this.hoverOptions=options;
        const sent=[];
        return this.hover={readyState:'open',sent,send:v=>sent.push(typeof v==='string'?JSON.parse(v):[...new Uint8Array(v)]),close(){this.readyState='closed';}};
      }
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
    constructor(callbacks) { this.callbacks=callbacks; decoders.push(this); }
    configure(config) { this.config=config; }
    decode(chunk) {
      chunks.push({config:this.config,chunk});
      this.callbacks.output({timestamp:chunk.timestamp,displayWidth:1920,displayHeight:1080,close(){}});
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
  return {ctx,window,nodes,sockets,peers,chunks,urls,tick,decoders};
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

async function videoSession(search = '', flags = {}) {
  const tab = page({search});
  const {nodes,sockets,peers} = tab;
  await sockets[0].receive({ready:true,...flags});
  const peer = peers[0];
  const callbacks = new Map();
  const sent = [];
  peer.channel.send = raw => sent.push(JSON.parse(raw));
  const v = nodes.stream;
  Object.assign(v,{
    videoWidth:1920, videoHeight:1080,
    requestVideoFrameCallback(fn) { callbacks.set(1,fn); return 1; },
    cancelVideoFrameCallback(id) { callbacks.delete(id); }
  });
  peer.ontrack({track:{kind:'video'},receiver:{}});
  v.onloadeddata();
  return {...tab,channel:peer.channel,sent,callbacks};
}
test('RTC keeps the last hover on congestion, flushing before clicks and preserving drags',async()=>{
  const {nodes,channel,sent,window}=await videoSession('?stats=1');
  const move=(x,buttons=0)=>nodes.desktop.onpointermove({clientX:x,clientY:0,buttons});
  move(0);
  assert.deepEqual(sent.shift(),{type:'move',x:0,y:0});
  channel.bufferedAmount=50000;
  move(100);move(1919);
  assert.equal(sent.length,0);
  assert.equal(window.__deskStats.coalescedMoves,1);
  channel.bufferedAmount=0;
  channel.onbufferedamountlow();
  assert.deepEqual(sent.shift(),{type:'move',x:65535,y:0});
  channel.bufferedAmount=50000;
  move(23);move(0);
  const ev={clientX:1919,clientY:0,button:0};
  nodes.desktop.onpointerdown(ev);
  move(1000,1);move(800,1);
  nodes.desktop.onpointerup(ev);
  assert.deepEqual(sent.map(x=>x.type),['move','button','move','move','button']);
  assert.equal(sent[0].x,0);
  assert.equal(sent[1].x,65535);
  assert.equal(sent[4].down,false);
  channel.bufferedAmount=0;
  channel.onbufferedamountlow();
  assert.equal(sent.length,5);
});
test('only ?stats=1 records WebRTC presentation timing and callbacks stop at disconnect',async()=>{
  const unmeasured=await videoSession();
  assert.equal(unmeasured.window.__deskStats,undefined);
  assert.equal(unmeasured.callbacks.size,0);
  const {callbacks,window,urls}=await videoSession('?never=retain&stats=1');
  assert.deepEqual(urls,['/?stats=1']);
  const sample=callbacks.get(1);
  sample(12,{presentationTime:10,presentedFrames:2});
  const stats=window.__deskStats;
  assert.equal(stats.mode,'webrtc');
  assert.equal(stats.gapMs,null);
  assert.equal(stats.rtpTimestamp,null);
  sample(28,{presentationTime:26,presentedFrames:3,rtpTimestamp:128,
             receiveTime:21,processingDuration:0.002});
  assert.equal(stats.samples,2);
  assert.equal(stats.gapMs,16);
  assert.equal(stats.receiveToPresentMs,5);
  assert.equal(stats.decodeMs,2);
  assert.equal(stats.rtpTimestamp,128);
  assert.equal(stats.presentedFrames,3);
  window.dispatchEvent(new Event('pagehide'));
  sample(41,{presentationTime:40,presentedFrames:4});
  assert.equal(stats.samples,2);
  assert.equal(callbacks.size,0);
  assert.equal(window.__deskStats,undefined);
});
const idr=[0,0,1,0x67,0x42,0xc0,0x28,0,0,1,0x68,3,0,0,1,0x65,3];
const delta=[0,0,1,0x41,5];
function packet(socket,data){return socket.onmessage({data:new Uint8Array(data).buffer});}
test('WS replaces decode backlog with an available IDR and ignores retired decoder output',async()=>{
  const {window,sockets,decoders,chunks,urls}=page({search:'?stats=1&mode=ws'});
  const socket=sockets[0];
  await packet(socket,idr);
  assert.deepEqual(urls,['/?mode=ws&stats=1']);
  decoders[0].decodeQueueSize=5;
  await packet(socket,idr);
  assert.equal(decoders[0].state,'closed');
  assert.equal(decoders.length,2);
  assert.equal(socket.sent.length,1);
  assert.equal(chunks[1].chunk.type,'key');
  decoders[0].callbacks.error();
  let closed=false;
  decoders[0].callbacks.output({close(){closed=true;}});
  assert.equal(closed,true);
  assert.equal(window.__deskStats.samples,2);
  assert.equal(window.__deskStats.decoderResets,1);
  await packet(socket,delta);
  assert.equal(chunks.length,3);
});
test('WS retains 5–7 queued frames and requests a keyframe at 8 without dropping deltas',async()=>{
  const {ctx,sockets,decoders,chunks,window}=page({search:'?mode=ws&stats=1'});
  const socket=sockets[0];
  ctx.performance={now:()=>1000};
  await packet(socket,idr);
  for (const n of [5,6,7]) {
    decoders[0].decodeQueueSize=n;
    await packet(socket,delta);
  }
  assert.equal(socket.sent.length,1);
  assert.equal(chunks.length,4);
  for (const n of [8,9,23]) {
    decoders[0].decodeQueueSize=n;
    await packet(socket,delta);
  }
  assert.equal(socket.sent.length,2);
  assert.deepEqual(socket.sent.at(-1),{keyframe:true});
  assert.equal(chunks.length,7);
  assert.equal(window.__deskStats.decoderResets,0);
  await packet(socket,idr);
  assert.equal(window.__deskStats.decoderResets,1);
  assert.equal(chunks.at(-1).chunk.type,'key');
});
test('WS caps queued frames at 24, retries a missing keyframe and resumes only at an IDR',async()=>{
  const {ctx,sockets,decoders,chunks,tick,window}=page({search:'?mode=ws&stats=1'});
  const socket=sockets[0];
  let now=1000;
  ctx.performance={now:()=>now};
  await packet(socket,idr);
  decoders[0].decodeQueueSize=24;
  await packet(socket,delta);
  assert.equal(decoders[0].state,'closed');
  assert.equal(window.__deskStats.decoderResets,1);
  assert.deepEqual(socket.sent.at(-1),{keyframe:true});
  await packet(socket,delta);
  assert.equal(chunks.length,1);
  now+=750;
  assert.equal(tick(750),1);
  assert.equal(socket.sent.length,3);
  await packet(socket,idr);
  assert.equal(chunks.length,2);
  assert.equal(tick(750),0);
  decoders[1].decodeQueueSize=24;
  await packet(socket,delta);
  window.dispatchEvent(new Event('pagehide'));
  assert.equal(tick(750),0);
});
test('WS retries just the latest hover and cancels on disconnect',async()=>{
  const {nodes,sockets,window,tick}=page({search:'?mode=ws'});
  const socket=sockets[0];
  await packet(socket,idr);
  socket.bufferedAmount=3000;
  const move=x=>nodes.desktop.onpointermove({clientX:x,clientY:0,buttons:0});
  move(0);move(1919);
  assert.equal(tick(16),1);
  assert.equal(socket.sent.length,1);
  socket.bufferedAmount=0;
  assert.equal(tick(16),1);
  assert.deepEqual(socket.sent.at(-1),{type:'move',x:65535,y:0});
  socket.bufferedAmount=3000;
  move(0);
  window.dispatchEvent(new Event('pagehide'));
  assert.equal(tick(16),0);
  assert.deepEqual(socket.sent.at(-1),{type:'release'});
});

test('only buttonless moves use hover, and reliable positions supersede pending hovers',async()=>{
  const {nodes,sent,peers,window}=await videoSession('?stats=1',{pointer:true});
  const {hover,hoverOptions}=peers[0];
  assert.equal(hoverOptions.ordered,false);
  assert.equal(hoverOptions.maxRetransmits,0);
  assert.equal(window.__deskTrace,undefined);
  const pos={clientX:0,clientY:0,button:0};
  const move=(clientX,buttons=0)=>nodes.desktop.onpointermove({...pos,clientX,buttons});
  move(0);
  assert.deepEqual(hover.sent[0],{seq:1,fence:0,event:{type:'move',x:0,y:0}});
  hover.bufferedAmount=4096;
  move(10);move(100);
  nodes.desktop.onpointerdown(pos);
  move(500,1);
  nodes.desktop.onpointerup(pos);
  nodes.desktop.dispatchEvent(Object.assign(new Event('wheel'),{...pos,deltaX:0,deltaY:10}));
  hover.bufferedAmount=0;
  hover.onbufferedamountlow();
  assert.equal(hover.sent.length,1);
  assert.deepEqual(sent.map(m=>[m.seq,m.event.type]),[[2,'button'],[3,'move'],[4,'button'],[5,'wheel']]);
  assert.ok(sent.every(m=>!('fence' in m)));
  move(1919);
  assert.deepEqual(hover.sent[1],{seq:6,fence:5,event:{type:'move',x:65535,y:0}});
  window.dispatchEvent(Object.assign(new Event('keydown'),{code:'KeyA'}));
  assert.deepEqual(sent.slice(-2).map(m=>[m.seq,m.event.type]),[[7,'move'],[8,'key']]);
  assert.equal(sent[4].event.x,65535);
  window.dispatchEvent(new Event('blur'));
  assert.deepEqual(sent.at(-1),{seq:9,event:{type:'release'}});
});
test('packed hover sends 12 big-endian bytes and keeps drag and key order on reliable JSON',async()=>{
  const {nodes,sent,peers,window}=await videoSession('?stats=1',{pointer:true,packedHover:true,trace:true});
  const {hover}=peers[0];
  const pos={clientX:1919,clientY:0,button:0};
  const move=(buttons=0)=>nodes.desktop.onpointermove({...pos,buttons});
  move();
  assert.deepEqual(hover.sent[0],[0,0,0,1, 0,0,0,0, 255,255,0,0]);
  nodes.desktop.onpointerdown(pos);
  move(1);
  nodes.desktop.onpointerup(pos);
  hover.bufferedAmount=60;
  move();
  nodes.desktop.onpointermove({clientX:0,clientY:1079,buttons:0});
  assert.equal(hover.sent.length,1);
  hover.bufferedAmount=0;
  hover.onbufferedamountlow();
  assert.deepEqual(hover.sent[1],[0,0,0,5, 0,0,0,4, 0,0,255,255]);
  window.dispatchEvent(Object.assign(new Event('keydown'),{code:'KeyA'}));
  assert.deepEqual(sent.map(m=>[m.seq,m.event.type]),[[2,'button'],[3,'move'],[4,'button'],[6,'move'],[7,'key']]);
  assert.equal(window.__deskTrace.inputs.length,7);
  hover.send=()=>{throw Error('channel closing');};
  move();
  assert.deepEqual(sent.at(-1),{seq:8,event:{type:'move',x:65535,y:0}});
});
test('an unavailable hover channel falls back to sequenced reliable input',async()=>{
  const {nodes,sent,peers,window}=await videoSession('',{pointer:true,trace:true});
  const {hover}=peers[0];
  assert.equal(window.__deskTrace,undefined);
  const move=clientX=>nodes.desktop.onpointermove({clientX,clientY:0,buttons:0});
  hover.readyState='connecting';
  move(0);
  hover.readyState='open';
  hover.bufferedAmount=5000;
  move(200);move(1919);
  hover.readyState='closed';
  hover.onclose();
  assert.deepEqual(sent,[
    {seq:1,event:{type:'move',x:0,y:0}},
    {seq:2,event:{type:'move',x:65535,y:0}}
  ]);
  assert.equal(hover.sent.length,0);
});
test('RTC trace retains only timings and input kinds, bounds history and stops on close',async()=>{
  const {callbacks,window,nodes,peers,ctx}=await videoSession('?stats=1',{pointer:true,trace:true});
  const trace=window.__deskTrace, hover=peers[0].hover;
  ctx.performance={now:()=>40};
  hover.bufferedAmount=999;
  nodes.desktop.onpointermove({clientX:120,clientY:200,buttons:0,timeStamp:20});
  nodes.desktop.onpointermove({clientX:220,clientY:250,buttons:0,timeStamp:30});
  window.dispatchEvent(Object.assign(new Event('keydown'),{code:'KeyS'}));
  assert.equal(JSON.stringify(trace.inputs[0]),JSON.stringify({seq:1,at:30,sent:40,kind:'move'}));
  assert.equal(trace.inputs[1].kind,'keydown');
  assert.deepEqual(Object.keys(trace.inputs[1]).sort(),['at','kind','sent','seq']);
  const frame=callbacks.get(1);
  frame(99,{presentationTime:95,receiveTime:80,processingDuration:0.003,rtpTimestamp:123,presentedFrames:7});
  assert.deepEqual({...trace.frames[0]},{ordinal:7,rtp:123,received:80,presented:95,decodeMs:3});
  for(let i=1;i<=4096;i++) frame(100+i,{presentationTime:100+i,presentedFrames:i+7});
  assert.equal(trace.frames.length,4096);
  assert.equal(trace.frames[0].ordinal,8);
  window.dispatchEvent(new Event('pagehide'));
  assert.equal(window.__deskTrace,undefined);
  assert.equal(hover.readyState,'closed');
  assert.equal(callbacks.size,0);
});
test('WS trace matches binary message ordinals across skipped frames and keeps recovery unwrapped',async()=>{
  const {window,sockets,nodes,ctx}=page({search:'?mode=ws&stats=1'});
  const socket=sockets[0];
  ctx.performance={now:()=>17};
  await socket.receive({ready:true,trace:true});
  await packet(socket,delta);
  assert.deepEqual(socket.sent.at(-1),{keyframe:true});
  await packet(socket,idr);
  await packet(socket,delta);
  nodes.desktop.onpointerdown({clientX:0,clientY:0,button:0,timeStamp:16});
  assert.deepEqual(socket.sent.at(-1),{seq:1,event:{type:'button',button:0,x:0,y:0,down:true}});
  const {inputs,frames}=window.__deskTrace;
  assert.deepEqual({...inputs[0]},{seq:1,at:16,sent:17,kind:'buttondown'});
  assert.deepEqual({...frames[0]},{ordinal:2,received:17,presented:17,rtp:null,decodeMs:null});
  assert.equal(frames[1].ordinal,3);
  window.dispatchEvent(new Event('pagehide'));
  assert.equal(window.__deskTrace,undefined);
});
