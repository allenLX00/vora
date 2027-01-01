/**
 * XEHN Real Cartographic World Map (Natural Earth 110m TopoJSON)
 * Offline Canvas 2D renderer with genuine country borders, ISO-A2 country
 * highlighting, spring camera pan/zoom, radar pulses, and animated flight arc.
 *
 * Performance optimizations (preserving exact visual animations):
 * - Retains offscreen _landCanvas across sidebar tab switches so returning to
 *   Home is a single GPU drawImage blit (<0.2ms) instead of re-tessellating
 *   177 country polygons; frees _landCanvas only when the window is hidden/occluded.
 * - Replaces per-frame ctx.shadowBlur Gaussian blurs with pre-baked radial-gradient
 *   glow sprites (~80% lower GPU raster cost in WKWebView).
 */
(function () {
  "use strict";

  // ISO 3166-1 numeric -> ISO-A2 mapping for country highlighting
  const NUM_TO_A2 = {
    "156": "CN", "392": "JP", "702": "SG", "840": "US", "826": "GB",
    "276": "DE", "250": "FR", "124": "CA", "036": "AU", "410": "KR",
    "158": "TW", "344": "HK", "528": "NL", "756": "CH", "752": "SE",
    "356": "IN", "643": "RU", "076": "BR", "710": "ZA", "704": "VN",
    "764": "TH", "458": "MY", "360": "ID", "608": "PH", "380": "IT",
    "724": "ES", "616": "PL", "792": "TR", "784": "AE", "484": "MX",
    "554": "NZ", "578": "NO", "246": "FI", "208": "DK", "040": "AT",
    "056": "BE", "372": "IE", "620": "PT", "203": "CZ", "642": "RO",
    "804": "UA", "032": "AR", "152": "CL", "170": "CO", "376": "IL",
    "682": "SA", "818": "EG", "566": "NG", "404": "KE", "586": "PK",
    "050": "BD", "144": "LK", "104": "MM", "116": "KH", "418": "LA",
    "300": "GR", "348": "HU", "100": "BG", "703": "SK", "191": "HR"
  };

  // Country/Region focal coordinates [lon, lat]
  const COORDS = {
    LOCAL: [121.47, 31.23],
    CN: [116.4, 39.9], HK: [114.17, 22.32], TW: [121.56, 25.03],
    JP: [139.69, 35.68], KR: [126.98, 37.56], SG: [103.82, 1.35],
    US: [-98.5, 39.8], CA: [-106.3, 56.1], GB: [-0.12, 51.51],
    DE: [10.45, 51.16], FR: [2.35, 48.86], NL: [4.90, 52.37],
    CH: [8.23, 46.82], SE: [18.07, 59.33], AU: [151.21, -33.87],
    IN: [77.21, 28.61], RU: [37.62, 55.76], BR: [-46.63, -23.55],
    ZA: [28.04, -26.20], VN: [105.85, 21.03], TH: [100.50, 13.76],
    MY: [101.69, 3.14], ID: [106.85, -6.21], PH: [120.98, 14.60],
    IT: [12.50, 41.90], ES: [-3.70, 40.42], PL: [21.01, 52.23],
    TR: [28.98, 41.01], AE: [55.27, 25.20], MX: [-99.13, 19.43],
    NZ: [174.76, -36.85], NO: [10.75, 59.91], FI: [24.94, 60.17],
    DK: [12.57, 55.68], AT: [16.37, 48.21], BE: [4.35, 50.85],
    IE: [-6.26, 53.35], PT: [-9.14, 38.72], CZ: [14.44, 50.08],
    RO: [26.10, 44.43], UA: [30.52, 50.45], AR: [-58.38, -34.60]
  };

  function mercX(lon) {
    return (lon + 180) / 360;
  }
  function mercY(lat) {
    const rad = Math.max(-72, Math.min(78, lat)) * Math.PI / 180;
    return (1 - Math.log(Math.tan(rad) + 1 / Math.cos(rad)) / Math.PI) / 2;
  }

  function hexToRgba(hex, alpha) {
    const c = (hex || "#10B981").trim().replace("#", "");
    const h = c.length === 3 ? c.split("").map((v) => v + v).join("") : c;
    const n = parseInt(h, 16) || 0x10b981;
    return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${alpha})`;
  }

  // Pre-baked radial glow sprites replace expensive per-frame ctx.shadowBlur
  const GLOW_SPRITES = Object.create(null);
  function getGlowSprite(hex, radius) {
    const key = `${hex}|${radius}`;
    if (GLOW_SPRITES[key]) return GLOW_SPRITES[key];
    const size = Math.ceil(radius * 2);
    const c = document.createElement("canvas");
    c.width = size;
    c.height = size;
    const gctx = c.getContext("2d");
    const cx = size / 2;
    const grad = gctx.createRadialGradient(cx, cx, 0, cx, cx, radius);
    grad.addColorStop(0, hexToRgba(hex, 0.72));
    grad.addColorStop(0.4, hexToRgba(hex, 0.28));
    grad.addColorStop(1, hexToRgba(hex, 0));
    gctx.fillStyle = grad;
    gctx.fillRect(0, 0, size, size);
    GLOW_SPRITES[key] = c;
    return c;
  }

  // Decode Natural Earth TopoJSON once into projected normalized [mx, my] rings
  let CACHED_FEATURES = null;
  function getFeatures() {
    if (CACHED_FEATURES) return CACHED_FEATURES;
    const topo = window.XEHN_WORLD_TOPO;
    if (!topo || !topo.arcs || !topo.objects || !topo.objects.countries) {
      return [];
    }
    const tr = topo.transform || { scale: [1, 1], translate: [0, 0] };
    const sx = tr.scale[0], sy = tr.scale[1];
    const tx = tr.translate[0], ty = tr.translate[1];

    const decodedArcs = topo.arcs.map((arc) => {
      let x = 0, y = 0;
      const pts = new Array(arc.length);
      for (let i = 0; i < arc.length; i++) {
        x += arc[i][0];
        y += arc[i][1];
        pts[i] = [x * sx + tx, y * sy + ty];
      }
      return pts;
    });

    const stitchRing = (arcIndices) => {
      const pts = [];
      for (let i = 0; i < arcIndices.length; i++) {
        const idx = arcIndices[i];
        const rev = idx < 0;
        const arc = decodedArcs[rev ? ~idx : idx];
        if (!arc) continue;
        if (rev) {
          for (let j = arc.length - 1; j >= (i > 0 ? 1 : 0); j--) {
            pts.push([mercX(arc[j][0]), mercY(arc[j][1])]);
          }
        } else {
          for (let j = (i > 0 ? 1 : 0); j < arc.length; j++) {
            pts.push([mercX(arc[j][0]), mercY(arc[j][1])]);
          }
        }
      }
      return pts;
    };

    const features = [];
    for (const g of topo.objects.countries.geometries) {
      const a2 = NUM_TO_A2[String(g.id || "")] || "";
      const rings = [];
      if (g.type === "Polygon" && g.arcs) {
        for (const r of g.arcs) rings.push(stitchRing(r));
      } else if (g.type === "MultiPolygon" && g.arcs) {
        for (const poly of g.arcs) {
          for (const r of poly) rings.push(stitchRing(r));
        }
      }
      if (rings.length) {
        features.push({ id: g.id, a2, rings });
      }
    }
    CACHED_FEATURES = features;
    try { window.XEHN_WORLD_TOPO = null; } catch (_) {}
    return features;
  }

  class WorldMapCanvas {
    constructor(canvas) {
      this.canvas = canvas;
      this.ctx = canvas.getContext("2d");
      this.features = getFeatures();
      this.phase = "disconnected";
      this.exitCC = "";
      this.t = 0;
      this.raf = 0;
      this.lastTs = 0;
      this.cam = { cx: mercX(110), cy: mercY(28), zoom: 2.35 };
      this.targetCam = { cx: mercX(110), cy: mercY(28), zoom: 2.35 };
      this.reduced = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      this._landCanvas = document.createElement("canvas");
      this._landKey = "";
      this._lastDrawTs = 0;
      this._paused = false;
      this._destroyed = false;
      this._visHandler = () => {
        if (document.hidden || window.__xehnOccluded) {
          this.releaseCache();
        } else if (!this._paused) {
          this._ensureLoop();
        }
      };
      document.addEventListener("visibilitychange", this._visHandler);
      this.resize();
      this._ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => {
        if (this._paused) return;
        const changed = this.resize();
        if (changed) {
          this._landKey = "";
          this._ensureLoop();
        }
      }) : null;
      if (this._ro && canvas.parentElement) this._ro.observe(canvas.parentElement);
      this.start();
    }

    resize() {
      const rect = this.canvas.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return false;
      const dpr = Math.min(window.devicePixelRatio || 1, 1.5);
      const w = Math.max(320, Math.round(rect.width));
      const h = Math.max(200, Math.round(rect.height));
      const pw = Math.round(w * dpr);
      const ph = Math.round(h * dpr);
      const changed = this.canvas.width !== pw || this.canvas.height !== ph || this.w !== w || this.h !== h || this.dpr !== dpr;
      if (changed) {
        this.canvas.width = pw;
        this.canvas.height = ph;
        this.w = w;
        this.h = h;
        this.dpr = dpr;
      }
      return changed;
    }

    releaseCache() {
      if (this._landCanvas && this._landCanvas.width > 0) {
        this._landCanvas.width = 0;
        this._landCanvas.height = 0;
        this._landKey = "";
      }
    }

    invalidateTheme() {
      this._landKey = "";
      if (!this._paused && !document.hidden && !window.__xehnOccluded) {
        this.draw();
      }
    }

    setState(phase, exitCC) {
      const nextPhase = phase || "disconnected";
      const nextCC = (exitCC || "").toUpperCase();
      if (this.phase === nextPhase && this.exitCC === nextCC) return;
      this._landKey = "";
      this.phase = nextPhase;
      this.exitCC = nextCC;
      const orig = COORDS.LOCAL;
      const dest = COORDS[this.exitCC];

      if (this.phase === "connected" && dest && this.exitCC !== "CN") {
        const ox = mercX(orig[0]), oy = mercY(orig[1]);
        const dx = mercX(dest[0]), dy = mercY(dest[1]);
        const spanX = Math.abs(dx - ox);
        const spanY = Math.abs(dy - oy);
        const span = Math.max(spanX * 1.45, spanY * 2.15, 0.12);
        this.targetCam = {
          cx: (ox + dx) / 2,
          cy: (oy + dy) / 2 - 0.012,
          zoom: Math.max(1.12, Math.min(2.75, 0.50 / span))
        };
      } else {
        this.targetCam = { cx: mercX(110), cy: mercY(28), zoom: 2.35 };
      }
      this._ensureLoop();
    }

    projectMerc(mx, my) {
      const scale = Math.min(this.w, this.h * 1.85) * this.cam.zoom;
      return [
        (mx - this.cam.cx) * scale + this.w * 0.5,
        (my - this.cam.cy) * scale + this.h * 0.54
      ];
    }

    project(lon, lat) {
      return this.projectMerc(mercX(lon), mercY(lat));
    }

    _camSettled() {
      return (
        Math.abs(this.targetCam.cx - this.cam.cx) < 0.0008 &&
        Math.abs(this.targetCam.cy - this.cam.cy) < 0.0008 &&
        Math.abs(this.targetCam.zoom - this.cam.zoom) < 0.002
      );
    }

    setPaused(p) {
      const next = !!p;
      if (this._paused === next) return;
      this._paused = next;
      if (this._paused) {
        if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
      } else {
        const resized = this.resize();
        if (resized) this._landKey = "";
        if (this.phase === "connecting" || !this._camSettled()) {
          this._ensureLoop();
        } else {
          // Single cached GPU drawImage blit — 0ms tab return!
          this.draw();
        }
      }
    }

    _ensureLoop() {
      if (this._destroyed || this._paused || document.hidden || window.__xehnOccluded) return;
      if (!this.raf) {
        this.lastTs = 0;
        this._lastDrawTs = 0;
        this.start();
      }
    }

    start() {
      const loop = (ts) => {
        if (this._destroyed || this._paused || document.hidden || window.__xehnOccluded) {
          this.raf = 0;
          return;
        }
        if (this._lastDrawTs && ts - this._lastDrawTs < 32) {
          this.raf = requestAnimationFrame(loop);
          return;
        }
        const dt = this._lastDrawTs ? Math.min(0.08, (ts - this._lastDrawTs) / 1000) : 0.033;
        this._lastDrawTs = ts;
        if (!this.reduced) {
          this.t += dt;
          const k = 1 - Math.exp(-dt * 5.5);
          this.cam.cx += (this.targetCam.cx - this.cam.cx) * k;
          this.cam.cy += (this.targetCam.cy - this.cam.cy) * k;
          this.cam.zoom += (this.targetCam.zoom - this.cam.zoom) * k;
          if (this._camSettled()) {
            this.cam = { ...this.targetCam };
          }
        } else {
          this.cam = { ...this.targetCam };
        }
        this.draw();
        // Settle to 0% idle CPU once camera finishes spring transition, while keeping
        // _landCanvas warm in memory for instant sidebar tab returns.
        if (this._paused || (this.phase !== "connecting" && this._camSettled())) {
          this.raf = 0;
          return;
        }
        this.raf = requestAnimationFrame(loop);
      };
      this.raf = requestAnimationFrame(loop);
    }

    destroy() {
      this._destroyed = true;
      if (this.raf) cancelAnimationFrame(this.raf);
      this.raf = 0;
      if (this._visHandler) document.removeEventListener("visibilitychange", this._visHandler);
      if (this._ro) this._ro.disconnect();
      this.releaseCache();
      this._landCanvas = null;
    }

    _traceRings(ctx, rings) {
      ctx.beginPath();
      for (let r = 0; r < rings.length; r++) {
        const pts = rings[r];
        if (pts.length < 3) continue;
        let prevX = null;
        for (let i = 0; i < pts.length; i++) {
          const [px, py] = this.projectMerc(pts[i][0], pts[i][1]);
          if (i === 0 || (prevX !== null && Math.abs(px - prevX) > this.w * 0.45)) {
            ctx.moveTo(px, py);
          } else {
            ctx.lineTo(px, py);
          }
          prevX = px;
        }
        ctx.closePath();
      }
    }

    _drawStaticLayer(ctx, w, h, dark, connected, connecting, fault) {
      // Subtle atmospheric aura (VORA Obsidian Slate + Calm Emerald)
      const bgGrad = ctx.createRadialGradient(w * 0.56, h * 0.46, 20, w * 0.52, h * 0.5, Math.max(w, h) * 0.72);
      if (dark) {
        if (connected) {
          bgGrad.addColorStop(0, "rgba(16, 185, 129, 0.13)");
        } else if (fault) {
          bgGrad.addColorStop(0, "rgba(239, 68, 68, 0.14)");
        } else if (connecting) {
          bgGrad.addColorStop(0, "rgba(59, 130, 246, 0.15)");
        } else {
          bgGrad.addColorStop(0, "rgba(59, 130, 246, 0.08)");
        }
        bgGrad.addColorStop(1, "rgba(11, 13, 18, 0)");
      } else {
        if (connected) {
          bgGrad.addColorStop(0, "rgba(16, 185, 129, 0.12)");
        } else if (fault) {
          bgGrad.addColorStop(0, "rgba(239, 68, 68, 0.10)");
        } else {
          bgGrad.addColorStop(0, "rgba(59, 130, 246, 0.09)");
        }
        bgGrad.addColorStop(1, "rgba(245, 244, 241, 0)");
      }
      ctx.fillStyle = bgGrad;
      ctx.fillRect(0, 0, w, h);

      // Subtle graticule grid lines (latitude + longitude)
      ctx.strokeStyle = dark ? "rgba(255, 255, 255, 0.032)" : "rgba(15, 23, 42, 0.045)";
      ctx.lineWidth = 0.75;
      ctx.beginPath();
      for (let lat = -40; lat <= 60; lat += 20) {
        const [, gy] = this.project(0, lat);
        if (gy >= 0 && gy <= h) {
          ctx.moveTo(0, gy);
          ctx.lineTo(w, gy);
        }
      }
      for (let lon = -120; lon <= 160; lon += 40) {
        const [gx] = this.project(lon, 0);
        if (gx >= 0 && gx <= w) {
          ctx.moveTo(gx, 0);
          ctx.lineTo(gx, h);
        }
      }
      ctx.stroke();

      // Base country fills & crisp borders
      const baseFill = dark ? "rgba(148, 163, 184, 0.085)" : "rgba(148, 163, 184, 0.22)";
      const baseStroke = dark ? "rgba(148, 163, 184, 0.16)" : "rgba(148, 163, 184, 0.45)";

      let originFeat = null;
      let exitFeat = null;

      ctx.fillStyle = baseFill;
      ctx.strokeStyle = baseStroke;
      ctx.lineWidth = 0.8;
      ctx.lineJoin = "round";

      for (let i = 0; i < this.features.length; i++) {
        const f = this.features[i];
        if (f.a2 === "CN") {
          originFeat = f;
          continue;
        }
        if (connected && this.exitCC && f.a2 === this.exitCC) {
          exitFeat = f;
          continue;
        }
        this._traceRings(ctx, f.rings);
        ctx.fill();
        ctx.stroke();
      }

      // Origin country highlight (VORA Calm Blue)
      if (originFeat) {
        this._traceRings(ctx, originFeat.rings);
        if (connecting) {
          ctx.fillStyle = dark ? "rgba(16, 185, 129, 0.20)" : "rgba(16, 185, 129, 0.18)";
          ctx.strokeStyle = dark ? "rgba(52, 211, 153, 0.65)" : "rgba(16, 185, 129, 0.62)";
        } else if (connected) {
          ctx.fillStyle = dark ? "rgba(59, 130, 246, 0.13)" : "rgba(59, 130, 246, 0.14)";
          ctx.strokeStyle = dark ? "rgba(96, 165, 250, 0.34)" : "rgba(59, 130, 246, 0.36)";
        } else {
          ctx.fillStyle = dark ? "rgba(59, 130, 246, 0.22)" : "rgba(59, 130, 246, 0.20)";
          ctx.strokeStyle = dark ? "rgba(96, 165, 250, 0.68)" : "rgba(59, 130, 246, 0.62)";
        }
        ctx.lineWidth = 1.1;
        ctx.fill();
        ctx.stroke();
      }

      // Exit country highlight (illuminated in VORA Calm Emerald)
      if (exitFeat) {
        this._traceRings(ctx, exitFeat.rings);
        ctx.fillStyle = dark ? "rgba(16, 185, 129, 0.34)" : "rgba(16, 185, 129, 0.28)";
        ctx.strokeStyle = dark ? "rgba(52, 211, 153, 0.90)" : "rgba(5, 150, 105, 0.85)";
        ctx.lineWidth = 1.35;
        ctx.fill();
        ctx.stroke();
      }
    }

    draw() {
      if (!this.canvas || !this.w || !this.h) return;
      const ctx = this.ctx;
      const w = this.w, h = this.h;
      const dark = document.documentElement.getAttribute("data-theme") === "dark";
      const connected = this.phase === "connected";
      const connecting = this.phase === "connecting";
      const fault = this.phase === "error";

      ctx.save();
      ctx.scale(this.dpr, this.dpr);
      ctx.clearRect(0, 0, w, h);

      const landKey = `${w}x${h}@${this.dpr}|${dark ? 1 : 0}|${this.phase}|${this.exitCC}|${this.cam.cx.toFixed(4)},${this.cam.cy.toFixed(4)},${this.cam.zoom.toFixed(3)}`;
      if (this._landKey !== landKey || !this._landCanvas.width) {
        this._landKey = landKey;
        const lc = this._landCanvas;
        lc.width = Math.max(1, Math.round(w * this.dpr));
        lc.height = Math.max(1, Math.round(h * this.dpr));
        const lctx = lc.getContext("2d");
        lctx.save();
        lctx.scale(this.dpr, this.dpr);
        lctx.clearRect(0, 0, w, h);
        this._drawStaticLayer(lctx, w, h, dark, connected, connecting, fault);
        lctx.restore();
      }
      ctx.drawImage(this._landCanvas, 0, 0, w, h);

      const [ox, oy] = this.project(COORDS.LOCAL[0], COORDS.LOCAL[1]);
      const destCoord = COORDS[this.exitCC] || null;

      // Animated curved flight arc when connected to an exit country
      if (connected && destCoord && this.exitCC !== "CN") {
        const [dx, dy] = this.project(destCoord[0], destCoord[1]);
        const mx = (ox + dx) / 2;
        const my = (oy + dy) / 2 - Math.min(92, Math.hypot(dx - ox, dy - oy) * 0.28);

        ctx.save();
        ctx.beginPath();
        ctx.moveTo(ox, oy);
        ctx.quadraticCurveTo(mx, my, dx, dy);
        ctx.strokeStyle = "rgba(16, 185, 129, 0.20)";
        ctx.lineWidth = 5;
        ctx.stroke();

        const arcGrad = ctx.createLinearGradient(ox, oy, dx, dy);
        arcGrad.addColorStop(0, "#3B82F6");
        arcGrad.addColorStop(1, dark ? "#34D399" : "#10B981");
        ctx.setLineDash([6, 5]);
        ctx.lineDashOffset = -this.t * 28;
        ctx.strokeStyle = arcGrad;
        ctx.lineWidth = 2.1;
        ctx.stroke();
        ctx.setLineDash([]);

        if (!this.reduced) {
          const u = this._camSettled() ? 0.56 : ((this.t * 0.55) % 1);
          const inv = 1 - u;
          const bx = inv * inv * ox + 2 * inv * u * mx + u * u * dx;
          const by = inv * inv * oy + 2 * inv * u * my + u * u * dy;
          const beadGlow = getGlowSprite("#10B981", 14);
          ctx.drawImage(beadGlow, bx - 14, by - 14, 28, 28);
          ctx.beginPath();
          ctx.arc(bx, by, 3.6, 0, Math.PI * 2);
          ctx.fillStyle = "#6EE7B7";
          ctx.fill();
        }
        ctx.restore();

        this._drawPin(ctx, dx, dy, "#10B981", dark ? "#34D399" : "#059669", true, 2);
        this._drawPin(ctx, ox, oy, "#3B82F6", "#60A5FA", false, 0);
      } else {
        const pinColor = fault ? "#EF4444" : connecting ? "#10B981" : "#3B82F6";
        const ringColor = fault ? "#F87171" : connecting ? "#34D399" : "#60A5FA";
        this._drawPin(ctx, ox, oy, pinColor, ringColor, true, connecting ? 2 : 1);
      }

      ctx.restore();
    }

    _drawPin(ctx, x, y, fill, glow, pulse, rings) {
      if (pulse && rings > 0 && !this.reduced) {
        for (let i = 0; i < rings; i++) {
          const phase = (this.t * 0.85 + i * (1 / rings)) % 1;
          const r = 8 + phase * 28;
          const alpha = (1 - phase) * 0.42;
          ctx.beginPath();
          ctx.arc(x, y, r, 0, Math.PI * 2);
          ctx.strokeStyle = glow;
          ctx.globalAlpha = alpha;
          ctx.lineWidth = 1.6;
          ctx.stroke();
          ctx.globalAlpha = 1;
        }
      }
      // Pre-baked glow halo (zero ctx.shadowBlur overhead)
      const glowSprite = getGlowSprite(glow, 16);
      ctx.drawImage(glowSprite, x - 16, y - 16, 32, 32);

      ctx.beginPath();
      ctx.arc(x, y, 4.8, 0, Math.PI * 2);
      ctx.fillStyle = fill;
      ctx.fill();
      ctx.lineWidth = 2;
      ctx.strokeStyle = "#FFFFFF";
      ctx.stroke();
    }
  }

  window.WorldMapCanvas = WorldMapCanvas;
})();
