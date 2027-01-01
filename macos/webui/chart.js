/* HiDPI Fritsch-Carlson monotone cubic spline TrafficChart.
   Optimized with ResizeObserver cached bounds so 1Hz telemetry ticks never force layout. */
(function () {
  const LABEL_BAND = 18;

  function trafficScaleCeiling(peak) {
    if (peak <= 1) return 1;
    let mag = 1;
    while (mag * 10 <= peak) mag *= 10;
    for (const step of [1, 2, 5, 10]) {
      if (step * mag >= peak) return step * mag;
    }
    return 10 * mag;
  }

  function trafficScaleLabel(bps) {
    const units = ["B/s", "KB/s", "MB/s", "GB/s"];
    let val = bps;
    let u = 0;
    while (val >= 1000 && u < units.length - 1) {
      val /= 1000;
      u++;
    }
    const text = Math.abs(val - Math.round(val)) < 1e-6 ? val.toFixed(0) : val.toFixed(1);
    return `${text} ${units[u]}`;
  }

  function monotonePath(ctx, points) {
    ctx.moveTo(points[0].x, points[0].y);
    const n = points.length;
    if (n === 2) {
      ctx.lineTo(points[1].x, points[1].y);
      return;
    }
    const secants = [];
    for (let i = 0; i < n - 1; i++) {
      const dx = points[i + 1].x - points[i].x;
      secants.push(dx === 0 ? 0 : (points[i + 1].y - points[i].y) / dx);
    }
    const tangents = new Array(n).fill(0);
    tangents[0] = secants[0];
    tangents[n - 1] = secants[n - 2];
    for (let i = 1; i < n - 1; i++) {
      tangents[i] = secants[i - 1] * secants[i] <= 0 ? 0 : (secants[i - 1] + secants[i]) / 2;
    }
    for (let i = 0; i < n - 1; i++) {
      if (secants[i] === 0) {
        tangents[i] = 0;
        tangents[i + 1] = 0;
        continue;
      }
      const a = tangents[i] / secants[i];
      const b = tangents[i + 1] / secants[i];
      const s = a * a + b * b;
      if (s > 9) {
        const tau = 3 / Math.sqrt(s);
        tangents[i] = tau * a * secants[i];
        tangents[i + 1] = tau * b * secants[i];
      }
    }
    for (let i = 0; i < n - 1; i++) {
      const p0 = points[i];
      const p1 = points[i + 1];
      const h = (p1.x - p0.x) / 3;
      ctx.bezierCurveTo(
        p0.x + h,
        p0.y + tangents[i] * h,
        p1.x - h,
        p1.y - tangents[i + 1] * h,
        p1.x,
        p1.y
      );
    }
  }

  function hexAlpha(color, a) {
    const c = (color || "").trim();
    if (c.startsWith("#")) {
      let h = c.slice(1);
      if (h.length === 3) h = h.split("").map((v) => v + v).join("");
      const n = parseInt(h, 16);
      return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${a})`;
    }
    return c;
  }

  class TrafficChart {
    constructor(canvas) {
      this.canvas = canvas;
      this.ctx = canvas.getContext("2d");
      this.download = [];
      this.upload = [];
      this._themeKey = "";
      this._colors = null;
      this._w = 0;
      this._h = 0;
      this._dpr = 1;
      this._ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => {
        this._measure();
        this.draw();
      }) : null;
      if (this._ro) this._ro.observe(canvas);
      this._measure();
    }

    _measure() {
      if (!this.canvas) return;
      const rect = this.canvas.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      this._w = rect.width;
      this._h = rect.height;
      this._dpr = Math.min(window.devicePixelRatio || 1, 1.5);
      const pw = Math.round(this._w * this._dpr);
      const ph = Math.round(this._h * this._dpr);
      if (this.canvas.width !== pw || this.canvas.height !== ph) {
        this.canvas.width = pw;
        this.canvas.height = ph;
      }
    }

    invalidateTheme() {
      this._themeKey = "";
      this._colors = null;
      this.draw();
    }

    destroy() {
      if (this._ro) {
        this._ro.disconnect();
        this._ro = null;
      }
      this.canvas = null;
    }

    _getColors() {
      const theme = document.documentElement.getAttribute("data-theme") || "auto";
      if (this._colors && this._themeKey === theme) return this._colors;
      const st = getComputedStyle(document.documentElement);
      this._colors = {
        guide: st.getPropertyValue("--chart-guide").trim() || st.getPropertyValue("--hairline").trim() || "#1E2430",
        muted: st.getPropertyValue("--ink-muted").trim() || "#8B95A7",
        bg: st.getPropertyValue("--surface").trim() || "#121620",
        downColor: st.getPropertyValue("--chart-down").trim() || st.getPropertyValue("--success").trim() || "#34D399",
        upColor: st.getPropertyValue("--chart-up").trim() || st.getPropertyValue("--inbound").trim() || "#60A5FA",
      };
      this._themeKey = theme;
      return this._colors;
    }

    update(download, upload) {
      this.download = download || [];
      this.upload = upload || [];
      this.draw();
    }

    draw() {
      const c = this.canvas;
      if (!c || document.hidden || window.__xehnOccluded || c.offsetParent === null) return;
      if (this._w <= 0 || this._h <= 0) {
        this._measure();
        if (this._w <= 0 || this._h <= 0) return;
      }
      const width = this._w;
      const height = this._h;
      const dpr = this._dpr;
      const ctx = this.ctx;
      ctx.save();
      ctx.scale(dpr, dpr);
      ctx.clearRect(0, 0, width, height);

      const { guide, muted, bg, downColor, upColor } = this._getColors();

      const plotTop = LABEL_BAND;
      const plotBottom = height - 2;
      const plotHeight = Math.max(10, plotBottom - plotTop);
      const baselineY = Math.round(plotBottom) + 0.5;
      const topY = Math.round(plotTop) + 0.5;
      const midY = Math.round((plotTop + plotBottom) / 2) + 0.5;

      let peak = 0;
      let hasAny = false;
      for (let i = 0; i < this.download.length; i++) {
        const s = this.download[i];
        if (s !== null && s !== undefined) {
          hasAny = true;
          if (s > peak) peak = s;
        }
      }
      for (let i = 0; i < this.upload.length; i++) {
        const s = this.upload[i];
        if (s !== null && s !== undefined) {
          hasAny = true;
          if (s > peak) peak = s;
        }
      }

      ctx.strokeStyle = guide;
      ctx.lineWidth = 1;

      if (!hasAny) {
        ctx.save();
        ctx.setLineDash([3, 4]);
        ctx.beginPath();
        ctx.moveTo(0, topY);
        ctx.lineTo(width, topY);
        ctx.moveTo(0, midY);
        ctx.lineTo(width, midY);
        ctx.stroke();
        ctx.restore();
        ctx.beginPath();
        ctx.moveTo(0, baselineY);
        ctx.lineTo(width, baselineY);
        ctx.stroke();
        ctx.restore();
        return;
      }

      const scale = trafficScaleCeiling(Math.max(peak, 1));

      // Subtle dashed top & middle guides
      ctx.save();
      ctx.setLineDash([3, 4]);
      ctx.beginPath();
      ctx.moveTo(0, topY);
      ctx.lineTo(width, topY);
      ctx.moveTo(0, midY);
      ctx.lineTo(width, midY);
      ctx.stroke();
      ctx.restore();

      // Solid baseline
      ctx.beginPath();
      ctx.moveTo(0, baselineY);
      ctx.lineTo(width, baselineY);
      ctx.stroke();

      // Scale ceiling readout
      ctx.font = '500 10.5px "IBMPlexMono", monospace';
      ctx.fillStyle = muted;
      ctx.fillText(trafficScaleLabel(scale), 0, Math.max(11, topY - 5));

      this.drawSeries(ctx, width, plotTop, plotBottom, plotHeight, this.download, scale, downColor, bg);
      this.drawSeries(ctx, width, plotTop, plotBottom, plotHeight, this.upload, scale, upColor, bg);

      ctx.restore();
    }

    drawSeries(ctx, width, plotTop, plotBottom, plotHeight, samples, scale, color, bg) {
      if (!samples.length) return;
      const step = samples.length > 1 ? width / (samples.length - 1) : width;
      const segments = [];
      let seg = [];
      for (let i = 0; i < samples.length; i++) {
        const s = samples[i];
        if (s === null || s === undefined) {
          if (seg.length) segments.push(seg);
          seg = [];
          continue;
        }
        const ratio = Math.max(0, Math.min(1, s / scale));
        seg.push({ x: i * step, y: plotBottom - ratio * plotHeight });
      }
      if (seg.length) segments.push(seg);

      const fillGrad = ctx.createLinearGradient(0, plotTop, 0, plotBottom);
      fillGrad.addColorStop(0, hexAlpha(color, 0.22));
      fillGrad.addColorStop(1, hexAlpha(color, 0));

      for (const pts of segments) {
        if (pts.length === 1) {
          ctx.beginPath();
          ctx.arc(pts[0].x, pts[0].y, 2, 0, Math.PI * 2);
          ctx.fillStyle = color;
          ctx.fill();
          continue;
        }
        // Area
        ctx.beginPath();
        monotonePath(ctx, pts);
        ctx.lineTo(pts[pts.length - 1].x, plotBottom);
        ctx.lineTo(pts[0].x, plotBottom);
        ctx.closePath();
        ctx.fillStyle = fillGrad;
        ctx.fill();

        // Stroke
        ctx.beginPath();
        monotonePath(ctx, pts);
        ctx.strokeStyle = color;
        ctx.lineWidth = 2;
        ctx.lineJoin = "round";
        ctx.lineCap = "round";
        ctx.stroke();
      }

      if (samples[samples.length - 1] !== null && samples[samples.length - 1] !== undefined && segments.length) {
        const last = segments[segments.length - 1];
        const pt = last[last.length - 1];
        ctx.beginPath();
        ctx.arc(pt.x, pt.y, 4.5, 0, Math.PI * 2);
        ctx.fillStyle = bg;
        ctx.fill();

        ctx.beginPath();
        ctx.arc(pt.x, pt.y, 2.8, 0, Math.PI * 2);
        ctx.fillStyle = color;
        ctx.fill();
      }
    }
  }

  window.TrafficChart = TrafficChart;
})();
