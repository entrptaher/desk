// Selkies 2.3.2 normally asks the viewer to switch. An ICE attempt with no
// candidates can hang without firing a failure event, so bound that wait.
(() => {
  if (/^#[\w-]{32}$/.test(location.hash)) history.replaceState(null, "", location.pathname);
  let timer, switched = false;
  async function switchMode() {
    if (switched || window.__selkiesModeSwitching ||
        window.__SELKIES_STREAMING_MODE__ !== "webrtc") return;
    switched = true;
    try {
      const r = await fetch("/api/switch", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({mode: "websockets"})
      });
      if (!r.ok) throw Error("Mode switch failed");
      window.location.reload();
    } catch (e) {
      console.warn("Desk could not switch to WebSockets", e);
    }
  }
  function arm() {
    if (!timer) timer = setTimeout(switchMode, 12000);
  }
  const Peer = window.RTCPeerConnection;
  if (!Peer) {
    window.addEventListener("load", arm);
    return;
  }
  window.RTCPeerConnection = class extends Peer {
    constructor(...args) {
      super(...args);
      arm();
      this.addEventListener("connectionstatechange", () => {
        if (this.connectionState === "connected") {
          clearTimeout(timer);
          timer = null;
        } else if (["failed","disconnected"].includes(this.connectionState)) {
          arm();
        }
      });
    }
  };
})();
