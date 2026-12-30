// Selkies 2.3.2 normally asks the viewer to switch. An ICE attempt with no
// candidates can hang without firing a failure event, so bound that wait.
(() => {
  if (/^#[\w-]{32}$/.test(location.hash)) history.replaceState(null, "", location.pathname);
  const quality = document.currentScript?.dataset.quality || "balanced";
  const connected = new Set();
  let timer, switched = false;
  async function switchMode() {
    timer = null;
    if (connected.size || switched || window.__selkiesModeSwitching ||
        window.__SELKIES_STREAMING_MODE__ !== "webrtc") return;
    switched = true;
    try {
      const r = await fetch("/api/switch", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({mode: "websockets"})
      });
      if (!r.ok) throw Error("Mode switch failed");
      if (!connected.size) window.location.reload();
    } catch (e) {
      console.warn("Desk could not switch to WebSockets", e);
    }
  }
  function arm() {
    if (!connected.size && !timer && !switched) timer = setTimeout(switchMode, 12000);
  }

  // The standard receiver hint uses ms. Older Chromium uses seconds.
  // Browsers choose the actual delay and decoder, including hardware offload.
  function delay(receiver, ms) {
    try {
      if ("jitterBufferTarget" in receiver) {
        receiver.jitterBufferTarget = ms;
        return ms;
      }
    } catch {}
    try {
      if ("playoutDelayHint" in receiver) {
        receiver.playoutDelayHint = ms === null ? null : ms / 1000;
        return ms;
      }
    } catch {}
    return null;
  }

  function watch(peer, receiver) {
    let previous, handle, stopped = false;
    let impaired = 0, clean = 0;
    const base = quality === "fast" ? 0 : null;
    const stats = window.__deskStats = {
      quality, recovering: false, targetMs: base === null ? null : delay(receiver, base)
    };
    async function sample() {
      if (stopped || peer.connectionState !== "connected" ||
          receiver.track.readyState === "ended") return;
      try {
        const report = await receiver.getStats();
        if (stopped || receiver.track.readyState === "ended") return;
        const video = Array.from(report.values()).find(s =>
          s.type === "inbound-rtp" && (s.kind || s.mediaType) === "video");
        if (!video) return;
        const prior = previous;
        previous = video;
        Object.assign(stats, {
          codec: report.get(video.codecId)?.mimeType ?? null,
          decoder: video.decoderImplementation ?? null,
          powerEfficientDecoder: video.powerEfficientDecoder ?? null,
          retransmittedPacketsReceived: video.retransmittedPacketsReceived ?? null,
          freezeCount: video.freezeCount ?? null,
          lossPercent: null
        });
        if (!prior || video.id !== prior.id) return;
        const received = video.packetsReceived - prior.packetsReceived;
        const lost = Math.max(0, video.packetsLost - prior.packetsLost);
        const total = received + lost;
        if (received < 0 || !Number.isFinite(total) || !total) return;
        stats.lossPercent = 100 * lost / total;

        // Ignore sparse idle updates. Sustained loss or repeated freezes
        // justify a small playout cushion for WebRTC's retransmissions.
        if (total < 20) return;
        // Event-driven desktops intentionally stop producing frames at rest.
        // A long gap followed by one repaint is not evidence of packet loss.
        const moving = video.framesDecoded - prior.framesDecoded >= 10;
        if (stats.lossPercent >= 1 || (moving && video.freezeCount > prior.freezeCount)) {
          impaired++;
          clean = 0;
        } else {
          impaired = 0;
          clean++;
        }
        if (!stats.recovering && impaired >= 2) {
          stats.targetMs = delay(receiver, 60);
          stats.recovering = stats.targetMs !== null;
        } else if (stats.recovering && clean >= 3) {
          stats.targetMs = delay(receiver, base);
          stats.recovering = false;
        }
      } catch {
        // Some receivers lack stats or stop while the report is in flight.
      } finally {
        if (!stopped && receiver.track.readyState !== "ended") handle = setTimeout(sample, 1000);
      }
    }
    function stop() {
      if (stopped) return;
      stopped = true;
      receiver.track.removeEventListener("ended", stop);
      clearTimeout(handle);
      if (stats.recovering) delay(receiver, base);
      if (window.__deskStats === stats) delete window.__deskStats;
    }
    receiver.track.addEventListener("ended", stop);
    if (receiver.getStats) sample();
    return stop;
  }

  const Peer = window.RTCPeerConnection;
  window.addEventListener("load", arm);
  if (!Peer) return;
  window.RTCPeerConnection = class extends Peer {
    #stop;
    constructor(...args) {
      super(...args);
      arm();
      let receiver;
      const update = () => {
        if (this.connectionState === "connected") {
          connected.add(this);
          clearTimeout(timer);
          timer = null;
          const video = this.getReceivers().find(r =>
            r.track?.kind === "video" && r.track.readyState !== "ended");
          if (video !== receiver) {
            this.#stop?.();
            receiver = video;
            this.#stop = video && watch(this, video);
          }
        } else {
          connected.delete(this);
          this.#stop?.();
          this.#stop = receiver = undefined;
          if (["failed", "disconnected"].includes(this.connectionState)) arm();
        }
      };
      this.addEventListener("connectionstatechange", update);
      this.addEventListener("track", update);
    }
    close() {
      super.close();
      // close() itself does not fire connectionstatechange.
      connected.delete(this);
      this.#stop?.();
      this.#stop = undefined;
    }
  };
})();
