/* XEHN orbital ring: flowing-light orbital animation
   (comet-tail arc + expanding pulse rings) onto a HiDPI canvas.
   Optimized with offscreen comet + static glow sprite caching, cached tokens/rect,
   and frame pacing so visuals stay identical at minimal CPU/GPU cost. */
(function () {
  const TAU = Math.PI * 2;

  function hexToRgb(c) {
    c = (c || "").trim();
    if (c.startsWith("#")) {
      let h = c.slice(1);
      if (h.length === 3) h = h.split("").map((v) => v + v).join("");
      const n = parseInt(h, 16);
      return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
    }
    const m = c.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
    return m ? [+m[1], +m[2], +m[3]] : [16, 185, 129];
  }
  const rgba = (c, a) => `rgba(${c[0]},${c[1]},${c[2]},${Math.max(0, Math.min(1, a)).toFixed(3)})`;
  const lighten = (c, k) => c.map((v) => Math.round(v + (255 - v) * k));

  // mode -> motion profile + frame interval (ms) for low CPU/GPU usage
  const PROFILES = {
    idle: { speed: 0.45, arc: 0.95, alpha: 0.45, pulse: 0, frameMs: 66 },
    scan: { speed: 4.4, arc: 2.35, alpha: 1, pulse: 1.8, pulses: 2, frameMs: 33 },
    steady: { speed: 0.85, arc: 1.45, alpha: 1, pulse: 3.4, pulses: 1, frameMs: 50 },
    fault: { speed: 0, arc: 0, alpha: 1, pulse: 0, frameMs: 100 },
  };

  class ConnectionRing {
    constructor(canvas) {
      this.canvas = canvas;
      this.ctx = canvas.getContext("2d");
      this.mode = "idle";
      this.raf = null;
      this.angle = -Math.PI / 2;
      this.last = 0;
      this.lastPaint = 0;
      this.clock = 0;
      this._paused = false;
      this._w = 0;
      this._h = 0;
      this._dpr = 1;
      this._tokenKey = "";
      this._tokens = null;
      this._spriteCanvas = document.createElement("canvas");
      this._spriteKey = "";
      this._glowCanvas = document.createElement("canvas");
      this._glowKey = "";
      this.reducedMotion = !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
      this.loop = this.loop.bind(this);
      this.onVisibilityChange = this.onVisibilityChange.bind(this);
      document.addEventListener("visibilitychange", this.onVisibilityChange);
      this._ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => {
        this._measure();
        this.draw();
      }) : null;
      if (this._ro) this._ro.observe(canvas);
      this._measure();
      this.draw();
      this.syncAnimation();
    }

    _measure() {
      if (!this.canvas) return;
      const rect = this.canvas.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      this._w = rect.width;
      this._h = rect.height;
      this._dpr = Math.min(window.devicePixelRatio || 1, 2);
      const pw = Math.round(this._w * this._dpr);
      const ph = Math.round(this._h * this._dpr);
      if (this.canvas.width !== pw || this.canvas.height !== ph) {
        this.canvas.width = pw;
        this.canvas.height = ph;
        this._spriteKey = "";
        this._glowKey = "";
      }
    }

    invalidateTheme() {
      this._tokenKey = "";
      this._spriteKey = "";
      this._glowKey = "";
      this.draw();
    }

    setPaused(p) {
      const next = !!p;
      if (this._paused === next) return;
      this._paused = next;
      if (!this._paused) {
        this._measure();
        this.draw();
      }
      this.syncAnimation();
    }

    setMode(m) {
      const next = PROFILES[m] ? m : "idle";
      if (next === this.mode) return;
      this.mode = next;
      this._tokenKey = "";
      this._spriteKey = "";
      this._glowKey = "";
      this.draw();
      this.syncAnimation();
    }

    shouldAnimate() {
      return !!this.canvas && !this._paused && !document.hidden && !window.__xehnOccluded && !this.reducedMotion && this.mode !== "fault";
    }

    syncAnimation() {
      if (!this.shouldAnimate()) {
        if (this.raf) cancelAnimationFrame(this.raf);
        this.raf = null;
        this.last = 0;
        this.lastPaint = 0;
        return;
      }
      if (!this.raf) {
        this.last = 0;
        this.lastPaint = 0;
        this.raf = requestAnimationFrame(this.loop);
      }
    }

    onVisibilityChange() {
      if (!document.hidden && !this._paused && !window.__xehnOccluded) {
        this._measure();
        this.draw();
      }
      this.syncAnimation();
    }

    destroy() {
      if (this.raf) cancelAnimationFrame(this.raf);
      this.raf = null;
      if (this._ro) {
        this._ro.disconnect();
        this._ro = null;
      }
      document.removeEventListener("visibilitychange", this.onVisibilityChange);
      if (this._spriteCanvas) {
        this._spriteCanvas.width = 0;
        this._spriteCanvas.height = 0;
        this._spriteCanvas = null;
      }
      if (this._glowCanvas) {
        this._glowCanvas.width = 0;
        this._glowCanvas.height = 0;
        this._glowCanvas = null;
      }
      this.canvas = null;
    }

    loop(ts) {
      if (!this.canvas) return;
      if (!this.shouldAnimate()) { this.raf = null; this.last = 0; this.lastPaint = 0; return; }
      if (!document.body.contains(this.canvas)) { this.destroy(); return; }
      const p = PROFILES[this.mode];
      if (this.lastPaint && (ts - this.lastPaint) < p.frameMs) {
        this.raf = requestAnimationFrame(this.loop);
        return;
      }
      const dt = this.last ? Math.min(0.12, (ts - this.last) / 1000) : 0;
      this.last = ts;
      this.lastPaint = ts;
      if (!this.reducedMotion) {
        this.angle = (this.angle + p.speed * dt) % TAU;
        this.clock += dt;
      }
      this.draw();
      this.raf = requestAnimationFrame(this.loop);
    }

    tokens() {
      const theme = document.documentElement.getAttribute("data-theme") || "auto";
      const key = `${theme}|${this.mode}`;
      if (this._tokens && this._tokenKey === key) return this._tokens;
      const st = getComputedStyle(document.documentElement);
      const pick = (v, d) => hexToRgb(st.getPropertyValue(v) || d);
      let accent = pick("--brand", "#3B82F6");
      if (this.mode === "steady") accent = pick("--success", "#34D399");
      else if (this.mode === "fault") accent = pick("--danger", "#EF4444");
      else if (this.mode === "idle") accent = pick("--ink-muted", "#8B95A7");
      this._tokens = { accent, track: pick("--ring-track", "#263042") };
      this._tokenKey = key;
      return this._tokens;
    }

    _ensureGlowSprite(w, h, dpr, orb, r, accent) {
      const theme = document.documentElement.getAttribute("data-theme") || "auto";
      const key = `${w}x${h}@${dpr}|${this.mode}|${theme}`;
      if (this._glowKey === key) return;
      this._glowKey = key;
      const gc = this._glowCanvas;
      gc.width = Math.max(1, Math.round(w * dpr));
      gc.height = Math.max(1, Math.round(h * dpr));
      const gctx = gc.getContext("2d");
      gctx.save();
      gctx.scale(dpr, dpr);
      gctx.clearRect(0, 0, w, h);
      const cx = w / 2;
      const cy = h / 2;
      const g = gctx.createRadialGradient(cx, cy, orb * 0.88, cx, cy, r * 1.48);
      g.addColorStop(0, rgba(accent, 0.14));
      g.addColorStop(0.55, rgba(accent, 0.05));
      g.addColorStop(1, rgba(accent, 0));
      gctx.fillStyle = g;
      gctx.beginPath();
      gctx.arc(cx, cy, r * 1.48, 0, TAU);
      gctx.fill();
      gctx.restore();
    }

    _ensureCometSprite(w, h, dpr, r, p, accent) {
      const theme = document.documentElement.getAttribute("data-theme") || "auto";
      const key = `${w}x${h}@${dpr}|${this.mode}|${theme}`;
      if (this._spriteKey === key) return;
      this._spriteKey = key;
      const sc = this._spriteCanvas;
      sc.width = Math.max(1, Math.round(w * dpr));
      sc.height = Math.max(1, Math.round(h * dpr));
      const sctx = sc.getContext("2d");
      sctx.save();
      sctx.scale(dpr, dpr);
      sctx.clearRect(0, 0, w, h);

      const cx = w / 2;
      const cy = h / 2;
      if (p.arc > 0) {
        sctx.lineCap = "round";
        const steps = 48;
        const headCol = lighten(accent, 0.38);
        // Bake comet tail ending at angle = 0 (3 o'clock), then rotate cheaply per frame
        for (let i = 0; i < steps; i++) {
          const f0 = i / steps;
          const f1 = (i + 1) / steps;
          const a0 = -p.arc * (1 - f0);
          const a1 = -p.arc * (1 - f1) + 0.02;
          sctx.beginPath();
          sctx.arc(cx, cy, r, a0, a1);
          sctx.strokeStyle = rgba(f1 > 0.9 ? headCol : accent, f1 * f1 * p.alpha);
          sctx.lineWidth = (0.45 + 0.55 * f1) * 4.2;
          sctx.stroke();
        }
        const hx = cx + r;
        const hy = cy;
        const hg = sctx.createRadialGradient(hx, hy, 0, hx, hy, 10);
        hg.addColorStop(0, rgba(headCol, 0.96 * p.alpha));
        hg.addColorStop(0.45, rgba(accent, 0.45 * p.alpha));
        hg.addColorStop(1, rgba(accent, 0));
        sctx.fillStyle = hg;
        sctx.beginPath();
        sctx.arc(hx, hy, 10, 0, TAU);
        sctx.fill();
      }
      sctx.restore();
    }

    draw() {
      const c = this.canvas;
      if (!c) return;
      if (this._w <= 0 || this._h <= 0) {
        this._measure();
        if (this._w <= 0 || this._h <= 0) return;
      }
      const w = this._w;
      const h = this._h;
      const dpr = this._dpr;
      const ctx = this.ctx;
      ctx.save();
      ctx.scale(dpr, dpr);
      ctx.clearRect(0, 0, w, h);

      const cx = w / 2;
      const cy = h / 2;
      const orb = Math.min(w, h) * 0.255;
      const r = orb * 1.18 + 9;
      const p = PROFILES[this.mode];
      const { accent, track } = this.tokens();
      const t = this.clock;

      // pre-baked soft glow behind orb (zero per-frame gradient allocation)
      if (this.mode !== "idle") {
        this._ensureGlowSprite(w, h, dpr, orb, r, accent);
        ctx.drawImage(this._glowCanvas, 0, 0, w, h);
      }

      // breathing track
      const breathe = this.mode === "idle" ? 0.55 + 0.25 * Math.sin((t / 3.6) * TAU) : 0.72;
      ctx.lineCap = "round";
      ctx.beginPath();
      ctx.arc(cx, cy, r, 0, TAU);
      ctx.strokeStyle = rgba(this.mode === "fault" ? accent : track, this.mode === "fault" ? 0.7 : breathe * 0.75);
      ctx.lineWidth = 2;
      ctx.stroke();

      // pulse rings
      if (p.pulse) {
        for (let i = 0; i < (p.pulses || 1); i++) {
          const f = (((t / p.pulse) + i / (p.pulses || 1)) % 1);
          const rr = r + f * (Math.min(w, h) / 2 - r - 2);
          ctx.beginPath();
          ctx.arc(cx, cy, rr, 0, TAU);
          ctx.strokeStyle = rgba(accent, (1 - f) * 0.34);
          ctx.lineWidth = 1.4;
          ctx.stroke();
        }
      }

      // comet tail (single rotated GPU drawImage blit)
      if (p.arc > 0) {
        this._ensureCometSprite(w, h, dpr, r, p, accent);
        ctx.save();
        ctx.translate(cx, cy);
        ctx.rotate(this.angle);
        ctx.drawImage(this._spriteCanvas, -cx, -cy, w, h);
        ctx.restore();
      }

      // fault: broken ring gap
      if (this.mode === "fault") {
        ctx.beginPath();
        ctx.arc(cx, cy, r, -Math.PI / 2 + 0.25, -Math.PI / 2 + TAU - 0.25);
        ctx.strokeStyle = rgba(accent, 0.85);
        ctx.lineWidth = 2.6;
        ctx.stroke();
      }
      ctx.restore();
    }
  }

  window.ConnectionRing = ConnectionRing;
})();
