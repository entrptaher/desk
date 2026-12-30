const fs=require('fs'), profile=process.argv[2],action=process.argv[3];
(async()=>{
const port=Number(fs.readFileSync(profile+'/DevToolsActivePort','utf8').split('\n')[0]);
const pages=await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
const p=pages.find(p=>p.type==='page'&&(profile==='instabox'?p.url.startsWith("https://dashboard.instabox.sh/desktop/"):p.url.includes(".instabox.tech/")))
if(!p)throw Error("no viewer")
const s=new WebSocket(p.webSocketDebuggerUrl)
await new Promise(ok=>s.onopen=ok)
const read=async expression=>new Promise((ok,fail)=>{s.onmessage=e=>{const j=JSON.parse(e.data);if(j.id!=1)return;if(j.result?.exceptionDetails)fail(Error("evaluation"));else ok(j.result.result.value)};s.send(JSON.stringify({id:1,method:'Runtime.evaluate',params:{expression,returnByValue:true}}))})
const r=await read(`(()=>{
const v=document.querySelector('video')||Array.from(document.querySelectorAll('canvas')).sort((a,b)=>b.width*b.height-a.width*a.height)[0],b=v?.getBoundingClientRect()
const geometry={visible:!document.hidden,dpr:devicePixelRatio,zoom:visualViewport.scale,size:[innerWidth,innerHeight],surface:v?.tagName,pixels:v?[v.videoWidth||v.width,v.videoHeight||v.height]:null,box:b?[b.x,b.y,b.width,b.height]:null,mode:window.__SELKIES_STREAMING_MODE__,platform:navigator.platform}
if('${action}'==='arm'){
 window.demoActions=[]
 function add(e){
 if(!e.isTrusted||e.type==='keydown'&&!['Enter','KeyA','Digit1','Digit2','Backspace','ArrowUp'].includes(e.code))return
 window.demoActions.push({action:e.type==='mousedown'?'click':(e.ctrlKey?'Ctrl+':'')+e.code,time:performance.timeOrigin+e.timeStamp,handled:performance.timeOrigin+performance.now(),x:e.clientX,y:e.clientY})
 }
 if(!window.demoHook){window.addEventListener('mousedown',add,true);window.addEventListener('keydown',add,true);window.demoHook=true}
}
return {geometry,events:window.demoActions}
})()`)
console.log(JSON.stringify(r));s.close();
if(!r.geometry.visible||r.geometry.dpr!==1||r.geometry.zoom!==1||r.geometry.size.join()!=='1920,1080'||r.geometry.pixels?.join()!=='1920,1080'||r.geometry.box?.join()!=='0,0,1920,1080')process.exitCode=1
})().catch(e=>{console.error(e.message);process.exit(1)})
