(() => {
  const loginView = document.getElementById("login-view");
  const appView = document.getElementById("app-view");
  const loginForm = document.getElementById("login-form");
  const passwordInput = document.getElementById("password-input");
  const loginError = document.getElementById("login-error");
  const cameraGrid = document.getElementById("camera-grid");
  const emptyState = document.getElementById("empty-state");
  const onlineBadge = document.getElementById("online-badge");
  const alertToast = document.getElementById("alert-toast");

  const tabLive = document.getElementById("tab-live");
  const tabEvents = document.getElementById("tab-events");
  const eventsUnread = document.getElementById("events-unread");
  const livePane = document.getElementById("live-pane");
  const eventsPane = document.getElementById("events-pane");
  const eventsCamFilter = document.getElementById("events-cam-filter");
  const eventsGrid = document.getElementById("events-grid");
  const eventsEmpty = document.getElementById("events-empty");
  const recordingsPathLabel = document.getElementById("recordings-path-label");

  const pairModal = document.getElementById("pair-modal");
  const pairQrImg = document.getElementById("pair-qr-img");
  const pairServerUrl = document.getElementById("pair-server-url");
  const pairCodeValue = document.getElementById("pair-code-value");

  const clipModal = document.getElementById("clip-modal");
  const clipModalTitle = document.getElementById("clip-modal-title");
  const clipPlayerWrap = document.getElementById("clip-player-wrap");
  const clipModalMeta = document.getElementById("clip-modal-meta");
  const clipDownloadLink = document.getElementById("clip-download-link");
  const btnDeleteClip = document.getElementById("btn-delete-clip");

  const cameras = new Map();
  const tiles = new Map();
  let viewerWS = null;
  let wsRetryTimer = null;
  let activeTab = "live";
  let unreadCount = 0;
  let activeClipEvent = null;
  let toastTimer = null;

  async function apiFetch(path, opts = {}) {
    const res = await fetch(path, {
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
      ...opts,
    });
    if (res.status === 401 && path !== "/api/auth/login") {
      showLogin();
      throw new Error("unauthorized");
    }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
    return data;
  }

  function showLogin() {
    closeAll();
    appView.classList.add("hidden");
    loginView.classList.remove("hidden");
    passwordInput.focus();
  }

  function showApp() {
    loginView.classList.add("hidden");
    appView.classList.remove("hidden");
  }

  function switchTab(tab) {
    activeTab = tab;
    tabLive.classList.toggle("active", tab === "live");
    tabEvents.classList.toggle("active", tab === "events");
    livePane.classList.toggle("hidden", tab !== "live");
    eventsPane.classList.toggle("hidden", tab !== "events");
    if (tab === "events") {
      unreadCount = 0;
      eventsUnread.classList.add("hidden");
      loadEvents();
    }
  }

  function closeAll() {
    if (wsRetryTimer) clearTimeout(wsRetryTimer);
    if (viewerWS) {
      viewerWS.close();
      viewerWS = null;
    }
    for (const tile of tiles.values()) tile.destroy();
    tiles.clear();
    cameras.clear();
    cameraGrid.innerHTML = "";
  }

  function computeVideoBox(videoEl) {
    const rect = videoEl.getBoundingClientRect();
    const vw = videoEl.videoWidth || 16;
    const vh = videoEl.videoHeight || 9;
    const scale = Math.min(rect.width / vw, rect.height / vh);
    const rw = vw * scale;
    const rh = vh * scale;
    const rx = (rect.width - rw) / 2;
    const ry = (rect.height - rh) / 2;
    return { rect, rx, ry, rw, rh };
  }

  // --- WHEP WebRTC Player + Remote Controls + Live ROI Editor ---
  class CameraTile {
    constructor(cam) {
      this.id = cam.id;
      this.cam = cam;
      this.pc = null;
      this.retryTimer = null;
      this.retryMs = 800;
      this.destroyed = false;
      this.lastStreamGen = 0;
      this.muted = true;
      this.controlsOpen = false;
      this.roiOpen = false;
      this.draftRoi = (cam.settings && cam.settings.roi) ? [...cam.settings.roi] : [0, 0, 1, 1];
      this.connectAttempt = 0;

      this.el = document.createElement("article");
      this.el.className = "cam-tile";
      this.el.innerHTML = `
        <div class="cam-header">
          <div class="cam-title-wrap">
            <span class="dot"></span>
            <span class="cam-name"></span>
          </div>
          <div class="cam-telemetry">
            <span class="tel-bat">--%</span>
            <span class="tel-temp">--°C</span>
            <span class="tel-kbps">0 kbps</span>
          </div>
        </div>
        <div class="video-stage">
          <video autoplay muted playsinline></video>
          <div class="video-overlay">Conectando video...</div>
          <div class="roi-toolbar hidden">
            <span>Arrastrá sobre el video para marcar tu vereda</span>
            <div class="ctrl-row">
              <button class="chip btn-roi-full">Toda la imagen</button>
              <button class="chip active btn-roi-save">Guardar zona</button>
              <button class="chip btn-roi-cancel">Cerrar</button>
            </div>
          </div>
          <div class="roi-layer hidden">
            <div class="roi-box"></div>
          </div>
        </div>
        <div class="cam-footer">
          <span class="cam-meta"></span>
          <div class="cam-actions">
            <button class="icon-btn btn-pause" title="Pausar o encender cámara (Standby)">⏸</button>
            <button class="icon-btn btn-mute" title="Activar o silenciar sonido">🔇</button>
            <button class="icon-btn btn-roi" title="Dibujar zona de detección (ROI)">⬚ Zona</button>
            <button class="icon-btn btn-snap" title="Guardar captura">📷</button>
            <button class="icon-btn btn-ctrl" title="Controles remotos">⚙ Controles</button>
            <button class="icon-btn btn-fs" title="Pantalla completa">⛶</button>
          </div>
        </div>
        <div class="control-drawer hidden"></div>
      `;

      this.dotEl = this.el.querySelector(".dot");
      this.nameEl = this.el.querySelector(".cam-name");
      this.batEl = this.el.querySelector(".tel-bat");
      this.tempEl = this.el.querySelector(".tel-temp");
      this.kbpsEl = this.el.querySelector(".tel-kbps");
      this.videoEl = this.el.querySelector("video");
      this.overlayEl = this.el.querySelector(".video-overlay");
      this.metaEl = this.el.querySelector(".cam-meta");
      this.pauseBtn = this.el.querySelector(".btn-pause");
      this.muteBtn = this.el.querySelector(".btn-mute");
      this.roiBtn = this.el.querySelector(".btn-roi");
      this.snapBtn = this.el.querySelector(".btn-snap");
      this.ctrlBtn = this.el.querySelector(".btn-ctrl");
      this.fsBtn = this.el.querySelector(".btn-fs");
      this.drawerEl = this.el.querySelector(".control-drawer");
      this.roiToolbar = this.el.querySelector(".roi-toolbar");
      this.roiLayer = this.el.querySelector(".roi-layer");
      this.roiBox = this.el.querySelector(".roi-box");

      this.setupActions();
      this.setupRoiEditor();
      this.update(cam, 0);
      this.connectWHEP();
    }

    setupActions() {
      this.pauseBtn.addEventListener("click", () => {
        const nextPaused = !(this.cam.settings && this.cam.settings.paused);
        if (!this.cam.settings) this.cam.settings = {};
        this.cam.settings.paused = nextPaused;
        this.syncPauseVisual();
        this.sendControl("pause", nextPaused);
        if (nextPaused) {
          if (this.retryTimer) clearTimeout(this.retryTimer);
          this.closePC();
          this.videoEl.srcObject = null;
          this.setOverlay("Cámara en pausa (Standby)");
        } else {
          this.setOverlay("Encendiendo cámara...");
          this.reconnectNow(700);
        }
      });

      this.muteBtn.addEventListener("click", () => {
        this.muted = !this.muted;
        this.videoEl.muted = this.muted;
        this.muteBtn.textContent = this.muted ? "🔇" : "🔊";
        this.muteBtn.classList.toggle("active", !this.muted);
      });

      this.snapBtn.addEventListener("click", () => this.takeLocalSnapshot());

      this.ctrlBtn.addEventListener("click", () => {
        this.controlsOpen = !this.controlsOpen;
        this.drawerEl.classList.toggle("hidden", !this.controlsOpen);
        this.ctrlBtn.classList.toggle("active", this.controlsOpen);
        if (this.controlsOpen) this.renderControls();
      });

      this.fsBtn.addEventListener("click", () => {
        const stage = this.el.querySelector(".video-stage");
        if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
        else stage.requestFullscreen().catch(() => {});
      });
    }

    setupRoiEditor() {
      const renderBox = () => {
        const { rx, ry, rw, rh } = computeVideoBox(this.videoEl);
        const [x1, y1, x2, y2] = this.draftRoi;
        this.roiBox.style.left = `${rx + x1 * rw}px`;
        this.roiBox.style.top = `${ry + y1 * rh}px`;
        this.roiBox.style.width = `${Math.max(4, (x2 - x1) * rw)}px`;
        this.roiBox.style.height = `${Math.max(4, (y2 - y1) * rh)}px`;
      };

      const toggleRoi = (open) => {
        this.roiOpen = open;
        this.roiBtn.classList.toggle("active", open);
        this.roiToolbar.classList.toggle("hidden", !open);
        this.roiLayer.classList.toggle("hidden", !open);
        if (open) {
          const cur = (this.cam.settings && this.cam.settings.roi) || [0, 0, 1, 1];
          this.draftRoi = [...cur];
          requestAnimationFrame(renderBox);
        }
      };

      this.roiBtn.addEventListener("click", () => toggleRoi(!this.roiOpen));
      this.el.querySelector(".btn-roi-cancel").addEventListener("click", () => toggleRoi(false));
      this.el.querySelector(".btn-roi-full").addEventListener("click", () => {
        this.draftRoi = [0, 0, 1, 1];
        renderBox();
      });
      this.el.querySelector(".btn-roi-save").addEventListener("click", async () => {
        await this.patchSettings({ roi: this.draftRoi.map((n) => Number(n.toFixed(4))) });
        toggleRoi(false);
      });

      let startPt = null;
      const toNorm = (ev) => {
        const { rect, rx, ry, rw, rh } = computeVideoBox(this.videoEl);
        const nx = Math.min(1, Math.max(0, (ev.clientX - rect.left - rx) / rw));
        const ny = Math.min(1, Math.max(0, (ev.clientY - rect.top - ry) / rh));
        return [nx, ny];
      };

      this.roiLayer.addEventListener("pointerdown", (ev) => {
        startPt = toNorm(ev);
        this.roiLayer.setPointerCapture(ev.pointerId);
      });
      this.roiLayer.addEventListener("pointermove", (ev) => {
        if (!startPt) return;
        const cur = toNorm(ev);
        this.draftRoi = [
          Math.min(startPt[0], cur[0]),
          Math.min(startPt[1], cur[1]),
          Math.max(startPt[0], cur[0]),
          Math.max(startPt[1], cur[1]),
        ];
        renderBox();
      });
      this.roiLayer.addEventListener("pointerup", () => {
        if (startPt && (this.draftRoi[2] - this.draftRoi[0] < 0.05 || this.draftRoi[3] - this.draftRoi[1] < 0.05)) {
          this.draftRoi = [0, 0, 1, 1];
          renderBox();
        }
        startPt = null;
      });
      window.addEventListener("resize", () => {
        if (this.roiOpen) renderBox();
      });
    }

    update(cam, streamGen) {
      this.cam = cam;
      this.nameEl.textContent = cam.name;
      const streaming = cam.online && (cam.streamState === "STREAMING" || cam.streamState === "THERMAL_THROTTLED");
      this.dotEl.className = "dot" + (cam.streamState === "THERMAL_THROTTLED" ? " warn" : streaming ? " live" : cam.online ? " warn" : "");

      const chargeIcon = cam.isCharging ? "⚡" : "";
      this.batEl.textContent = cam.batteryPct >= 0 ? `${chargeIcon}${cam.batteryPct}%` : "--%";
      this.tempEl.textContent = cam.batteryTempC > 0 ? `${cam.batteryTempC.toFixed(1)}°C` : "--°C";
      this.tempEl.classList.toggle("hot", cam.batteryTempC >= 40);
      this.kbpsEl.textContent = `${cam.liveKbps || 0} kbps`;

      const st = cam.settings || {};
      const stateLabel = cam.online ? (cam.streamState || "ONLINE") : "OFFLINE";
      this.metaEl.textContent = `${st.resolution || "720p"} · ${st.fps || 10}fps · ${cam.orientationLabel || st.orientationMode || "Auto"} · ${stateLabel}`;
      this.syncPauseVisual();

      const paused = Boolean(st.paused) || cam.streamState === "PAUSED";
      if (paused) {
        if (this.retryTimer) clearTimeout(this.retryTimer);
        this.closePC();
        this.videoEl.srcObject = null;
        this.setOverlay("Cámara en pausa (Standby)");
      }

      if (this.controlsOpen) {
        const active = document.activeElement;
        const draggingSlider = active && this.drawerEl.contains(active) && active.tagName === "INPUT";
        if (!draggingSlider) this.renderControls();
      }

      if (!paused && streamGen && streamGen !== this.lastStreamGen) {
        this.lastStreamGen = streamGen;
        this.retryMs = 600;
        this.reconnectNow(250);
      }
    }

    syncPauseVisual() {
      const paused = Boolean(this.cam.settings && this.cam.settings.paused) || this.cam.streamState === "PAUSED";
      this.pauseBtn.textContent = paused ? "▶" : "⏸";
      this.pauseBtn.title = paused ? "Encender cámara" : "Pausar cámara (Standby)";
      this.pauseBtn.classList.toggle("active", paused);
    }

    setOverlay(text) {
      if (!text) this.overlayEl.classList.add("hidden");
      else {
        this.overlayEl.textContent = text;
        this.overlayEl.classList.remove("hidden");
      }
    }

    reconnectNow(delayMs = 200) {
      if (this.destroyed) return;
      if (this.retryTimer) clearTimeout(this.retryTimer);
      this.retryTimer = setTimeout(() => this.connectWHEP(), delayMs);
    }

    scheduleRetry(reason) {
      if (this.destroyed) return;
      this.setOverlay(reason || "Reconectando video...");
      if (this.retryTimer) clearTimeout(this.retryTimer);
      const wait = this.retryMs;
      this.retryMs = Math.min(this.retryMs * 1.6, 4000);
      this.retryTimer = setTimeout(() => this.connectWHEP(), wait);
    }

    closePC() {
      if (this.pc) {
        try { this.pc.close(); } catch (_) {}
        this.pc = null;
      }
    }

    async connectWHEP() {
      if (this.destroyed) return;
      if ((this.cam.settings && this.cam.settings.paused) || this.cam.streamState === "PAUSED") {
        this.setOverlay("Cámara en pausa (Standby)");
        return;
      }
      const attemptId = ++this.connectAttempt;
      this.closePC();

      const pc = new RTCPeerConnection({ iceServers: [] });
      this.pc = pc;
      pc.addTransceiver("video", { direction: "recvonly" });
      pc.addTransceiver("audio", { direction: "recvonly" });

      const remoteStream = new MediaStream();
      pc.ontrack = (ev) => {
        if (attemptId !== this.connectAttempt) return;
        remoteStream.addTrack(ev.track);
        this.videoEl.srcObject = remoteStream;
        this.videoEl.muted = this.muted;
        this.videoEl.play().catch(() => {});
        this.retryMs = 800;
        this.setOverlay(null);
      };

      pc.oniceconnectionstatechange = () => {
        if (attemptId !== this.connectAttempt || this.destroyed) return;
        const state = pc.iceConnectionState;
        if (state === "connected" || state === "completed") {
          this.retryMs = 800;
          this.setOverlay(null);
        } else if (state === "failed" || state === "disconnected" || state === "closed") {
          this.scheduleRetry("Reconectando stream...");
        }
      };

      try {
        const offer = await pc.createOffer();
        await pc.setLocalDescription(offer);
        await new Promise((resolve) => {
          if (pc.iceGatheringState === "complete") return resolve();
          const onState = () => {
            if (pc.iceGatheringState === "complete") {
              pc.removeEventListener("icegatheringstatechange", onState);
              resolve();
            }
          };
          pc.addEventListener("icegatheringstatechange", onState);
          setTimeout(resolve, 700);
        });
        if (attemptId !== this.connectAttempt || this.destroyed) return;

        const resp = await fetch(`/whep/${encodeURIComponent(this.id)}`, {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/sdp" },
          body: pc.localDescription.sdp,
        });
        if (attemptId !== this.connectAttempt || this.destroyed) return;
        if (!resp.ok) {
          this.scheduleRetry(this.cam.online ? "Esperando video del celular..." : "Cámara desconectada");
          return;
        }
        const answerSDP = await resp.text();
        await pc.setRemoteDescription({ type: "answer", sdp: answerSDP });
      } catch (_) {
        if (attemptId === this.connectAttempt) this.scheduleRetry("Reconectando...");
      }
    }

    takeLocalSnapshot() {
      if (!this.videoEl.videoWidth) return;
      const canvas = document.createElement("canvas");
      canvas.width = this.videoEl.videoWidth;
      canvas.height = this.videoEl.videoHeight;
      canvas.getContext("2d").drawImage(this.videoEl, 0, 0);
      const a = document.createElement("a");
      a.href = canvas.toDataURL("image/jpeg", 0.92);
      const stamp = new Date().toISOString().replace(/[:.]/g, "-");
      a.download = `${this.cam.name.replace(/\s+/g, "_")}_${stamp}.jpg`;
      a.click();
    }

    async sendControl(action, value) {
      try {
        await apiFetch(`/api/cameras/${encodeURIComponent(this.id)}/control`, {
          method: "POST",
          body: JSON.stringify({ action, value }),
        });
      } catch (err) {
        console.warn("control error:", err);
      }
    }

    async patchSettings(patch) {
      try {
        const res = await apiFetch(`/api/cameras/${encodeURIComponent(this.id)}/settings`, {
          method: "PATCH",
          body: JSON.stringify(patch),
        });
        if (res.settings) {
          this.cam.settings = res.settings;
          if (this.controlsOpen) this.renderControls();
        }
      } catch (err) {
        console.warn("settings error:", err);
      }
    }

    renderControls() {
      const st = this.cam.settings || {};
      const caps = this.cam.capabilities || {};
      const zMin = caps.zoomMin || 1.0;
      const zMax = Math.max(caps.zoomMax || 4.0, zMin + 0.5);
      const eMin = typeof caps.exposureMin === "number" ? caps.exposureMin : -6;
      const eMax = typeof caps.exposureMax === "number" && caps.exposureMax > eMin ? caps.exposureMax : 6;
      const hMinPct = Math.round((st.heightRatioMin || 0.20) * 100);
      const scorePct = Math.round((st.scoreThreshold || 0.45) * 100);

      this.drawerEl.innerHTML = `
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Zoom</span><span class="val-zoom">${(st.zoom || 1).toFixed(1)}×</span></div>
          <input class="rng-zoom" type="range" min="${zMin}" max="${zMax}" step="0.1" value="${st.zoom || 1}" />
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Brillo / Exposición</span><span class="val-exp">${st.exposure || 0}</span></div>
          <input class="rng-exp" type="range" min="${eMin}" max="${eMax}" step="1" value="${st.exposure || 0}" />
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Tamaño mín. persona</span><span class="val-hmin">${hMinPct}%</span></div>
          <input class="rng-hmin" type="range" min="10" max="80" step="5" value="${hMinPct}" />
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Confianza detector</span><span class="val-score">${scorePct}%</span></div>
          <input class="rng-score" type="range" min="30" max="80" step="5" value="${scorePct}" />
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Orientación</span></div>
          <div class="ctrl-row">
            ${["auto", "0", "90", "180", "270"].map((m) =>
              `<button class="chip ${st.orientationMode === m ? "active" : ""}" data-orient="${m}">${m === "auto" ? "Auto" : m + "°"}</button>`
            ).join("")}
          </div>
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Calidad y FPS</span></div>
          <div class="ctrl-row">
            ${["480p", "720p", "1080p"].map((r) =>
              `<button class="chip ${st.resolution === r ? "active" : ""}" data-res="${r}">${r}</button>`
            ).join("")}
            ${[10, 12, 15].map((f) =>
              `<button class="chip ${(st.fps || 10) === f ? "active" : ""}" data-fps="${f}">${f}fps</button>`
            ).join("")}
          </div>
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Cámara</span></div>
          <div class="ctrl-row">
            <button class="chip btn-lantern ${st.lantern ? "active" : ""}">💡 Linterna</button>
            <button class="chip btn-af ${st.autoFocus !== false ? "active" : ""}">🎯 Autofoco</button>
            <button class="chip btn-mic ${st.audioEnabled !== false ? "active" : ""}">🎙 Mic</button>
          </div>
        </div>
        <div class="ctrl-group">
          <div class="ctrl-label"><span>Acciones</span></div>
          <div class="ctrl-row">
            <button class="chip btn-restart">↻ Reiniciar</button>
            <button class="chip btn-rename">✎ Renombrar</button>
            <button class="chip btn-delete">🗑 Quitar</button>
          </div>
        </div>
      `;

      const bindRange = (sel, lblSel, fmt, onCommit) => {
        const inp = this.drawerEl.querySelector(sel);
        const lbl = this.drawerEl.querySelector(lblSel);
        inp.addEventListener("input", () => { lbl.textContent = fmt(inp.value); });
        inp.addEventListener("change", () => onCommit(Number(inp.value)));
      };

      bindRange(".rng-zoom", ".val-zoom", (v) => `${Number(v).toFixed(1)}×`, (v) => {
        this.cam.settings.zoom = v;
        this.sendControl("zoom", v);
      });
      bindRange(".rng-exp", ".val-exp", (v) => `${v}`, (v) => {
        this.cam.settings.exposure = v;
        this.sendControl("exposure", v);
      });
      bindRange(".rng-hmin", ".val-hmin", (v) => `${v}%`, (v) => {
        this.patchSettings({ heightRatioMin: v / 100, widthRatioMin: Math.max(0.10, (v - 5) / 100) });
      });
      bindRange(".rng-score", ".val-score", (v) => `${v}%`, (v) => {
        this.patchSettings({ scoreThreshold: v / 100 });
      });

      this.drawerEl.querySelectorAll("[data-orient]").forEach((btn) => {
        btn.addEventListener("click", () => this.patchSettings({ orientationMode: btn.dataset.orient }));
      });
      this.drawerEl.querySelectorAll("[data-res]").forEach((btn) => {
        btn.addEventListener("click", () => this.patchSettings({ resolution: btn.dataset.res }));
      });
      this.drawerEl.querySelectorAll("[data-fps]").forEach((btn) => {
        btn.addEventListener("click", () => this.patchSettings({ fps: Number(btn.dataset.fps) }));
      });

      this.drawerEl.querySelector(".btn-lantern").addEventListener("click", () => {
        const next = !this.cam.settings.lantern;
        this.cam.settings.lantern = next;
        this.renderControls();
        this.sendControl("lantern", next);
      });
      this.drawerEl.querySelector(".btn-af").addEventListener("click", () => {
        const next = !(this.cam.settings.autoFocus !== false);
        this.cam.settings.autoFocus = next;
        this.renderControls();
        this.sendControl("autofocus", next);
      });
      this.drawerEl.querySelector(".btn-mic").addEventListener("click", () => {
        this.patchSettings({ audioEnabled: !(this.cam.settings.audioEnabled !== false) });
      });
      this.drawerEl.querySelector(".btn-restart").addEventListener("click", () => {
        this.sendControl("soft_restart", true);
      });
      this.drawerEl.querySelector(".btn-rename").addEventListener("click", async () => {
        const next = prompt("Nuevo nombre para la cámara:", this.cam.name);
        if (!next || !next.trim()) return;
        await apiFetch(`/api/cameras/${encodeURIComponent(this.id)}`, {
          method: "PATCH",
          body: JSON.stringify({ name: next.trim() }),
        });
      });
      this.drawerEl.querySelector(".btn-delete").addEventListener("click", async () => {
        if (!confirm(`¿Desemparejar "${this.cam.name}"?`)) return;
        await apiFetch(`/api/cameras/${encodeURIComponent(this.id)}`, { method: "DELETE" });
      });
    }

    destroy() {
      this.destroyed = true;
      if (this.retryTimer) clearTimeout(this.retryTimer);
      this.closePC();
      this.el.remove();
    }
  }

  function syncGridLayout() {
    const count = tiles.size;
    emptyState.classList.toggle("hidden", count > 0);
    cameraGrid.classList.toggle("hidden", count === 0);
    cameraGrid.classList.remove("grid-1", "grid-2", "grid-4");
    if (count <= 1) cameraGrid.classList.add("grid-1");
    else if (count === 2) cameraGrid.classList.add("grid-2");
    else cameraGrid.classList.add("grid-4");

    let online = 0;
    for (const c of cameras.values()) if (c.online) online++;
    onlineBadge.textContent = `${online}/${count} en línea`;

    // Sync filter dropdown in Grabaciones tab
    const curVal = eventsCamFilter.value;
    eventsCamFilter.innerHTML = `<option value="">Todas las cámaras</option>` +
      Array.from(cameras.values()).map((c) => `<option value="${c.id}">${c.name}</option>`).join("");
    eventsCamFilter.value = curVal;
  }

  function upsertCamera(cam, streamGen = 0) {
    cameras.set(cam.id, cam);
    if (tiles.has(cam.id)) tiles.get(cam.id).update(cam, streamGen);
    else {
      const tile = new CameraTile(cam);
      tiles.set(cam.id, tile);
      cameraGrid.appendChild(tile.el);
    }
    syncGridLayout();
  }

  function removeCamera(camId) {
    cameras.delete(camId);
    if (tiles.has(camId)) {
      tiles.get(camId).destroy();
      tiles.delete(camId);
    }
    syncGridLayout();
  }

  // --- Events / Recordings Tab ---
  async function loadEvents() {
    const camId = eventsCamFilter.value;
    const qs = camId ? `?camera=${encodeURIComponent(camId)}&limit=60` : "?limit=60";
    const data = await apiFetch(`/api/events${qs}`);
    if (data.recordingsDir) {
      recordingsPathLabel.textContent = `Carpeta: ${data.recordingsDir}`;
    }
    const list = data.events || [];
    eventsEmpty.classList.toggle("hidden", list.length > 0);
    eventsGrid.innerHTML = "";
    for (const ev of list) {
      const card = document.createElement("article");
      card.className = "event-card";
      const dt = new Date(ev.ts).toLocaleString();
      const dur = ev.hasClip ? `▶ ${ev.durationSec.toFixed(1)}s` : "📷 Foto";
      const dist = ev.estDistanceM ? ` · ~${ev.estDistanceM}m` : "";
      card.innerHTML = `
        <div class="event-thumb-wrap">
          <img src="/api/events/${encodeURIComponent(ev.id)}/thumb" loading="lazy" alt="Captura" />
          <span class="clip-badge">${dur}</span>
        </div>
        <div class="event-info">
          <div class="event-title">${ev.cameraName || ev.cameraId}</div>
          <div class="event-sub">${dt} · ${Math.round(ev.score * 100)}%${dist}</div>
        </div>
      `;
      card.addEventListener("click", () => openClipModal(ev));
      eventsGrid.appendChild(card);
    }
  }

  function openClipModal(ev) {
    activeClipEvent = ev;
    const dt = new Date(ev.ts).toLocaleString();
    clipModalTitle.textContent = `${ev.cameraName || ev.cameraId} · ${dt}`;
    clipModalMeta.textContent = `Confianza ${Math.round(ev.score * 100)}% · Alto ${Math.round(ev.heightRatio * 100)}%` +
      (ev.hasClip ? ` · Clip ${ev.durationSec.toFixed(1)}s` : "");

    if (ev.hasClip) {
      const url = `/api/events/${encodeURIComponent(ev.id)}/clip`;
      clipPlayerWrap.innerHTML = `<video controls autoplay playsinline src="${url}"></video>`;
      clipDownloadLink.href = url;
      clipDownloadLink.download = `veredacam_${ev.id}.mp4`;
    } else {
      const url = `/api/events/${encodeURIComponent(ev.id)}/photo`;
      clipPlayerWrap.innerHTML = `<img src="${url}" alt="Foto evento" />`;
      clipDownloadLink.href = url;
      clipDownloadLink.download = `veredacam_${ev.id}.jpg`;
    }
    clipModal.classList.remove("hidden");
  }

  function closeClipModal() {
    clipModal.classList.add("hidden");
    clipPlayerWrap.innerHTML = "";
    activeClipEvent = null;
  }

  function showEventToast(ev) {
    const dt = new Date(ev.ts).toLocaleTimeString();
    alertToast.textContent = `🚨 Persona en ${ev.cameraName || ev.cameraId} (${dt}) · Clic para ver clip`;
    alertToast.classList.remove("hidden");
    alertToast.onclick = () => {
      alertToast.classList.add("hidden");
      openClipModal(ev);
    };
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => alertToast.classList.add("hidden"), 10000);
  }

  function connectViewerWS() {
    if (viewerWS) viewerWS.close();
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${location.host}/ws/viewer`);
    viewerWS = ws;

    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.type === "camera_status" && msg.camera) {
          upsertCamera(msg.camera, msg.streamGen || 0);
        } else if (msg.type === "camera_deleted" && msg.cameraId) {
          removeCamera(msg.cameraId);
        } else if (msg.type === "event_new" && msg.event) {
          if (activeTab === "events") {
            loadEvents();
          } else {
            unreadCount++;
            eventsUnread.textContent = String(unreadCount);
            eventsUnread.classList.remove("hidden");
            showEventToast(msg.event);
          }
        }
      } catch (_) {}
    };

    ws.onclose = () => {
      if (viewerWS === ws) wsRetryTimer = setTimeout(connectViewerWS, 2000);
    };
  }

  async function loadCameras() {
    const data = await apiFetch("/api/cameras");
    for (const cam of data.cameras || []) upsertCamera(cam, 0);
    syncGridLayout();
  }

  async function requestPairingCode() {
    pairCodeValue.textContent = "......";
    pairQrImg.classList.add("hidden");
    const data = await apiFetch("/api/pairing-codes", { method: "POST", body: "{}" });
    pairServerUrl.textContent = data.serverUrl || location.origin;
    pairCodeValue.textContent = data.code;
    if (data.qrDataUrl) {
      pairQrImg.src = data.qrDataUrl;
      pairQrImg.classList.remove("hidden");
    }
  }

  // Events wiring
  tabLive.addEventListener("click", () => switchTab("live"));
  tabEvents.addEventListener("click", () => switchTab("events"));
  eventsCamFilter.addEventListener("change", () => loadEvents());
  document.getElementById("btn-refresh-events").addEventListener("click", () => loadEvents());

  document.getElementById("btn-close-clip").addEventListener("click", closeClipModal);
  btnDeleteClip.addEventListener("click", async () => {
    if (!activeClipEvent) return;
    if (!confirm("¿Borrar esta grabación del historial y del disco?")) return;
    await apiFetch(`/api/events/${encodeURIComponent(activeClipEvent.id)}`, { method: "DELETE" });
    closeClipModal();
    if (activeTab === "events") loadEvents();
  });

  loginForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    loginError.textContent = "";
    try {
      await apiFetch("/api/auth/login", {
        method: "POST",
        body: JSON.stringify({ password: passwordInput.value }),
      });
      passwordInput.value = "";
      showApp();
      await loadCameras();
      connectViewerWS();
    } catch (err) {
      loginError.textContent = err.message;
    }
  });

  document.getElementById("btn-logout").addEventListener("click", async () => {
    await apiFetch("/api/auth/logout", { method: "POST", body: "{}" }).catch(() => {});
    showLogin();
  });

  document.getElementById("btn-pair").addEventListener("click", async () => {
    pairModal.classList.remove("hidden");
    await requestPairingCode().catch(() => {});
  });
  document.getElementById("btn-new-code").addEventListener("click", () => requestPairingCode().catch(() => {}));
  const closePair = () => pairModal.classList.add("hidden");
  document.getElementById("btn-close-pair").addEventListener("click", closePair);
  document.getElementById("btn-done-pair").addEventListener("click", closePair);

  // Boot
  (async () => {
    try {
      await apiFetch("/api/auth/me");
      showApp();
      await loadCameras();
      connectViewerWS();
    } catch (_) {
      showLogin();
    }
  })();
})();
