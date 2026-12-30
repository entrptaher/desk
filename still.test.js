const test = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const vm = require('node:vm');

test('settled video replaces the placeholder, patches one tile and discards a late response', async () => {
  let mutate, timer, frame, response, current;
  const draws = [], urls = [];
  const canvas = {
    style: {}, setAttribute() {}, remove() {},
    getContext: () => ({drawImage: (img,...args) => draws.push(args)})
  };
  class Video extends EventTarget {
    constructor() {
      super();
      Object.assign(this,{readyState:4,videoWidth:128,videoHeight:128,
        offsetWidth:128,offsetHeight:128,offsetLeft:0,offsetTop:0,srcObject:{active:true}});
    }
    requestVideoFrameCallback(cb) { frame = cb; return 1; }
    cancelVideoFrameCallback() { frame = undefined; }
    after(node) { this.nextElementSibling = node; }
  }
  function png(revision, tiles) {
    const h = {Revision:revision,Tiles:tiles,Width:128,Height:128};
    return {ok:true,status:200,headers:{get:k=>h[k.slice(7)]},blob:async()=>({})};
  }
  current = new Video();
  const window = new EventTarget();
  window.createImageBitmap = async () => ({close() {}});
  vm.runInNewContext(readFileSync(__dirname+'/still.js','utf8'), {
    window, document:{createElement:()=>canvas,querySelector:()=>current,body:{}}, HTMLVideoElement:Video,
    MutationObserver:class { constructor(cb){ mutate=cb; } observe(){} },
    AbortController, createImageBitmap:window.createImageBitmap,
    setTimeout(cb) { timer=cb; return 1; }, clearTimeout(){timer=null;},
    fetch(url){urls.push(url);return response;}
  });
  current=new Video();
  mutate();
  assert.equal(current.nextElementSibling,canvas);
  response=png(1,'all');
  await timer();
  assert.equal(canvas.style.display,'block');
  window.dispatchEvent(new Event('keydown'));
  assert.equal(canvas.style.display,'none');
  frame();
  response=png(2,'3');
  await timer();
  assert.deepEqual(draws,[[0,0],[0,0,64,64,64,64,64,64]]);
  frame();
  let finish;
  response=new Promise(resolve=>{finish=resolve;});
  const late=timer();
  frame();
  finish(png(3,'all'));
  await late;
  assert.equal(canvas.style.display,'none');
  assert.equal(draws.length,2);
  response={ok:true,status:204,headers:{get:()=>2}};
  await timer();
  assert.equal(canvas.style.display,'block');
  assert.deepEqual(urls,[0,1,2,2].map(n=>'/desk-tiles?base='+n));
});
