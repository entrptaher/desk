// Text mode only. The video owns input and motion. A settled X11 frame can
// be painted at native color depth until the next input or decoded frame.
(() => {
  if (!window.createImageBitmap || !HTMLVideoElement.prototype.requestVideoFrameCallback) return;
  let video, callback;
  // The streaming UI replaces its initial video node when WebRTC connects.
  function attach() {
    const next = document.querySelector('video#stream');
    if (next === video && video?.nextElementSibling === canvas) return;
    if (video) {
      video.cancelVideoFrameCallback(callback);
      for (const event of mediaEvents) video.removeEventListener(event, invalidate);
    }
    video = next;
    canvas.remove();
    invalidate();
    if (!video) return;
    video.after(canvas);
    for (const event of mediaEvents) video.addEventListener(event, invalidate);
    frame();
  }
  const canvas = document.createElement('canvas');
  canvas.setAttribute('aria-hidden', 'true');
  canvas.style.cssText = 'position:absolute;pointer-events:none;display:none';
  const ctx = canvas.getContext('2d', {alpha:false});
  if (!ctx) return;
  let revision = 0, timer, pending, generation = 0;
  function invalidate() {
    generation++;
    canvas.style.display = 'none';
    clearTimeout(timer);
    if (pending) pending.abort();
    if (video && !document.hidden && !video.paused && video.readyState >= 2)
      timer = setTimeout(refresh, 350);
  }
  async function refresh() {
    const stamp = generation;
    const controller = new AbortController();
    pending = controller;
    let img;
    try {
      const res = await fetch('/desk-tiles?base=' + revision, {
        cache:'no-store', signal:controller.signal
      });
      if (stamp !== generation || !res.ok) return;
      const next = Number(res.headers.get('X-Desk-Revision'));
      if (res.status === 204) {
        if (!revision || revision !== next) return;
      } else {
        const w = Number(res.headers.get('X-Desk-Width'));
        const h = Number(res.headers.get('X-Desk-Height'));
        const tiles = res.headers.get('X-Desk-Tiles');
        if (!tiles || !next || w !== video.videoWidth || h !== video.videoHeight) return;
        img = await createImageBitmap(await res.blob());
        if (stamp !== generation) return;
        if (tiles === 'all') {
          canvas.width = w;
          canvas.height = h;
          ctx.drawImage(img, 0, 0);
        } else {
          if (!revision || canvas.width !== w || canvas.height !== h) return;
          const indices = tiles.split(',').map(Number);
          const cols = Math.min(indices.length,16), stride = Math.ceil(w/64);
          indices.forEach((n,i) => ctx.drawImage(img, (i%cols)*64, Math.floor(i/cols)*64,
            64,64, (n%stride)*64, Math.floor(n/stride)*64, 64,64));
        }
        revision = next;
      }
      if (video.videoWidth !== canvas.width || video.videoHeight !== canvas.height ||
          !video.offsetWidth || video.paused || !video.srcObject?.active) return;
      Object.assign(canvas.style, {left:video.offsetLeft+'px', top:video.offsetTop+'px',
        width:video.offsetWidth+'px', height:video.offsetHeight+'px', display:'block'});
    } catch {
      // Capture and PNG decoding are optional. Keep the live video visible.
    } finally {
      img?.close();
      if (pending === controller) pending = null;
    }
  }
  function frame() {
    invalidate();
    callback = video.requestVideoFrameCallback(frame);
  }
  for (const event of ['pointerdown','pointerup','keydown','wheel','resize','visibilitychange','fullscreenchange'])
    window.addEventListener(event, invalidate, {capture:true, passive:true});
  const mediaEvents = ['pause','emptied','ended','error','resize'];
  new MutationObserver(attach).observe(document.body, {subtree:true, childList:true});
  attach();
})();
