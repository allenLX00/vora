(function () {
  "use strict";

  const ICONS = {
    home: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>',
    profiles: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/></svg>',
    proxy: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="16" y="16" width="6" height="6" rx="1"/><rect x="2" y="16" width="6" height="6" rx="1"/><rect x="9" y="2" width="6" height="6" rx="1"/><path d="M5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3"/><path d="M12 12V8"/></svg>',
    settings: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><line x1="21" x2="14" y1="4" y2="4"/><line x1="10" x2="3" y1="4" y2="4"/><line x1="21" x2="12" y1="12" y2="12"/><line x1="8" x2="3" y1="12" y2="12"/><line x1="21" x2="16" y1="20" y2="20"/><line x1="12" x2="3" y1="20" y2="20"/><line x1="14" x2="14" y1="2" y2="6"/><line x1="8" x2="8" y1="10" y2="14"/><line x1="16" x2="16" y1="18" y2="22"/></svg>',
    power: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.77.04"/></svg>',
    powerOff: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18.36 6.64A9 9 0 0 1 20.77 15"/><path d="M6.16 6.16a9 9 0 1 0 12.68 12.68"/><path d="M12 2v4"/><path d="m2 2 20 20"/></svg>',
    pin: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 10c0 4.993-5.539 10.193-7.399 11.799a1 1 0 0 1-1.202 0C9.539 20.193 4 14.993 4 10a8 8 0 0 1 16 0"/><circle cx="12" cy="10" r="3"/></svg>',
    user: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><circle cx="12" cy="10" r="3"/><path d="M7 20.662V19a2 2 0 0 1 2-2h6a2 2 0 0 1 2 2v1.662"/></svg>',
    tun: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m15 20 3-3h2a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h2l3 3z"/><path d="M6 8v1"/><path d="M10 8v1"/><path d="M14 8v1"/><path d="M18 8v1"/></svg>',
    sysproxy: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect width="20" height="14" x="2" y="3" rx="2"/><line x1="8" x2="16" y1="21" y2="21"/><line x1="12" x2="12" y1="17" y2="21"/></svg>',
    link: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>',
    chevron: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>',
    arrowDown: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14"/><path d="m19 12-7 7-7-7"/></svg>',
    arrowUp: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12 7-7 7 7"/><path d="M12 19V5"/></svg>',
    activity: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"/></svg>',
    star: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>',
    starFill: '<svg viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.5"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>',
    copy: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/></svg>',
    refresh: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/></svg>',
    plus: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14"/><path d="M12 5v14"/></svg>',
    shield: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/></svg>',
    close: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>',
    logs: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h16M4 12h16M4 18h10"/><circle cx="19" cy="18" r="1.6" fill="currentColor" stroke="none"/></svg>',
    info: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 16v-4M12 8h.01"/></svg>'
  };

  function icon(name, size) {
    const svg = ICONS[name] || "";
    const px = size || 16;
    return `<span style="display:inline-flex;width:${px}px;height:${px}px;align-items:center;justify-content:center;flex-shrink:0">${svg.replace("<svg ", `<svg width="${px}" height="${px}" `)}</span>`;
  }

  function esc(v) {
    return String(v == null ? "" : v)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function formatRate(bps) {
    if (bps == null || !isFinite(bps)) return "—";
    if (bps < 1000) return `${Math.round(bps)} B/s`;
    if (bps < 1e6) return `${(bps / 1000).toFixed(1)} KB/s`;
    if (bps < 1e9) return `${(bps / 1e6).toFixed(2)} MB/s`;
    return `${(bps / 1e9).toFixed(2)} GB/s`;
  }

  function formatBytes(b) {
    if (!b || b <= 0) return "0 B";
    const units = ["B", "KB", "MB", "GB", "TB"];
    let val = b;
    let i = 0;
    while (val >= 1024 && i < units.length - 1) {
      val /= 1024;
      i++;
    }
    return `${val >= 10 || i === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
  }

  function formatDuration(connectedAtMs) {
    if (!connectedAtMs) return "00:00:00";
    const sec = Math.max(0, Math.floor((Date.now() - connectedAtMs) / 1000));
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    const pad = (n) => String(n).padStart(2, "0");
    return `${pad(h)}:${pad(m)}:${pad(s)}`;
  }

  function formatDateTime(timestamp) {
    if (!timestamp || timestamp <= 0) return t("vpngate_never_refreshed");
    try {
      return new Intl.DateTimeFormat(lang() === "en" ? "en-US" : "zh-CN", {
        year: "numeric", month: "2-digit", day: "2-digit",
        hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false
      }).format(new Date(timestamp));
    } catch (_) {
      return new Date(timestamp).toLocaleString();
    }
  }

  function flagEmoji(code) {
    const up = String(code || "").trim().toUpperCase();
    if (!/^[A-Z]{2}$/.test(up)) return "";
    return String.fromCodePoint(...[...up].map((ch) => 0x1f1e6 + ch.charCodeAt(0) - 65));
  }

  function flagBadge(cc) {
    if (!cc || cc.length !== 2) return "";
    const up = cc.toUpperCase();
    if (!/^[A-Z]{2}$/.test(up)) return "";
    const emoji = String.fromCodePoint(...[...up].map((ch) => 0x1f1e6 + ch.charCodeAt(0) - 65));
    return `<span class="flag" title="${esc(up)}" role="img" aria-label="${esc(up)}">${emoji}</span>`;
  }

  const PROTO_OPTIONS = [
    { id: "awg", label: "AWG", mode: "warp" },
    { id: "wg", label: "WG", mode: "warp" },
    { id: "masque", label: "MASQUE", mode: "warp" },
    { id: "masque-h2", label: "MASQUE H2", mode: "warp" },
    { id: "wwarp", label: "WARP in WARP", mode: "warp" },
    { id: "masque-mm", label: "MASQUE MM", mode: "warp" },
    { id: "subscription", label: "Subscription", mode: "subscription" }
  ];

  const app = {
    state: null,
    section: "home", // home | profiles | proxy | settings
    profilesTab: "warp", // warp | subs
    epFilter: "all",
    epSearch: "",
    subFilter: "all",
    subSort: "delay",
    subSearch: "",
    logFilter: "all",
    logSearch: "",
    detailsOpen: false,
    modal: null,
    ring: null,
    chart: null,
    sse: null,
    durationTimer: null,
    structSig: "",
    paneSigs: {},
    nativeSig: "",
    resolvedTheme: "",
    focusChain: false,
    animateNextPage: false,
    deferredRenderRaf: 0
  };

  function postNativeState(extra) {
    try {
      const h = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.xehnBridge;
      if (!h) return;
      if (!extra) {
        const s = app.state;
        const nsig = `${s?.phase || ""}|${s?.settings?.theme || ""}|${s?.settings?.lang || ""}|${s?.session?.exitIP || ""}|${app.resolvedTheme || ""}`;
        if (nsig === app.nativeSig) return;
        app.nativeSig = nsig;
      }
      const s = app.state || {};
      const sess = s.session || {};
      h.postMessage(Object.assign({
        type: "state",
        phase: s.phase || "disconnected",
        exitCountry: sess.exitCountry || "",
        exitIP: sess.exitIP || "",
        theme: resolvedTheme(),
        lang: lang()
      }, extra || {}));
    } catch (_) {}
  }

  function lang() {
    const l = app.state?.settings?.lang;
    return l === "en" ? "en" : "zh";
  }

  function t(key) {
    const dict = (window.XEHN_I18N && window.XEHN_I18N[lang()]) || {};
    return dict[key] !== undefined ? dict[key] : key;
  }

  function resolvedTheme() {
    const pref = app.state?.settings?.theme || "auto";
    if (pref === "dark" || pref === "light") return pref;
    return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }

  function applyTheme() {
    const mode = resolvedTheme();
    app.resolvedTheme = mode;
    document.documentElement.setAttribute("data-theme", mode);
    document.documentElement.lang = lang() === "en" ? "en" : "zh-CN";
    document.querySelectorAll("[data-brand-icon]").forEach((img) => {
      img.src = mode === "dark" ? "./assets/branding/xehn-logo.png" : "./assets/branding/xehn-logo.png";
    });
    if (app.ring) {
      if (app.ring.invalidateTheme) app.ring.invalidateTheme();
      else app.ring.draw();
    }
    if (app.worldMap && app.worldMap.invalidateTheme) app.worldMap.invalidateTheme();
    if (app.chart) {
      if (app.chart.invalidateTheme) app.chart.invalidateTheme();
      else app.chart.draw();
    }
    postNativeState();
  }

  function toast(msg, isErr) {
    const root = document.getElementById("toast-root");
    if (!root) return;
    const el = document.createElement("div");
    el.className = `toast${isErr ? " error" : ""}`;
    el.textContent = msg;
    root.appendChild(el);
    setTimeout(() => {
      el.classList.add("leaving");
      setTimeout(() => el.remove(), 200);
    }, 2600);
  }

  async function api(method, path, body) {
    const opts = {
      method,
      headers: { "X-Requested-With": "xehn-webui" },
      credentials: "same-origin"
    };
    if (body instanceof FormData) {
      opts.body = body;
    } else if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(path, opts);
    if (res.status === 401) {
      toast("Session expired or unauthorized", true);
      throw new Error("Unauthorized");
    }
    const ct = res.headers.get("content-type") || "";
    const data = ct.includes("application/json") ? await res.json() : await res.text();
    if (!res.ok) {
      const msg = (data && data.error) || (typeof data === "string" ? data : res.statusText);
      toast(msg, true);
      throw new Error(msg);
    }
    if (data && data.state) {
      onNewState(data.state);
    }
    return data;
  }

  function copyText(txt) {
    if (!txt) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(txt).then(
        () => toast(`${t("copied")}: ${txt.slice(0, 48)}`),
        () => fallbackCopy(txt)
      );
    } else {
      fallbackCopy(txt);
    }
  }

  function fallbackCopy(txt) {
    const ta = document.createElement("textarea");
    ta.value = txt;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); toast(t("copied")); } catch (_) {}
    ta.remove();
  }

  function settingsScalarSig(set) {
    if (!set) return "";
    return [
      set.theme, set.lang, set.proto, set.connMode, set.activeProxy, set.activeSub,
      set.outerProto, set.innerProto, set.pin, set.captureMode, set.mixedPort,
      set.allowLan ? 1 : 0, set.lanUser, set.lanPass ? 1 : 0, set.proxyMode, set.proxyBuiltin ? 1 : 0,
      (set.domainDirect || []).length, (set.domainProxy || []).length,
      set.vpnGate ? 1 : 0, set.vpnGateRegion, set.vpnGatePin,
      set.psiphon ? 1 : 0, set.psiphonRegion,
      set.proton ? 1 : 0, set.protonRegion, set.protonServerId,
      set.customExit ? 1 : 0, set.customExitUrl || "",
      set.ipFamily, set.autoStart ? 1 : 0, set.autoConnect ? 1 : 0,
      (set.starredEndpoints || []).length, (set.starredNodes || []).length
    ].join("|");
  }

  function structuralSignature(s) {
    if (!s) return "";
    const sess = s.session || {};
    const c = s.core || {};
    const ep = s.endpoints || {};
    const sub = s.subs || {};
    const vg = s.vpngate || {};
    const ps = s.psiphon || {};
    const pr = s.proton || {};
    const upd = s.update || {};
    const pur = s.purity || {};
    return [
      app.section, app.profilesTab, s.phase, s.stage, s.working ? 1 : 0, s.error || "", s.setDirty ? 1 : 0,
      settingsScalarSig(s.settings),
      s.account?.ready ? 1 : 0, s.account?.deviceId || s.account?.id || "", s.account?.plus ? 1 : 0,
      c.ready ? 1 : 0, c.version || "", c.busy ? 1 : 0, c.geoReady ? 1 : 0, c.geoBusy ? 1 : 0,
      upd.busy ? 1 : 0, upd.hasUpdate ? 1 : 0, upd.latest || "", upd.error || "",
      s.control?.verdict || "", s.control?.message || "",
      pur.busy ? 1 : 0, pur.result?.ip || "", pur.result?.riskLabel || "",
      ep.busy ? 1 : 0, (ep.items || []).length, ep.scanAt || 0,
      sub.busy ? 1 : 0, sub.delayBusy ? 1 : 0, (sub.sources || []).length, (sub.nodes || []).length,
      vg.busy ? 1 : 0, vg.probeBusy ? 1 : 0, (vg.countries || []).length, (vg.nodes || []).length, vg.note || "", vg.refreshedAt || 0, vg.source || "",
      ps.ready ? 1 : 0, ps.binaryReady ? 1 : 0, ps.configReady ? 1 : 0, ps.downloadBusy ? 1 : 0, ps.downloadSupported ? 1 : 0, ps.configDownloadSupported ? 1 : 0, ps.note || "", (ps.regions || []).length,
      pr.busy ? 1 : 0, pr.loggedIn ? 1 : 0, pr.isGuest ? 1 : 0, pr.mode || "", (pr.servers || []).length, (pr.regions || []).length, pr.note || "",
      app.epFilter, app.epSearch, app.subFilter, app.subSort, app.subSearch, app.logFilter,
      sess.exitIP || "", sess.exitIPv6 || "", sess.exitCountry || "", sess.exitCountryCode || "", sess.proxyWarn || "", sess.lanIP || "", sess.endpoint || "", sess.exitPurity || ""
    ].join("\x1f");
  }

  function onNewState(next) {
    const previous = app.state;
    const themeChanged = !previous || previous.settings?.theme !== next.settings?.theme || previous.settings?.lang !== next.settings?.lang || app.resolvedTheme !== resolvedTheme();
    app.state = next;
    // Redrawing the animated ring and chart on every 1-second traffic event
    // caused avoidable WebKit work. Theme changes still redraw immediately.
    if (themeChanged) applyTheme();
    const sig = structuralSignature(next);
    const activeEl = document.activeElement;
    const typingInText = activeEl && (activeEl.tagName === "INPUT" || activeEl.tagName === "TEXTAREA" || activeEl.tagName === "SELECT") && !activeEl.closest(".modal-root");
    if (sig !== app.structSig && !typingInText) {
      app.structSig = sig;
      renderAll();
    } else {
      patchLiveDOM();
    }
    postNativeState();
  }

  function ringModeForState(s) {
    if (!s) return "idle";
    switch (s.phase) {
      case "connecting":
      case "disconnecting":
        return "scan";
      case "connected":
        return "steady";
      case "error":
        return "fault";
      default:
        return "idle";
    }
  }

  function patchLiveDOM() {
    const s = app.state;
    if (!s) return;
    const sess = s.session || {};
    if (app.ring) app.ring.setMode(ringModeForState(s));
    if (app.worldMap) app.worldMap.setState(s.phase, sess.exitCountryCode || "");
    if (app.chart) app.chart.update(sess.downHistory || [], sess.upHistory || []);

    const setTxt = (id, txt) => {
      const el = document.getElementById(id);
      if (el) el.textContent = txt;
    };
    const connected = s.phase === "connected";
    const downHist = sess.downHistory || [];
    const upHist = sess.upHistory || [];
    const hasSamples = connected && (downHist.some((v) => v != null) || upHist.some((v) => v != null));
    const emptyEl = document.getElementById("chart-empty-overlay");
    if (emptyEl) emptyEl.hidden = hasSamples;
    setTxt("home-down-rate", connected ? formatRate(sess.downBps) : "0 B/s");
    setTxt("home-up-rate", connected ? formatRate(sess.upBps) : "0 B/s");
    setTxt("home-session-total", formatBytes((sess.downTotal || 0) + (sess.upTotal || 0)));
    setTxt("home-uptime", connected ? formatDuration(s.connectedAt) : "00:00:00");
    const pingEl = document.getElementById("home-ping");
    if (pingEl) {
      const hasPing = connected && sess.exitPingMS > 0;
      pingEl.textContent = hasPing ? `${sess.exitPingMS} ms` : (connected ? (lang() === "en" ? "Probing…" : "检测中…") : "—");
      pingEl.classList.toggle("is-ok", hasPing);
    }
    const mapSubEl = document.getElementById("map-location-sub");
    if (mapSubEl && connected) {
      const baseSub = mapSubEl.dataset.base || "";
      mapSubEl.textContent = sess.exitPingMS > 0 ? `${baseSub} · ${sess.exitPingMS} ms` : baseSub;
    }

    if (app.section === "logs") {
      renderLogsInner();
    }
  }

  function selectSection(sec) {
    if (!sec || app.section === sec) return;
    app.section = sec;
    if (app.deferredRenderRaf) {
      cancelAnimationFrame(app.deferredRenderRaf);
      app.deferredRenderRaf = 0;
    }
    document.querySelectorAll("[data-nav]").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.nav === sec);
    });
    renderAll(true);
    if (sec === "proxy" && app.focusChain) {
      app.focusChain = false;
      setTimeout(() => {
        const el = document.getElementById("chain-exits-anchor");
        if (el) el.scrollIntoView({ behavior: "smooth", block: "start" });
      }, 60);
    }
  }

  function renderNav() {
    const s = app.state;
    const phase = s?.phase || "disconnected";

    const logoSrc = "./assets/branding/xehn-logo.png";
    const items = [
      { id: "home", label: t("nav_home"), icon: "home", key: "1" },
      { id: "profiles", label: t("nav_profiles"), icon: "profiles", key: "2" },
      { id: "proxy", label: t("nav_proxy"), icon: "proxy", key: "3" },
      { id: "settings", label: t("nav_settings"), icon: "settings", key: "4" },
      { id: "logs", label: t("nav_logs"), icon: "logs", key: "5" },
      { id: "about", label: t("nav_about"), icon: "info", key: "6" }
    ];

    const railTone = phase === "connected" ? "success"
      : phase === "connecting" || phase === "disconnecting" ? "caution"
      : phase === "error" ? "danger" : "neutral";
    const railStatusLabel = phase === "connected" ? t("phase_connected")
      : phase === "connecting" ? t("phase_connecting")
      : phase === "disconnecting" ? t("phase_disconnecting")
      : phase === "error" ? t("phase_error")
      : t("phase_disconnected");

    const bindNavButtons = (root) => {
      root.querySelectorAll("[data-nav]").forEach((btn) => {
        btn.addEventListener("pointerdown", (e) => {
          if (e.button === 0) selectSection(btn.dataset.nav);
        });
        btn.addEventListener("click", () => selectSection(btn.dataset.nav));
      });
    };

    const navLang = lang();
    const sidebar = document.getElementById("sidebar");
    if (sidebar) {
      const verTxt = "v" + String(s?.version || "4.6.18").replace(/^v+/i, "");
      if (sidebar.dataset.builtLang !== navLang) {
        sidebar.dataset.builtLang = navLang;
        sidebar.innerHTML = `
          <div class="rail-brand">
            <div class="rail-logo-tile">
              <img class="rail-logo" data-brand-icon src="${logoSrc}" alt="VORA">
            </div>
            <span class="rail-title">${t("app_name")}</span>
          </div>
          <div class="rail-items">
            ${items.map((it) => `
              <button type="button" class="rail-btn${app.section === it.id ? " active" : ""}" data-nav="${it.id}">
                ${icon(it.icon, 17)}
                <span>${esc(it.label)}</span>
              </button>
            `).join("")}
          </div>
          <div class="rail-footer">
            <div class="rail-status tone-${railTone}" id="rail-status-wrap">
              <span class="lamp ${railTone}" id="rail-lamp"></span>
              <span id="rail-status-txt">${esc(railStatusLabel)}</span>
            </div>
            <span class="rail-version" id="rail-ver-txt">${esc(verTxt)}</span>
          </div>
        `;
        bindNavButtons(sidebar);
      } else {
        sidebar.querySelectorAll("[data-nav]").forEach((btn) => {
          btn.classList.toggle("active", btn.dataset.nav === app.section);
        });
        const wrapEl = document.getElementById("rail-status-wrap");
        if (wrapEl) wrapEl.className = `rail-status tone-${railTone}`;
        const lampEl = document.getElementById("rail-lamp");
        if (lampEl) lampEl.className = `lamp ${railTone}`;
        const stEl = document.getElementById("rail-status-txt");
        if (stEl) stEl.textContent = railStatusLabel;
        const verEl = document.getElementById("rail-ver-txt");
        if (verEl) verEl.textContent = verTxt;
      }
    }

    const bottom = document.getElementById("bottom-nav");
    if (bottom) {
      if (bottom.dataset.builtLang !== navLang) {
        bottom.dataset.builtLang = navLang;
        bottom.innerHTML = items.map((it) => `
          <button type="button" class="bottom-btn${app.section === it.id ? " active" : ""}" data-nav="${it.id}">
            ${icon(it.icon, 18)}
            <span>${esc(it.label)}</span>
          </button>
        `).join("");
        bindNavButtons(bottom);
      } else {
        bottom.querySelectorAll("[data-nav]").forEach((btn) => {
          btn.classList.toggle("active", btn.dataset.nav === app.section);
        });
      }
    }
  }

  function paneSignature(sec, s) {
    if (!s) return "";
    const L = lang();
    const T = app.resolvedTheme || "";
    const set = s.settings || {};
    const sess = s.session || {};
    const c = s.core || {};
    if (sec === "home") {
      return [
        L, T, s.phase, s.stage, s.working ? 1 : 0, s.error || "", s.setDirty ? 1 : 0,
        set.proto, set.connMode, set.activeProxy, set.outerProto, set.innerProto,
        set.vpnGate ? 1 : 0, set.vpnGateRegion, set.psiphon ? 1 : 0, set.psiphonRegion,
        set.proton ? 1 : 0, set.protonRegion, set.theme,
        set.customExit ? 1 : 0, set.customExitUrl || "",
        sess.exitIP, sess.exitIPv6, sess.exitCountry, sess.exitCountryCode, sess.exitPurity,
        sess.proxyWarn, sess.lanIP, sess.endpoint
      ].join("|");
    }
    if (sec === "profiles") {
      const ep = s.endpoints || {};
      const sub = s.subs || {};
      const acct = s.account || {};
      return [
        L, T, app.profilesTab, app.epFilter, app.epSearch, app.subFilter, app.subSort, app.subSearch,
        s.phase, set.proto, set.connMode, set.pin, set.activeProxy, set.activeSub,
        (set.starredEndpoints || []).length, (set.starredNodes || []).length,
        acct.ready ? 1 : 0, acct.deviceId || acct.id || "", acct.plus ? 1 : 0,
        ep.busy ? 1 : 0, (ep.items || []).length, ep.scanAt || 0,
        sub.busy ? 1 : 0, sub.delayBusy ? 1 : 0, (sub.sources || []).length, (sub.nodes || []).length
      ].join("|");
    }
    if (sec === "proxy") {
      const vg = s.vpngate || {};
      const ps = s.psiphon || {};
      const pr = s.proton || {};
      return [
        L, T, s.phase, set.proxyMode, (set.domainDirect || []).length, (set.domainProxy || []).length,
        set.vpnGate ? 1 : 0, set.vpnGateRegion, set.vpnGatePin,
        set.psiphon ? 1 : 0, set.psiphonRegion,
        set.proton ? 1 : 0, set.protonRegion, set.protonServerId,
      set.customExit ? 1 : 0, set.customExitUrl || "",
        c.geoReady ? 1 : 0, c.geoBusy ? 1 : 0,
        vg.busy ? 1 : 0, vg.probeBusy ? 1 : 0, (vg.countries || []).length, (vg.nodes || []).length, vg.note || "", vg.refreshedAt || 0,
        ps.ready ? 1 : 0, ps.binaryReady ? 1 : 0, ps.configReady ? 1 : 0, ps.downloadBusy ? 1 : 0, ps.note || "", (ps.regions || []).length,
        pr.busy ? 1 : 0, pr.loggedIn ? 1 : 0, pr.isGuest ? 1 : 0, pr.mode || "", (pr.servers || []).length, (pr.regions || []).length, pr.note || ""
      ].join("|");
    }
    if (sec === "settings") {
      const pur = s.purity || {};
      const upd = s.update || {};
      return [
        L, T, s.phase, settingsScalarSig(set),
        c.ready ? 1 : 0, c.version || "", c.busy ? 1 : 0, c.geoReady ? 1 : 0, c.geoBusy ? 1 : 0,
        upd.busy ? 1 : 0, upd.hasUpdate ? 1 : 0, upd.latest || "", upd.error || "",
        pur.busy ? 1 : 0, pur.result?.ip || "", pur.result?.riskLabel || "",
        s.psiphon?.ready ? 1 : 0, (s.psiphon?.regions || []).length,
        (s.vpngate?.countries || []).length,
        s.proton?.loggedIn ? 1 : 0, (s.proton?.regions || []).length, sess.lanIP || ""
      ].join("|");
    }
    if (sec === "logs") {
      return `${L}|${T}|${app.logFilter}`;
    }
    if (sec === "about") {
      const upd = s.update || {};
      return [
        L, T, s.version, s.platform, s.arch,
        c.ready ? 1 : 0, c.version || "", c.busy ? 1 : 0, c.geoReady ? 1 : 0,
        upd.busy ? 1 : 0, upd.hasUpdate ? 1 : 0, upd.latest || "", upd.error || "",
        set.mixedPort, sess.lanIP || ""
      ].join("|");
    }
    return app.structSig;
  }

  function renderPaneNow(sec, pane, pSig) {
    app.paneSigs[sec] = pSig;
    if (sec === "home") {
      if (app.ring) { app.ring.destroy(); app.ring = null; }
      if (app.worldMap) { app.worldMap.destroy(); app.worldMap = null; }
      if (app.chart && app.chart.destroy) { app.chart.destroy(); }
      app.chart = null;
      renderHome(pane);
    } else if (sec === "profiles") {
      renderProfiles(pane);
    } else if (sec === "proxy") {
      renderProxy(pane);
    } else if (sec === "settings") {
      renderSettings(pane);
    } else if (sec === "logs") {
      renderLogs(pane);
    } else if (sec === "about") {
      renderAbout(pane);
    }
  }

  function renderAll(fromNavClick) {
    renderNav();
    const container = document.getElementById("page-container");
    if (!container) return;
    if (!app.state) {
      container.innerHTML = `<div class="panel panel-pad"><p class="muted">Connecting to VORA service…</p></div>`;
      return;
    }

    const ALL_SECS = ["home", "profiles", "proxy", "settings", "logs", "about"];
    if (!document.getElementById("pane-home")) {
      container.innerHTML = ALL_SECS.map((id) => `<div class="page-pane" id="pane-${id}" hidden></div>`).join("");
      app.paneSigs = {};
    }

    const sec = app.section;
    container.className = (sec === "settings" || sec === "about") ? "page-container narrow" : "page-container";

    // Instant visibility toggle (0ms!) — never destroy DOM or canvases when switching tabs
    for (const id of ALL_SECS) {
      const p = document.getElementById(`pane-${id}`);
      if (p) p.hidden = id !== sec;
    }

    // Pause home canvases when away, resume cleanly (using cached map canvas) when returning
    const onHome = sec === "home";
    if (app.worldMap && app.worldMap.setPaused) app.worldMap.setPaused(!onHome);
    if (app.ring && app.ring.setPaused) app.ring.setPaused(!onHome);

    const pane = document.getElementById(`pane-${sec}`);
    if (!pane) return;
    const pSig = paneSignature(sec, app.state);
    if (app.paneSigs[sec] !== pSig) {
      // If returning via sidebar click to a pane that already has warm DOM, reveal it
      // immediately on frame 0 and reconcile dirty state on the next animation frame.
      if (fromNavClick && pane.childElementCount > 0 && sec !== "home") {
        const targetSec = sec;
        app.deferredRenderRaf = requestAnimationFrame(() => {
          app.deferredRenderRaf = 0;
          if (app.section !== targetSec || !app.state) return;
          const freshSig = paneSignature(targetSec, app.state);
          if (app.paneSigs[targetSec] !== freshSig) {
            renderPaneNow(targetSec, pane, freshSig);
          }
        });
      } else {
        renderPaneNow(sec, pane, pSig);
      }
    } else if (sec === "logs") {
      renderLogsInner();
    } else if (sec === "home") {
      patchLiveDOM();
    }
  }

  /* ======================================================================
   * HOME PAGE (1:1 HomeScreen: Hero + Outputs + Local Proxies + Traffic)
   * ====================================================================== */
  function renderHome(container) {
    const s = app.state;
    const set = s.settings || {};
    const sess = s.session || {};
    const phase = s.phase || "disconnected";
    const connected = phase === "connected";
    const busy = phase === "connecting" || phase === "disconnecting" || s.working;
    const isSub = set.connMode === "subscription";

    const chainNames = [];
    if (set.vpnGate) chainNames.push(`OpenVPN${set.vpnGateRegion ? ` (${set.vpnGateRegion})` : ""}`);
    if (set.psiphon) chainNames.push(`Psiphon${set.psiphonRegion ? ` (${set.psiphonRegion})` : ""}`);
    if (set.proton) chainNames.push(`Proton VPN${set.protonRegion ? ` (${set.protonRegion})` : ""}`);
    if (set.customExit) chainNames.push(set.customExitUrl ? `${t("custom_exit")} (${set.customExitUrl.replace(/:\/\/[^@]+@/, "://")})` : t("custom_exit"));
    const protoName = isSub
      ? (set.activeProxy || (lang() === "en" ? "Subscription" : "订阅节点"))
      : ((PROTO_OPTIONS.find((p) => p.id === (set.proto || "awg")) || { label: "WireGuard" }).label);
    const chainSummary = chainNames.length ? `${protoName} · ${chainNames.join(" · ")}` : `${protoName} · ${t("hint_direct")}`;

    let statusText = t("phase_disconnected");
    let heroTone = "idle";
    if (phase === "connecting") {
      statusText = s.stageLabel || t("hero_connecting");
      heroTone = "busy";
    } else if (phase === "disconnecting") {
      statusText = t("hero_disconnecting");
      heroTone = "busy";
    } else if (phase === "error") {
      statusText = t("hero_error");
      heroTone = "error";
    } else if (connected && sess.proxyWarn && set.captureMode !== "tun") {
      statusText = t("hero_proxy_warn");
      heroTone = "caution";
    } else if (connected) {
      statusText = t("phase_connected");
      heroTone = "connected";
    }

    const downHist = sess.downHistory || [];
    const upHist = sess.upHistory || [];
    const hasSamples = connected && (downHist.some((v) => v != null) || upHist.some((v) => v != null));

    const themeMode = set.theme || "auto";
    const themeLabel = themeMode === "dark" ? t("theme_dark") : themeMode === "light" ? t("theme_light") : t("theme_system");
    const langLabel = lang() === "en" ? "EN" : "中文";

    const displayIP = connected ? (sess.exitIP || "—") : (sess.lanIP || "127.0.0.1");
    const ipLabel = connected ? t("exit_ip") : t("local_ip");
    const pingText = connected
      ? (sess.exitPingMS > 0 ? `${sess.exitPingMS} ms` : t("detecting"))
      : "—";

    const mapTitle = connected
      ? (sess.exitCountry || t("exit_unknown"))
      : (lang() === "en" ? "Local Network" : "本地网络");
    const mapSub = `${protoName}${chainNames.length ? ` · ${chainNames[0]}` : (lang() === "en" ? " · Auto" : " 自动优选")}${connected && sess.exitPingMS > 0 ? ` · ${sess.exitPingMS} ms` : ""}`;

    const isWWarp = !isSub && set.proto === "wwarp";

    const banners = [];
    if (s.control && s.control.verdict === "stop") {
      banners.push(`<div class="banner danger"><div><div class="banner-title">Control Policy Notice</div><div class="banner-msg">${esc(s.control.message || "Service restricted by control policy.")}</div></div></div>`);
    }
    if (s.error) {
      banners.push(`
        <div class="banner danger">
          <div>
            <div class="banner-title">${t("phase_error")}</div>
            <div class="banner-msg">${esc(s.error)}</div>
          </div>
          <button type="button" class="btn sm" id="banner-fix-tun">${t("fix_tun")}</button>
        </div>
      `);
    }
    if (sess.proxyWarn && set.captureMode !== "tun") {
      banners.push(`
        <div class="banner danger">
          <div>
            <div class="banner-title">${t("sysproxy_title")}</div>
            <div class="banner-msg">${esc(sess.proxyWarn)}</div>
          </div>
          <button type="button" class="btn sm" id="btn-retry-sysproxy">${t("sysproxy_reapply")}</button>
        </div>
      `);
    }
    if (s.setDirty && (connected || phase === "connecting")) {
      banners.push(`
        <div class="banner brand">
          <div>
            <div class="banner-title">${t("apply_reconnect")}</div>
          </div>
          <button type="button" class="btn primary sm" id="banner-reconnect">${t("reconnect")}</button>
        </div>
      `);
    }

    container.innerHTML = `
      <div class="map-home tone-${heroTone}">
        ${banners.length ? `<div class="map-banners">${banners.join("")}</div>` : ""}

        <!-- Hero Cartographic World Map Card -->
        <section class="panel map-stage-card">
          <canvas id="worldmap-canvas" class="worldmap-canvas"></canvas>

          <div class="map-overlay-top">
            <div class="map-location-card">
              <div class="map-location-flag">
                ${connected && sess.exitCountryCode ? flagBadge(sess.exitCountryCode) : `<span class="lamp ${heroTone}"></span>`}
              </div>
              <div class="map-location-body">
                <div class="map-location-title">
                  <span>${esc(mapTitle)}</span>
                  ${connected && sess.exitPurity ? `<span class="badge brand">${esc(sess.exitPurity)}</span>` : ""}
                </div>
                <button type="button" class="map-location-sub" id="dock-chain-btn" title="${t("chain_title")}">
                  <span id="map-location-sub" data-base="${esc(chainSummary)}">${esc(mapSub)}</span>
                </button>
              </div>
            </div>

            <div class="map-overlay-actions">
              <button type="button" class="win-top-pill is-primary" id="home-theme-btn" title="${t("theme")}"><span>${esc(themeLabel)}</span></button>
              <button type="button" class="win-top-pill" id="home-lang-btn" title="${t("language")}"><span>${esc(langLabel)}</span></button>
            </div>
          </div>

          ${isWWarp ? `
            <div class="map-wwarp-float">
              <label class="win-wwarp-chip">
                <span>${t("outer_proto")}</span>
                <select id="home-outer-proto">
                  ${["wg", "awg", "masque", "masque-h2"].map((p) => `<option value="${p}" ${set.outerProto === p ? "selected" : ""}>${p.toUpperCase()}</option>`).join("")}
                </select>
              </label>
              <label class="win-wwarp-chip">
                <span>${t("inner_proto")}</span>
                <select id="home-inner-proto">
                  ${["wg", "awg", "masque", "masque-h2"].map((p) => `<option value="${p}" ${set.innerProto === p ? "selected" : ""}>${p.toUpperCase()}</option>`).join("")}
                </select>
              </label>
            </div>
          ` : ""}
        </section>

        <!-- Bottom 2-Column Bento Command & Telemetry Deck -->
        <div class="bento-dock">
          <!-- Left: Orbital Connection Ring + Protocol Selector -->
          <section class="panel dock-control-card">
            <div class="ring-wrap">
              <canvas id="ring-canvas" class="ring-canvas"></canvas>
              <button type="button" id="btn-power" class="power-btn${connected || phase === "disconnecting" ? " engaged" : ""}${phase === "error" ? " is-error" : ""}">
                ${busy ? `<span class="spinner"></span>` : icon(connected || phase === "disconnecting" ? "powerOff" : "power", 22)}
                <span>${esc(
                  busy && phase === "connecting" ? (lang() === "en" ? "Cancel" : "取消")
                  : connected || phase === "disconnecting" ? t("action_disconnect")
                  : phase === "error" ? t("action_retry")
                  : t("action_connect")
                )}</span>
              </button>
            </div>
            ${phase === "error" && s.lastError ? `<div class="dock-error-line" title="${esc(s.lastError)}">${esc(s.lastError)}</div>` : ""}
            <div class="dock-proto-bar">
              <span class="dock-proto-lbl">${t("protocol")}</span>
              <select id="home-proto-select" class="dock-proto-select" aria-label="${t("protocol")}">
                ${PROTO_OPTIONS.filter((p) => p.mode === "warp").map((p) =>
                  `<option value="warp:${p.id}"${!isSub && (set.proto || "awg") === p.id ? " selected" : ""}>${esc(p.label)}</option>`
                ).join("")}
                <option value="sub"${isSub ? " selected" : ""}>${esc(lang() === "en" ? "Subscription" : "订阅节点")}${isSub && set.activeProxy ? ` · ${esc(set.activeProxy)}` : ""}</option>
              </select>
            </div>
          </section>

          <!-- Right: 4 Metric Cards + Wide Live Traffic Card -->
          <div class="dock-right-col">
            <div class="telemetry-grid">
              <div class="metric-card">
                <span class="metric-label">${esc(ipLabel)}</span>
                <div class="metric-val-row">
                  <span class="metric-val mono" title="${esc(displayIP)}">${esc(displayIP)}</span>
                  ${displayIP && displayIP !== "—" ? `<button type="button" class="btn ghost sm win-copy-btn" data-copy="${esc(displayIP)}" title="${t("copy")}">${icon("copy", 14)}</button>` : ""}
                </div>
              </div>

              <div class="metric-card">
                <span class="metric-label">${lang() === "en" ? "Latency" : "节点延迟"}</span>
                <span class="metric-val mono${connected && sess.exitPingMS > 0 ? " is-ok" : ""}" id="home-ping">${esc(pingText)}</span>
              </div>

              <div class="metric-card">
                <span class="metric-label">${lang() === "en" ? "Duration" : "已连接时长"}</span>
                <span class="metric-val mono" id="home-uptime">${connected ? esc(formatDuration(s.connectedAt)) : "00:00:00"}</span>
              </div>

              <div class="metric-card">
                <span class="metric-label">${t("session_total")}</span>
                <span class="metric-val mono" id="home-session-total">${formatBytes((sess.downTotal || 0) + (sess.upTotal || 0))}</span>
              </div>
            </div>

            <section class="panel traffic-card">
              <div class="traffic-head">
                <span class="traffic-title">${t("live_traffic")}</span>
                <div class="map-dock-speeds mono">
                  <span class="dock-spd down">↓ <span id="home-down-rate">${connected ? formatRate(sess.downBps) : "0 B/s"}</span></span>
                  <span class="dock-spd up">↑ <span id="home-up-rate">${connected ? formatRate(sess.upBps) : "0 B/s"}</span></span>
                </div>
              </div>
              <div class="chart-box">
                <canvas id="chart-canvas" class="chart-canvas"></canvas>
                <div class="chart-empty-overlay" id="chart-empty-overlay"${hasSamples ? " hidden" : ""}>${icon("activity", 14)}<span>${t("traffic_idle")}</span></div>
              </div>
            </section>
          </div>
        </div>
      </div>
    `;

    // Bind 4.3.0 orbital connection ring, animated world map & traffic chart
    const ringEl = document.getElementById("ring-canvas");
    if (ringEl && window.ConnectionRing) {
      app.ring = new window.ConnectionRing(ringEl);
      app.ring.setMode(ringModeForState(s));
    }
    document.getElementById("btn-power")?.addEventListener("click", () => {
      if (busy && phase === "connecting") api("POST", "/api/disconnect");
      else if (connected || phase === "disconnecting") api("POST", "/api/disconnect");
      else api("POST", "/api/connect");
    });
    document.getElementById("home-proto-select")?.addEventListener("change", (e) => {
      const val = e.target.value;
      if (val === "sub") {
        api("PUT", "/api/settings", { connMode: "subscription" });
      } else if (val.startsWith("warp:")) {
        api("PUT", "/api/settings", { connMode: "warp", proto: val.slice(5) });
      }
    });
    const mapEl = document.getElementById("worldmap-canvas");
    if (mapEl && window.WorldMapCanvas) {
      app.worldMap = new window.WorldMapCanvas(mapEl);
      app.worldMap.setState(phase, sess.exitCountryCode || "");
    }
    const chartEl = document.getElementById("chart-canvas");
    if (chartEl) {
      app.chart = new window.TrafficChart(chartEl);
      app.chart.update(downHist, upHist);
    }

    // Bind Home events
    document.getElementById("home-theme-btn")?.addEventListener("click", () => {
      const order = ["light", "dark", "auto"];
      const nextTheme = order[(order.indexOf(themeMode) + 1) % order.length];
      api("PUT", "/api/settings", { theme: nextTheme });
    });
    document.getElementById("home-lang-btn")?.addEventListener("click", () => {
      api("PUT", "/api/settings", { lang: lang() === "en" ? "zh" : "en" });
    });
    document.getElementById("banner-fix-tun")?.addEventListener("click", () => api("POST", "/api/fix-tun"));
    document.getElementById("banner-reconnect")?.addEventListener("click", () => api("POST", "/api/reconnect"));
    document.getElementById("btn-retry-sysproxy")?.addEventListener("click", () => api("POST", "/api/retry-proxy"));
    document.getElementById("dock-chain-btn")?.addEventListener("click", () => {
      app.focusChain = true;
      selectSection("proxy");
    });
    document.getElementById("home-outer-proto")?.addEventListener("change", (e) => api("PUT", "/api/settings", { outerProto: e.target.value }));
    document.getElementById("home-inner-proto")?.addEventListener("change", (e) => api("PUT", "/api/settings", { innerProto: e.target.value }));

    container.querySelectorAll("[data-copy]").forEach((btn) => {
      btn.addEventListener("click", () => copyText(btn.dataset.copy));
    });
  }

  /* ======================================================================
   * PROFILES PAGE (WARP Account + Endpoints + Clash Subscriptions & Nodes)
   * ====================================================================== */
  function renderProfiles(container) {
    const s = app.state;
    const set = s.settings || {};
    const acct = s.account || {};
    const epState = s.endpoints || {};
    const subState = s.subs || {};

    const subTabs = `
      <div class="segmented">
        <button type="button" class="seg-btn${app.profilesTab === "warp" ? " active" : ""}" data-ptab="warp">${t("tab_warp")}</button>
        <button type="button" class="seg-btn${app.profilesTab === "subs" ? " active" : ""}" data-ptab="subs">${t("tab_subs")} (${(subState.nodes || []).length})</button>
      </div>
    `;

    let bodyHTML = "";
    if (app.profilesTab === "warp") {
      const starredSet = new Set(set.starredEndpoints || []);
      const q = app.epSearch.trim().toLowerCase();
      const items = (epState.items || []).filter((it) => {
        if (app.epFilter === "starred" && !starredSet.has(it.endpoint)) return false;
        if (q && !`${it.endpoint} ${it.colo || ""} ${it.country || ""}`.toLowerCase().includes(q)) return false;
        return true;
      });

      bodyHTML = `
        <section class="panel panel-pad">
          <div class="panel-header">
            <h2 class="panel-title">${t("warp_account")}</h2>
            <button type="button" class="btn primary sm" id="btn-reg-account">${acct.ready ? t("re_register") : t("reg_account")}</button>
          </div>
          <div class="field-grid">
            <div class="detail-kv"><span class="muted">${t("device_id")}:</span> <span class="mono">${esc(acct.deviceId || acct.id || "—")}</span></div>
            <div class="detail-kv"><span class="muted">${t("account_type")}:</span> <span class="badge ${acct.plus ? "brand" : ""}">${acct.plus ? "WARP+" : (acct.ready ? "Free / MASQUE" : "Not Registered")}</span></div>
          </div>
          <div style="margin-top:14px;display:flex;flex-wrap:wrap;gap:8px;align-items:center">
            <span class="field-label">${t("protocol")}:</span>
            ${["awg", "wg", "masque", "masque-h2", "wwarp", "masque-mm"].map((p) => `
              <button type="button" class="chip${(set.proto || "awg") === p ? " active" : ""}" data-set-proto="${p}">${p.toUpperCase()}</button>
            `).join("")}
          </div>
          ${(set.proto === "wwarp") ? `
            <div class="field-grid" style="margin-top:12px">
              <div class="field">
                <label class="field-label">${t("outer_proto")}</label>
                <select class="select" id="sel-outer-proto">
                  ${["wg", "awg", "masque", "masque-h2"].map((p) => `<option value="${p}" ${set.outerProto === p ? "selected" : ""}>${p.toUpperCase()}</option>`).join("")}
                </select>
              </div>
              <div class="field">
                <label class="field-label">${t("inner_proto")}</label>
                <select class="select" id="sel-inner-proto">
                  ${["wg", "awg", "masque", "masque-h2"].map((p) => `<option value="${p}" ${set.innerProto === p ? "selected" : ""}>${p.toUpperCase()}</option>`).join("")}
                </select>
              </div>
            </div>
          ` : ""}
        </section>

        <section class="panel panel-pad">
          <div class="panel-header">
            <h2 class="panel-title" id="ep-count-title">${t("endpoint")} (${items.length})</h2>
            <div class="list-toolbar">
              <button type="button" class="chip${app.epFilter === "all" ? " active" : ""}" data-ep-filter="all">${t("all")}</button>
              <button type="button" class="chip${app.epFilter === "starred" ? " active" : ""}" data-ep-filter="starred">${t("starred")}</button>
              <button type="button" class="btn primary sm" id="btn-scan-ep" ${epState.busy ? "disabled" : ""}>
                ${icon("refresh", 14)}
                <span>${epState.busy ? t("scanning") : t("scan_endpoints")}</span>
              </button>
            </div>
          </div>
          <div style="margin-bottom:10px">
            <input type="search" class="input" id="ep-search-in" placeholder="${t("search")}" value="${esc(app.epSearch)}">
          </div>
          <div class="scroll-list" id="ep-list-body">
            ${items.length === 0 ? `<div style="padding:20px" class="muted">${t("no_endpoints")}</div>` : items.map((it) => {
              const pinned = set.pin === it.endpoint;
              const starred = starredSet.has(it.endpoint);
              const ping = it.tunPingMS > 0 ? `${it.tunPingMS} ms` : (it.epPingMS > 0 ? `${it.epPingMS} ms` : "—");
              return `
                <div class="list-item${pinned ? " selected" : ""}" data-pin-ep="${esc(it.endpoint)}">
                  <div class="list-item-main">
                    <div class="list-item-title mono">${esc(it.endpoint)}</div>
                    <div class="list-item-meta">
                      ${it.country ? flagBadge(it.country) : ""}
                      ${it.colo ? `<span>${esc(it.colo)}</span>` : ""}
                      <span class="badge ${it.tunPingMS > 0 || it.epPingMS > 0 ? "success" : ""}">${ping}</span>
                      ${it.loss > 0 ? `<span class="badge caution">Loss ${(it.loss * 100).toFixed(0)}%</span>` : ""}
                    </div>
                  </div>
                  <div style="display:flex;align-items:center;gap:6px">
                    <button type="button" class="star-btn${starred ? " starred" : ""}" data-star-ep="${esc(it.endpoint)}">${icon(starred ? "starFill" : "star", 16)}</button>
                    <button type="button" class="btn sm${pinned ? " primary" : ""}" data-pin-ep="${esc(it.endpoint)}">${pinned ? t("pinned") : t("pin_endpoint")}</button>
                  </div>
                </div>
              `;
            }).join("")}
          </div>
        </section>
      `;
    } else {
      const starredNodes = new Set(set.starredNodes || []);
      const q = app.subSearch.trim().toLowerCase();
      let nodes = (subState.nodes || []).filter((n) => {
        if (set.activeSub && n.subId !== set.activeSub) return false;
        if (app.subFilter === "working" && !(n.delayMs > 0)) return false;
        if (app.subFilter === "starred" && !starredNodes.has(n.name)) return false;
        if (q && !`${n.name} ${n.type} ${n.cc || ""}`.toLowerCase().includes(q)) return false;
        return true;
      });
      if (app.subSort === "name") {
        nodes.sort((a, b) => a.name.localeCompare(b.name));
      } else {
        const rank = (x) => x.delayMs > 0 ? 0 : x.delayErr ? 2 : 1;
        nodes.sort((a, b) => rank(a) - rank(b) || (rank(a) === 0 ? a.delayMs - b.delayMs : 0) || a.name.localeCompare(b.name));
      }

      bodyHTML = `
        <section class="panel panel-pad">
          <div class="panel-header">
            <h2 class="panel-title" id="sub-count-title">${t("tab_subs")} (${nodes.length})</h2>
            <div class="list-toolbar">
              <button type="button" class="btn primary sm" id="btn-open-import">${icon("plus", 14)}<span>${t("import_sub")}</span></button>
              <button type="button" class="btn sm" id="btn-refresh-subs" ${subState.busy ? "disabled" : ""}>${icon("refresh", 14)}<span>${t("refresh")}</span></button>
              <button type="button" class="btn sm" id="btn-delay-test" ${subState.delayBusy ? "disabled" : ""}>${t("delay_test")}</button>
              <button type="button" class="btn sm" id="btn-auto-select">${t("auto_select")}</button>
              <button type="button" class="btn sm" id="btn-manage-subs">${t("manage_subs")} (${(subState.sources || []).length})</button>
            </div>
          </div>

          <div class="list-toolbar" style="margin-bottom:10px">
            <select class="select" id="sel-sub-source" style="width:auto;min-width:160px">
              <option value="">${t("all_subs")}</option>
              ${(subState.sources || []).map((src) => `<option value="${esc(src.id)}" ${set.activeSub === src.id ? "selected" : ""}>${esc(src.name)} (${src.count || 0})</option>`).join("")}
            </select>
            <input type="search" class="input" id="sub-search-in" style="flex:1;min-width:140px" placeholder="${t("search")}" value="${esc(app.subSearch)}">
            ${["all", "working", "starred"].map((f) => `<button type="button" class="chip${app.subFilter === f ? " active" : ""}" data-sub-filter="${f}">${t(f)}</button>`).join("")}
            <button type="button" class="chip${app.subSort === "delay" ? " active" : ""}" data-sub-sort="delay">${t("sort_delay")}</button>
            <button type="button" class="chip${app.subSort === "name" ? " active" : ""}" data-sub-sort="name">${t("sort_name")}</button>
          </div>

          <div class="scroll-list" id="sub-list-body">
            ${nodes.length === 0 ? `<div style="padding:20px" class="muted">${t("no_nodes")}</div>` : nodes.map((n) => {
              const active = set.activeProxy === n.name && set.connMode === "subscription";
              const starred = starredNodes.has(n.name);
              const dBadge = n.delayMs > 0
                ? `<span class="badge ${n.delayMs < 250 ? "success" : "caution"}">${n.delayMs} ms</span>`
                : n.delayErr ? `<span class="badge danger">Timeout</span>` : `<span class="badge">—</span>`;
              return `
                <div class="list-item${active ? " selected" : ""}" data-pick-node="${esc(n.name)}">
                  <div class="list-item-main">
                    <div class="list-item-title">${esc(n.name)}</div>
                    <div class="list-item-meta">
                      <span class="badge">${esc((n.type || "proxy").toUpperCase())}</span>
                      ${n.cc ? flagBadge(n.cc) : ""}
                      ${dBadge}
                    </div>
                  </div>
                  <div style="display:flex;align-items:center;gap:6px">
                    <button type="button" class="star-btn${starred ? " starred" : ""}" data-star-node="${esc(n.name)}">${icon(starred ? "starFill" : "star", 16)}</button>
                    <button type="button" class="btn sm${active ? " primary" : ""}" data-pick-node="${esc(n.name)}">${active ? t("selected") : t("select")}</button>
                  </div>
                </div>
              `;
            }).join("")}
          </div>
        </section>
      `;
    }

    container.innerHTML = `
      <div class="page-head">
        <div>
          <h1 class="page-title">${t("profiles")}</h1>
          <p class="page-subtitle">${t("profiles_sub")}</p>
        </div>
        <div class="head-actions">${subTabs}</div>
      </div>
      ${bodyHTML}
    `;

    container.querySelectorAll("[data-ptab]").forEach((b) => b.addEventListener("click", () => {
      if (app.profilesTab !== b.dataset.ptab) {
        app.animateNextPage = true;
      }
      app.profilesTab = b.dataset.ptab;
      app.structSig = "";
      renderAll();
    }));
    document.getElementById("btn-reg-account")?.addEventListener("click", () => api("POST", "/api/account/register"));
    container.querySelectorAll("[data-set-proto]").forEach((b) => b.addEventListener("click", () => {
      api("PUT", "/api/settings", { connMode: "warp", proto: b.dataset.setProto });
    }));
    document.getElementById("sel-outer-proto")?.addEventListener("change", (e) => api("PUT", "/api/settings", { outerProto: e.target.value }));
    document.getElementById("sel-inner-proto")?.addEventListener("change", (e) => api("PUT", "/api/settings", { innerProto: e.target.value }));

    container.querySelectorAll("[data-ep-filter]").forEach((b) => b.addEventListener("click", () => {
      app.epFilter = b.dataset.epFilter;
      app.structSig = "";
      renderAll();
    }));
    const epListEl = document.getElementById("ep-list-body");
    const bindEpList = (root) => {
      if (!root) return;
      root.querySelectorAll("[data-star-ep]").forEach((b) => b.addEventListener("click", (e) => {
        e.stopPropagation();
        api("POST", "/api/endpoints/star", { endpoint: b.dataset.starEp });
      }));
      root.querySelectorAll("[data-pin-ep]").forEach((b) => b.addEventListener("click", (e) => {
        e.stopPropagation();
        const ep = b.dataset.pinEp;
        api("POST", "/api/endpoints/pin", { endpoint: set.pin === ep ? "" : ep });
      }));
    };
    bindEpList(epListEl);
    document.getElementById("ep-search-in")?.addEventListener("input", (e) => {
      app.epSearch = e.target.value;
      app.paneSigs.profiles = paneSignature("profiles", app.state);
      app.structSig = structuralSignature(app.state);
      const list = document.getElementById("ep-list-body");
      if (!list) return;
      const starredSet = new Set(set.starredEndpoints || []);
      const q = app.epSearch.trim().toLowerCase();
      const filtered = (epState.items || []).filter((it) => {
        if (app.epFilter === "starred" && !starredSet.has(it.endpoint)) return false;
        if (q && !`${it.endpoint} ${it.colo || ""} ${it.country || ""}`.toLowerCase().includes(q)) return false;
        return true;
      });
      const titleEl = document.getElementById("ep-count-title");
      if (titleEl) titleEl.textContent = `${t("endpoint")} (${filtered.length})`;
      list.innerHTML = filtered.length === 0 ? `<div style="padding:20px" class="muted">${t("no_endpoints")}</div>` : filtered.map((it) => {
        const pinned = set.pin === it.endpoint;
        const starred = starredSet.has(it.endpoint);
        const ping = it.tunPingMS > 0 ? `${it.tunPingMS} ms` : (it.epPingMS > 0 ? `${it.epPingMS} ms` : "—");
        return `
          <div class="list-item${pinned ? " selected" : ""}" data-pin-ep="${esc(it.endpoint)}">
            <div class="list-item-main">
              <div class="list-item-title mono">${esc(it.endpoint)}</div>
              <div class="list-item-meta">
                ${it.country ? flagBadge(it.country) : ""}
                ${it.colo ? `<span>${esc(it.colo)}</span>` : ""}
                <span class="badge ${it.tunPingMS > 0 || it.epPingMS > 0 ? "success" : ""}">${ping}</span>
                ${it.loss > 0 ? `<span class="badge caution">Loss ${(it.loss * 100).toFixed(0)}%</span>` : ""}
              </div>
            </div>
            <div style="display:flex;align-items:center;gap:6px">
              <button type="button" class="star-btn${starred ? " starred" : ""}" data-star-ep="${esc(it.endpoint)}">${icon(starred ? "starFill" : "star", 16)}</button>
              <button type="button" class="btn sm${pinned ? " primary" : ""}" data-pin-ep="${esc(it.endpoint)}">${pinned ? t("pinned") : t("pin_endpoint")}</button>
            </div>
          </div>
        `;
      }).join("");
      bindEpList(list);
    });
    document.getElementById("btn-scan-ep")?.addEventListener("click", () => api("POST", "/api/endpoints/scan"));

    const subListEl = document.getElementById("sub-list-body");
    const bindSubList = (root) => {
      if (!root) return;
      root.querySelectorAll("[data-star-node]").forEach((b) => b.addEventListener("click", (e) => {
        e.stopPropagation();
        api("POST", "/api/subs/star", { name: b.dataset.starNode });
      }));
      root.querySelectorAll("[data-pick-node]").forEach((b) => b.addEventListener("click", (e) => {
        e.stopPropagation();
        api("POST", "/api/subs/select", { name: b.dataset.pickNode });
      }));
    };
    bindSubList(subListEl);
    document.getElementById("btn-open-import")?.addEventListener("click", () => openImportModal());
    document.getElementById("btn-refresh-subs")?.addEventListener("click", () => api("POST", "/api/subs/refresh", { id: set.activeSub || "" }));
    document.getElementById("btn-delay-test")?.addEventListener("click", () => api("POST", "/api/subs/delay-test"));
    document.getElementById("btn-auto-select")?.addEventListener("click", () => api("POST", "/api/subs/auto-select"));
    document.getElementById("btn-manage-subs")?.addEventListener("click", () => openManageSubsModal());
    document.getElementById("sel-sub-source")?.addEventListener("change", (e) => api("PUT", "/api/settings", { activeSub: e.target.value }));
    document.getElementById("sub-search-in")?.addEventListener("input", (e) => {
      app.subSearch = e.target.value;
      app.paneSigs.profiles = paneSignature("profiles", app.state);
      app.structSig = structuralSignature(app.state);
      const list = document.getElementById("sub-list-body");
      if (!list) return;
      const starredNodes = new Set(set.starredNodes || []);
      const q = app.subSearch.trim().toLowerCase();
      const filtered = (subState.nodes || []).filter((n) => {
        if (set.activeSub && n.subId !== set.activeSub) return false;
        if (app.subFilter === "working" && !(n.delayMs > 0)) return false;
        if (app.subFilter === "starred" && !starredNodes.has(n.name)) return false;
        if (q && !`${n.name} ${n.type} ${n.cc || ""}`.toLowerCase().includes(q)) return false;
        return true;
      });
      if (app.subSort === "name") {
        filtered.sort((a, b) => a.name.localeCompare(b.name));
      } else {
        const rank = (x) => x.delayMs > 0 ? 0 : x.delayErr ? 2 : 1;
        filtered.sort((a, b) => rank(a) - rank(b) || (rank(a) === 0 ? a.delayMs - b.delayMs : 0) || a.name.localeCompare(b.name));
      }
      const titleEl = document.getElementById("sub-count-title");
      if (titleEl) titleEl.textContent = `${t("tab_subs")} (${filtered.length})`;
      list.innerHTML = filtered.length === 0 ? `<div style="padding:20px" class="muted">${t("no_nodes")}</div>` : filtered.map((n) => {
        const active = set.activeProxy === n.name && set.connMode === "subscription";
        const starred = starredNodes.has(n.name);
        const dBadge = n.delayMs > 0
          ? `<span class="badge ${n.delayMs < 250 ? "success" : "caution"}">${n.delayMs} ms</span>`
          : n.delayErr ? `<span class="badge danger">Timeout</span>` : `<span class="badge">—</span>`;
        return `
          <div class="list-item${active ? " selected" : ""}" data-pick-node="${esc(n.name)}">
            <div class="list-item-main">
              <div class="list-item-title">${esc(n.name)}</div>
              <div class="list-item-meta">
                <span class="badge">${esc((n.type || "proxy").toUpperCase())}</span>
                ${n.cc ? flagBadge(n.cc) : ""}
                ${dBadge}
              </div>
            </div>
            <div style="display:flex;align-items:center;gap:6px">
              <button type="button" class="star-btn${starred ? " starred" : ""}" data-star-node="${esc(n.name)}">${icon(starred ? "starFill" : "star", 16)}</button>
              <button type="button" class="btn sm${active ? " primary" : ""}" data-pick-node="${esc(n.name)}">${active ? t("selected") : t("select")}</button>
            </div>
          </div>
        `;
      }).join("");
      bindSubList(list);
    });
    container.querySelectorAll("[data-sub-filter]").forEach((b) => b.addEventListener("click", () => {
      app.subFilter = b.dataset.subFilter;
      app.structSig = "";
      renderAll();
    }));
    container.querySelectorAll("[data-sub-sort]").forEach((b) => b.addEventListener("click", () => {
      app.subSort = b.dataset.subSort;
      app.structSig = "";
      renderAll();
    }));
  }

  /* ======================================================================
   * PROXY PAGE (Local Listeners + Routing/Geo + Chain Exits)
   * ====================================================================== */
  function renderProxy(container) {
    const s = app.state;
    const set = s.settings || {};
    const sess = s.session || {};
    const vg = s.vpngate || {};
    const ps = s.psiphon || {};
    const pr = s.proton || {};
    const coreState = s.core || {};

    const presets = [
      { id: "bypass", name: t("preset_bypass"), desc: t("preset_bypass_desc") },
      { id: "blacklist", name: t("preset_blacklist"), desc: t("preset_blacklist_desc") },
      { id: "global", name: t("preset_global"), desc: t("preset_global_desc") },
      { id: "direct", name: t("preset_direct"), desc: t("preset_direct_desc") },
      { id: "custom", name: t("preset_custom"), desc: t("preset_custom_desc") }
    ];

    const vgRegion = set.vpnGateRegion || "";
    const vgPool = vg.nodes || [];
    const vgNodes = vgPool.filter((n) => !vgRegion || (n.cc || "").toUpperCase() === vgRegion.toUpperCase());
    const vgDisplayed = Math.min(vgNodes.length, 60);
    const vgRefreshMeta = `${t("vpngate_last_refresh")}: ${formatDateTime(vg.refreshedAt)}${vg.source ? ` · ${t("vpngate_source")}: ${esc(vg.source)}` : ""}`;
    const vgPoolMeta = t("vpngate_pool_summary")
      .replace("{count}", String(vgPool.length))
      .replace("{limit}", String(vg.poolLimit || 1000))
      .replace("{shown}", String(vgNodes.length))
      .replace("{display}", String(vgDisplayed));
    const psStatus = ps.ready ? t("psiphon_ready") : (!ps.binaryReady ? t("psiphon_binary_missing") : t("psiphon_config_missing"));

    container.innerHTML = `
      <div class="page-head">
        <div>
          <h1 class="page-title">${t("proxy")}</h1>
          <p class="page-subtitle">${t("proxy_sub")}</p>
        </div>
      </div>

      <section class="panel panel-pad">
        <div class="panel-header">
          <h2 class="panel-title">${t("routing_card")}</h2>
          <div class="list-toolbar">
            <span class="badge ${coreState.geoReady ? "success" : "caution"}">Geo: ${coreState.geoReady ? t("geo_ready") : t("geo_missing")}</span>
            <button type="button" class="btn sm" id="btn-geo-dl" ${coreState.geoBusy ? "disabled" : ""}>${coreState.geoBusy ? "Downloading…" : t("geo_download")}</button>
            <button type="button" class="btn primary sm" id="btn-save-routing">${t("save")}</button>
          </div>
        </div>
        <div class="preset-grid">
          ${presets.map((p) => `
            <button type="button" class="preset-card${(set.proxyMode || "bypass") === p.id ? " active" : ""}" data-preset="${p.id}">
              <div class="preset-name">${esc(p.name)}</div>
              <div class="preset-desc">${esc(p.desc)}</div>
            </button>
          `).join("")}
        </div>
        <div class="field-grid" style="margin-top:14px">
          <div class="field">
            <label class="field-label">${t("domain_direct")}</label>
            <textarea class="textarea" id="ta-domain-direct">${esc((set.domainDirect || []).join("\n"))}</textarea>
          </div>
          <div class="field">
            <label class="field-label">${t("domain_proxy")}</label>
            <textarea class="textarea" id="ta-domain-proxy">${esc((set.domainProxy || []).join("\n"))}</textarea>
          </div>
        </div>
      </section>

      <section class="panel panel-pad" id="chain-exits-anchor">
        <div class="panel-header">
          <h2 class="panel-title">${t("chain_exits_card")}</h2>
        </div>

        <!-- Custom HTTP / SOCKS5 Exit -->
        <div class="panel" style="background:var(--surface-low);margin-bottom:14px">
          <div class="panel-pad">
            <div class="panel-header" style="margin-bottom:8px">
              <div style="display:flex;align-items:center;gap:10px">
                <img class="provider-icon light-ink" src="./assets/icons/warp-wireguard.svg" alt="">
                <span class="panel-title">${t("custom_exit_title")}</span>
                <span class="badge ${set.customExit && set.customExitUrl ? "success" : ""}">${set.customExit && set.customExitUrl ? t("custom_exit_enabled") : t("custom_exit_not_set")}</span>
              </div>
              <div class="list-toolbar">
                <label class="switch">
                  <input type="checkbox" id="sw-custom-exit" ${set.customExit ? "checked" : ""} ${set.connMode === "subscription" ? "disabled" : ""}>
                  <span class="switch-track"></span>
                </label>
              </div>
            </div>
            <p class="page-subtitle" style="margin-bottom:10px">${t("custom_exit_desc")}</p>
            <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap">
              <input type="text" class="input mono" id="in-custom-exit-url" style="flex:1;min-width:260px" value="${esc(set.customExitUrl || "")}" placeholder="${esc(t("custom_exit_placeholder"))}" autocomplete="off">
              <button type="button" class="btn sm primary" id="btn-custom-exit-save">${t("custom_exit_save")}</button>
              ${set.customExitUrl ? `<button type="button" class="btn sm" id="btn-custom-exit-clear">${t("custom_exit_clear")}</button>` : ""}
            </div>
          </div>
        </div>

        <!-- VPN Gate -->
        <div class="panel" style="background:var(--surface-low);margin-bottom:14px">
          <div class="panel-pad">
            <div class="panel-header">
              <div style="display:flex;align-items:center;gap:10px">
                <img class="provider-icon dark-ink" src="./assets/icons/openvpn.svg" alt="">
                <span class="panel-title">${t("vpngate_title")} (${vgNodes.length})</span>
              </div>
              <div class="list-toolbar">
                <select class="select" id="sel-vg-region" style="width:auto;min-width:130px">
                  <option value="">${t("all_regions")}</option>
                  ${(vg.countries || []).map((c) => `<option value="${esc(c.code)}" ${vgRegion === c.code ? "selected" : ""}>${esc(c.code)} · ${esc(c.name)} (${c.count})</option>`).join("")}
                </select>
                <button type="button" class="btn sm" id="btn-vg-refresh" ${vg.busy ? "disabled" : ""}>${vg.busy ? t("vpngate_refreshing") : t("vpngate_refresh")}</button>
                <button type="button" class="btn sm" id="btn-vg-probe" ${vg.probeBusy ? "disabled" : ""}>${t("vpngate_probe")}</button>
                <label class="switch">
                  <input type="checkbox" id="sw-vpngate" ${set.vpnGate ? "checked" : ""}>
                  <span class="switch-track"></span>
                </label>
              </div>
            </div>
            <p class="page-subtitle" style="margin-bottom:4px">${esc(vgRefreshMeta)}</p>
            <p class="page-subtitle" style="margin-bottom:8px">${esc(vgPoolMeta)}</p>
            ${vg.note ? `<p class="page-subtitle" style="margin-bottom:8px;color:var(--danger)">${esc(vg.note)}</p>` : ""}
            <div class="scroll-list" style="max-height:240px">
              ${vgNodes.slice(0, 60).map((n) => {
                const pinned = set.vpnGatePin === n.id;
                return `
                  <div class="list-item${pinned ? " selected" : ""}" data-vg-pin="${esc(n.id)}">
                    <div class="list-item-main">
                      <div class="list-item-title">${flagBadge(n.cc)} ${esc(n.country || n.cc)} · <span class="mono">${esc(n.ip)}</span></div>
                      <div class="list-item-meta">
                        <span class="badge ${n.pingMs > 0 ? "success" : ""}">${n.pingMs > 0 ? `${n.pingMs} ms` : "—"}</span>
                        ${n.classLabel ? `<span class="badge inbound">${esc(n.classLabel)}</span>` : ""}
                        ${n.purityLabel ? `<span class="badge brand">${esc(n.purityLabel)}</span>` : ""}
                        ${n.sourceLabel ? `<span class="badge" title="${esc(n.sourceDetail || n.sourceLabel)}">${esc(n.sourceLabel)}</span>` : ""}
                      </div>
                    </div>
                    <button type="button" class="btn sm${pinned ? " primary" : ""}" data-vg-pin="${esc(n.id)}">${pinned ? t("pinned") : t("pin_endpoint")}</button>
                  </div>
                `;
              }).join("") || `<div style="padding:14px" class="muted">No VPN Gate nodes loaded yet. Click "${t("vpngate_refresh")}".</div>`}
            </div>
          </div>
        </div>

        <!-- Psiphon -->
        <div class="panel" style="background:var(--surface-low);margin-bottom:14px">
          <div class="panel-pad">
            <div class="panel-header" style="margin-bottom:8px">
              <div style="display:flex;align-items:center;gap:10px">
                <img class="provider-icon light-ink" src="./assets/icons/warp-wireguard.svg" alt="">
                <span class="panel-title">${t("psiphon_title")}</span>
                <span class="badge ${ps.ready ? "success" : "caution"}">${esc(psStatus)}</span>
              </div>
              <div class="list-toolbar">
                ${!ps.binaryReady && ps.downloadSupported ? `<button type="button" class="btn sm primary" id="btn-psiphon-download" ${ps.downloadBusy ? "disabled" : ""}>${ps.downloadBusy ? t("psiphon_downloading") : t("psiphon_download")}</button>` : ""}
                ${!ps.configReady && ps.configDownloadSupported ? `<button type="button" class="btn sm primary" id="btn-psiphon-config-download" ${ps.downloadBusy ? "disabled" : ""}>${ps.downloadBusy ? t("psiphon_downloading") : t("psiphon_download_config")}</button>` : ""}
                ${!ps.configReady ? `<label class="btn sm" for="in-psiphon-config">${t("psiphon_import_config")}</label><input type="file" id="in-psiphon-config" accept=".config,.json,application/json" style="display:none">` : ""}
                <select class="select" id="sel-psiphon-region" style="width:auto;min-width:165px">
                  ${(ps.regions || [{ code: "", name: t("all_regions") }]).map((r) => {
                    const fe = r.code ? flagEmoji(r.code) : "";
                    const lbl = r.code ? `${fe ? fe + " " : ""}${r.name}` : t("all_regions");
                    return `<option value="${esc(r.code)}" ${set.psiphonRegion === r.code ? "selected" : ""}>${esc(lbl)}</option>`;
                  }).join("")}
                </select>
                <button type="button" class="btn sm" id="btn-psiphon-refresh">${t("psiphon_refresh")}</button>
                <label class="switch">
                  <input type="checkbox" id="sw-psiphon" ${set.psiphon ? "checked" : ""} ${ps.ready ? "" : "disabled"}>
                  <span class="switch-track"></span>
                </label>
              </div>
            </div>
            ${ps.note ? `<p class="page-subtitle" style="margin-top:8px">${esc(ps.note)}</p>` : (!ps.configReady ? `<p class="page-subtitle" style="margin-top:8px">${t("psiphon_config_hint")}</p>` : "")}
            ${!ps.binaryReady && !ps.downloadSupported ? `<p class="page-subtitle" style="margin-top:6px">${t("psiphon_download_unavailable")}</p>` : ""}
          </div>
        </div>

        <!-- Proton VPN -->
        <div class="panel" style="background:var(--surface-low)">
          <div class="panel-pad">
            <div class="panel-header">
              <div style="display:flex;align-items:center;gap:10px">
                <img class="provider-icon dark-ink" src="./assets/icons/proton-vpn.svg" alt="">
                <span class="panel-title">${t("proton_title")}</span>
                ${pr.loggedIn
                  ? (pr.mode === "wgconf"
                    ? `<span class="badge success">${t("proton_mode_wgconf")} · ${esc(pr.importedName || "WG")}</span>`
                    : `<span class="badge success">${pr.isGuest ? t("proton_guest_badge") : esc(pr.username || "Proton")} · ${pr.totalServers || 0} ${t("proton_servers")}</span>`)
                  : `<span class="badge">${t("proton_not_logged_in")}</span>`}
              </div>
              <div class="list-toolbar">
                <button type="button" class="btn sm primary" id="btn-proton-guest" ${pr.busy ? "disabled" : ""}>${pr.busy ? t("proton_guest_busy") : t("proton_guest")}</button>
                <button type="button" class="btn sm" id="btn-proton-auth">${t("proton_login")}</button>
                ${pr.loggedIn && pr.mode !== "wgconf" ? `<button type="button" class="btn sm" id="btn-proton-refresh" ${pr.busy ? "disabled" : ""}>${t("refresh")}</button>` : ""}
                <label class="switch">
                  <input type="checkbox" id="sw-proton" ${set.proton ? "checked" : ""}>
                  <span class="switch-track"></span>
                </label>
              </div>
            </div>
            ${pr.note ? `<p class="page-subtitle" style="margin-bottom:8px">${esc(pr.note)}</p>` : ""}
            ${pr.loggedIn && pr.mode !== "wgconf" ? `
              <div class="field-grid" style="margin-bottom:10px">
                <div class="field">
                  <label class="field-label">${t("region")}</label>
                  <select class="select" id="sel-proton-region">
                    <option value="">${t("all_regions")}</option>
                    ${(pr.regions || []).map((cc) => `<option value="${esc(cc)}" ${set.protonRegion === cc ? "selected" : ""}>${esc(cc)}</option>`).join("")}
                  </select>
                </div>
              </div>
              ${(pr.servers || []).length ? `
                <div class="scroll-list" style="max-height:220px">
                  ${(pr.servers || []).map((srv) => {
                    const picked = set.protonServerId === srv.id;
                    return `
                      <div class="list-item${picked ? " selected" : ""}">
                        <div class="list-item-main">
                          <div class="list-item-title mono">${esc(srv.name)} <span class="badge" style="margin-left:4px">${esc(srv.exitCountry)}</span></div>
                          <div class="list-item-meta"><span>${esc(srv.city || srv.entryIp || "")}</span><span>Load ${srv.load ?? 0}%</span></div>
                        </div>
                        <div style="display:flex;gap:6px">
                          <button type="button" class="btn sm${picked ? " primary" : ""}" data-pr-pick="${esc(srv.id)}">${picked ? t("selected") : t("select")}</button>
                        </div>
                      </div>
                    `;
                  }).join("")}
                </div>
              ` : ""}
            ` : ""}
          </div>
        </div>
      </section>
    `;

    container.querySelectorAll("[data-preset]").forEach((b) => b.addEventListener("click", () => {
      api("PUT", "/api/settings", { proxyMode: b.dataset.preset });
    }));
    document.getElementById("btn-geo-dl")?.addEventListener("click", () => api("POST", "/api/geo/download"));
    document.getElementById("btn-save-routing")?.addEventListener("click", () => {
      const splitLines = (v) => v.split(/[\n,]+/).map((x) => x.trim()).filter(Boolean);
      const domainDirect = splitLines(document.getElementById("ta-domain-direct").value);
      const domainProxy = splitLines(document.getElementById("ta-domain-proxy").value);
      api("PUT", "/api/settings", { domainDirect, domainProxy }).then(() => toast(t("saved")));
    });

    document.getElementById("sel-vg-region")?.addEventListener("change", (e) => api("PUT", "/api/settings", { vpnGateRegion: e.target.value }));
    document.getElementById("btn-vg-refresh")?.addEventListener("click", () => api("POST", "/api/vpngate/refresh"));
    document.getElementById("btn-vg-probe")?.addEventListener("click", () => api("POST", "/api/vpngate/probe"));
    document.getElementById("sw-vpngate")?.addEventListener("change", (e) => api("PUT", "/api/settings", { vpnGate: !!e.target.checked }));
    container.querySelectorAll("[data-vg-pin]").forEach((b) => b.addEventListener("click", (e) => {
      e.stopPropagation();
      const id = b.dataset.vgPin;
      api("POST", "/api/vpngate/select", { id: set.vpnGatePin === id ? "" : id });
    }));

    document.getElementById("sw-custom-exit")?.addEventListener("change", (e) => {
      const on = !!e.target.checked;
      if (on && !(set.customExitUrl || document.getElementById("in-custom-exit-url")?.value?.trim())) {
        toast(t("custom_exit_invalid"), true);
        e.target.checked = false;
        return;
      }
      const url = (document.getElementById("in-custom-exit-url")?.value || set.customExitUrl || "").trim();
      api("PUT", "/api/settings", on ? { customExitUrl: url, customExit: true } : { customExit: false })
        .then(() => toast(t("saved")))
        .catch((err) => { e.target.checked = !on; toast(err?.message || String(err), true); });
    });
    document.getElementById("btn-custom-exit-save")?.addEventListener("click", () => {
      const url = (document.getElementById("in-custom-exit-url")?.value || "").trim();
      if (!url) { toast(t("custom_exit_invalid"), true); return; }
      api("PUT", "/api/settings", { customExitUrl: url, customExit: true })
        .then(() => toast(t("saved")))
        .catch((err) => toast(err?.message || String(err), true));
    });
    document.getElementById("btn-custom-exit-clear")?.addEventListener("click", () => {
      api("PUT", "/api/settings", { customExitUrl: "", customExit: false })
        .then(() => toast(t("saved")))
        .catch((err) => toast(err?.message || String(err), true));
    });

    document.getElementById("sel-psiphon-region")?.addEventListener("change", (e) => api("PUT", "/api/settings", { psiphonRegion: e.target.value }));
    document.getElementById("btn-psiphon-refresh")?.addEventListener("click", () => api("POST", "/api/psiphon/refresh").then(() => toast(t("saved"))).catch((err) => toast(err?.message || String(err), true)));
    document.getElementById("sw-psiphon")?.addEventListener("change", (e) => api("PUT", "/api/settings", { psiphon: !!e.target.checked }));
    document.getElementById("btn-psiphon-download")?.addEventListener("click", () => api("POST", "/api/psiphon/download"));
    document.getElementById("btn-psiphon-config-download")?.addEventListener("click", () => api("POST", "/api/psiphon/config/download"));
    document.getElementById("in-psiphon-config")?.addEventListener("change", async (e) => {
      const file = e.target.files && e.target.files[0];
      if (!file) return;
      const form = new FormData();
      form.append("file", file, file.name);
      try {
        await api("POST", "/api/psiphon/config", form);
        toast(t("saved"));
      } catch (err) {
        toast(err?.message || String(err), true);
      } finally {
        e.target.value = "";
      }
    });

    document.getElementById("btn-proton-guest")?.addEventListener("click", async () => {
      try {
        await api("POST", "/api/proton/guest");
        toast(t("saved"));
      } catch (err) {
        toast(err?.message || String(err), true);
      }
    });
    document.getElementById("btn-proton-auth")?.addEventListener("click", () => openProtonAuthModal());
    document.getElementById("btn-proton-refresh")?.addEventListener("click", () => api("POST", "/api/proton/refresh"));
    document.getElementById("sw-proton")?.addEventListener("change", (e) => api("PUT", "/api/settings", { proton: !!e.target.checked }));
    document.getElementById("sel-proton-region")?.addEventListener("change", (e) => api("PUT", "/api/settings", { protonRegion: e.target.value }));
    container.querySelectorAll("[data-pr-pick]").forEach((b) => b.addEventListener("click", () => {
      const id = b.dataset.prPick;
      api("PUT", "/api/settings", { protonServerId: set.protonServerId === id ? "" : id });
    }));
  }

  /* ======================================================================
   * SETTINGS, DIAGNOSTICS & ABOUT PAGE (880px grouped grammar)
   * ====================================================================== */
  function renderSettings(container) {
    const s = app.state;
    const set = s.settings || {};
    const sess = s.session || {};
    const c = s.core || {};
    const upd = s.update || {};
    const pur = s.purity || {};
    const vg = s.vpngate || {};
    const ps = s.psiphon || {};
    const pr = s.proton || {};
    const verStr = String(s.version || "4.6.18").replace(/^v+/i, "");

    const activeExit = set.proton ? "proton" : set.vpnGate ? "vpngate" : set.psiphon ? "psiphon" : set.customExit ? "customexit" : "direct";
    const chainActive = activeExit !== "direct";
    const lanHint = !set.allowLan ? ""
      : (!set.lanUser && !set.lanPass) ? t("lan_auth_open")
      : (set.lanUser && set.lanPass) ? t("lan_auth_ready")
      : t("lan_auth_half");

    const routeOptions = [
      { id: "bypass", name: t("preset_bypass") },
      { id: "blacklist", name: t("preset_blacklist") },
      { id: "global", name: t("preset_global") },
      { id: "direct", name: t("preset_direct") },
      { id: "custom", name: t("preset_custom") }
    ];

    const customDomainCount = (set.domainDirect || []).length + (set.domainProxy || []).length;
    const ipFamSummary = chainActive ? "IPv4" : ((set.ipFamily || "auto") === "v4" ? "IPv4" : (set.ipFamily === "v6" ? "IPv6" : "IPv4/IPv6"));

    container.innerHTML = `
      <div class="page-head">
        <div>
          <h1 class="page-title">${t("settings")}</h1>
          <p class="page-subtitle">${lang() === "en" ? "Capture mode · Routing · Exits & Appearance" : "接管方式 · 分流 · 出口与外观"}</p>
        </div>
      </div>

      <!-- Main Card: 连接与分流 (matching video 20:11 & 20:34 1:1) -->
      <div class="group-block">
        <div class="group-title">${lang() === "en" ? "Connection & Routing" : "连接与分流"}</div>
        <div class="panel">
          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${lang() === "en" ? "Capture Mode" : "接管模式"}</div></div>
            <div class="segmented">
              <button type="button" class="seg-btn${set.captureMode !== "tun" ? " active" : ""}" data-capture-mode="proxy">${t("sysproxy_title")}</button>
              <button type="button" class="seg-btn${set.captureMode === "tun" ? " active" : ""}" data-capture-mode="tun">${t("tun_title")}</button>
            </div>
          </div>

          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${t("mixed_port")}</div></div>
            <div class="list-toolbar">
              <input type="number" class="input addr" id="in-mixed-port" style="width:104px" min="1" max="65535" value="${set.mixedPort || 7891}">
              <button type="button" class="btn primary sm" id="btn-save-conn">${t("save")}</button>
            </div>
          </div>

          <div class="setting-row">
            <div class="setting-row-left">
              <div>
                <div class="setting-row-title">${t("allow_lan")}</div>
                <div class="setting-row-sub mono">${sess.lanIP ? `${esc(sess.lanIP)}:${set.mixedPort || 7891}` : "127.0.0.1:" + (set.mixedPort || 7891)} · HTTP/SOCKS5</div>
              </div>
            </div>
            <label class="switch"><input type="checkbox" id="sw-allow-lan" ${set.allowLan ? "checked" : ""}><span class="switch-track"></span></label>
          </div>

          ${set.allowLan ? `
            <div class="setting-row lan-auth-row">
              <div class="field-grid" style="width:100%">
                <div class="field">
                  <label class="field-label">${t("lan_user")}</label>
                  <input type="text" class="input" id="in-lan-user" value="${esc(set.lanUser || "")}">
                </div>
                <div class="field">
                  <label class="field-label">${t("lan_pass")}</label>
                  <input type="password" class="input" id="in-lan-pass" value="${esc(set.lanPass || "")}">
                </div>
              </div>
            </div>
            <div class="setting-row" style="padding-top:4px;padding-bottom:10px;border-top:none">
              <div class="setting-row-sub">${esc(lanHint)}</div>
            </div>
          ` : ""}

          <!-- 出口路由 4-segment bar: 直连 | Psiphon | OpenVPN | Proton VPN -->
          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${lang() === "en" ? "Exit Route" : "出口路由"}</div></div>
            <div class="segmented">
              <button type="button" class="seg-btn${activeExit === "direct" ? " active" : ""}" data-exit-route="direct">${t("hint_direct")}</button>
              <button type="button" class="seg-btn${activeExit === "psiphon" ? " active" : ""}" data-exit-route="psiphon" ${ps.ready ? "" : "disabled"}>Psiphon</button>
              <button type="button" class="seg-btn${activeExit === "vpngate" ? " active" : ""}" data-exit-route="vpngate">OpenVPN</button>
              <button type="button" class="seg-btn${activeExit === "proton" ? " active" : ""}" data-exit-route="proton">Proton VPN</button>
              <button type="button" class="seg-btn${activeExit === "customexit" ? " active" : ""}" data-exit-route="customexit" ${set.connMode === "subscription" ? "disabled" : ""}>${t("custom_exit")}</button>
            </div>
          </div>

          <!-- Dynamic Exit Sub-row (matching video 20:11 "OpenVPN 中继地区") -->
          ${activeExit === "psiphon" ? `
            <div class="setting-row">
              <div class="setting-row-left">
                <div class="setting-row-title">${lang() === "en" ? "Psiphon Exit Region" : "Psiphon 出口地区"} <span class="badge ${ps.ready ? "success" : "caution"}">${ps.ready ? t("geo_ready") : t("psiphon_config_missing")}</span></div>
              </div>
              <select class="select" id="set-psiphon-region" style="width:auto;min-width:160px">
                ${(ps.regions || [{ code: "", name: t("all_regions") }]).map((r) => `<option value="${esc(r.code)}" ${set.psiphonRegion === r.code ? "selected" : ""}>${esc(r.name)}</option>`).join("")}
              </select>
            </div>
          ` : activeExit === "vpngate" ? `
            <div class="setting-row">
              <div class="setting-row-left"><div class="setting-row-title">${lang() === "en" ? "OpenVPN Relay Region" : "OpenVPN 中继地区"}</div></div>
              <div class="list-toolbar">
                <select class="select" id="set-vg-region" style="width:auto;min-width:160px">
                  <option value="">${t("all_regions")}</option>
                  ${(vg.countries || []).map((co) => `<option value="${esc(co.code)}" ${set.vpnGateRegion === co.code ? "selected" : ""}>${esc(co.code)} · ${esc(co.name)} (${co.count})</option>`).join("")}
                </select>
                <button type="button" class="btn sm" id="set-btn-open-exits">${t("manage")}</button>
              </div>
            </div>
          ` : activeExit === "proton" ? `
            <div class="setting-row">
              <div class="setting-row-left">
                <div class="setting-row-title">${lang() === "en" ? "Proton VPN Exit" : "Proton VPN 出口"} ${pr.loggedIn ? `<span class="badge success">${esc(pr.username || pr.importedName || "Ready")}</span>` : `<span class="badge">${t("proton_not_logged_in")}</span>`}</div>
              </div>
              <div class="list-toolbar">
                ${pr.loggedIn && pr.mode !== "wgconf" ? `
                  <select class="select" id="set-proton-region" style="width:auto;min-width:130px">
                    <option value="">${t("all_regions")}</option>
                    ${(pr.regions || []).map((cc) => `<option value="${esc(cc)}" ${set.protonRegion === cc ? "selected" : ""}>${esc(cc)}</option>`).join("")}
                  </select>
                ` : ""}
                <button type="button" class="btn sm primary" id="set-btn-proton-manage">${pr.loggedIn ? t("manage") : t("proton_login")}</button>
              </div>
            </div>
          ` : activeExit === "customexit" ? `
            <div class="setting-row">
              <div class="setting-row-left">
                <div>
                  <div class="setting-row-title">${t("custom_exit_title")}</div>
                  <div class="setting-row-sub">${set.customExitUrl ? `${t("custom_exit_enabled")}: <span class="mono">${esc(set.customExitUrl)}</span>` : t("custom_exit_not_set")}</div>
                </div>
              </div>
              <div class="list-toolbar">
                <input type="text" class="input mono" id="set-custom-exit-url" style="min-width:260px" placeholder="${esc(t("custom_exit_placeholder"))}" autocomplete="off">
                <button type="button" class="btn sm primary" id="set-btn-custom-exit-save">${t("custom_exit_save")}</button>
                ${set.customExitUrl ? `<button type="button" class="btn sm" id="set-btn-custom-exit-clear">${t("custom_exit_clear")}</button>` : ""}
              </div>
            </div>
            <div class="setting-row"><div class="setting-row-sub">${t("custom_exit_desc")}</div></div>
          ` : ""}

          <div class="setting-row">
            <div class="setting-row-left">
              <div>
                <div class="setting-row-title">${lang() === "en" ? "Routing Policy" : "分流策略"}</div>
                <div class="setting-row-sub">Geo: <span class="badge ${c.geoReady ? "success" : "caution"}">${c.geoReady ? t("geo_ready") : t("geo_missing")}</span></div>
              </div>
            </div>
            <div class="list-toolbar">
              <select class="select" id="set-route-preset" style="width:auto;min-width:150px">
                ${routeOptions.map((o) => `<option value="${o.id}" ${(set.proxyMode || "bypass") === o.id ? "selected" : ""}>${esc(o.name)}</option>`).join("")}
              </select>
              <button type="button" class="btn sm" id="set-geo-dl" ${c.geoBusy ? "disabled" : ""}>${c.geoBusy ? "…" : t("geo_download")}</button>
            </div>
          </div>

          <div class="setting-row">
            <div class="setting-row-left">
              <div>
                <div class="setting-row-title">${t("builtin_rules_title")}</div>
                <div class="setting-row-sub">${t("builtin_rules_desc")}</div>
              </div>
            </div>
            <label class="switch"><input type="checkbox" id="sw-proxy-builtin" ${set.proxyBuiltin ? "checked" : ""}><span class="switch-track"></span></label>
          </div>

          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${t("theme")}</div></div>
            <div class="segmented">
              ${[["light", t("theme_light")], ["dark", t("theme_dark")], ["auto", t("theme_system")]].map(([v, l]) => `<button type="button" class="seg-btn${(set.theme || "auto") === v ? " active" : ""}" data-theme-set="${v}">${l}</button>`).join("")}
            </div>
          </div>

          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${t("language")}</div></div>
            <div class="segmented">
              <button type="button" class="seg-btn${lang() === "zh" ? " active" : ""}" data-lang="zh">简体中文</button>
              <button type="button" class="seg-btn${lang() === "en" ? " active" : ""}" data-lang="en">English</button>
            </div>
          </div>
        </div>
      </div>

      <!-- Accordion 1: 高级网络与 DNS (collapsed by default, matching video 20:11) -->
      <details class="panel settings-accordion">
        <summary class="accordion-head">
          <span class="accordion-title">${lang() === "en" ? "Advanced Network & Core" : "高级网络与内核"}</span>
          <span class="accordion-meta">${esc(ipFamSummary)} · v${esc(verStr)} · ${esc(c.version || "mihomo")}</span>
        </summary>
        <div class="accordion-body">
          <div class="setting-row">
            <div class="setting-row-left">
              <div>
                <div class="setting-row-title">${t("ip_family")}</div>
                ${chainActive ? `<div class="setting-row-sub">${t("ip_chain_clamped")}</div>` : ""}
              </div>
            </div>
            <div class="segmented">
              ${[["v4", t("ip_v4_only")], ["v6", t("ip_v6_only")], ["auto", t("ip_dual")]].map(([v, l]) => `<button type="button" class="seg-btn${(chainActive ? "v4" : (set.ipFamily || "auto")) === v ? " active" : ""}" data-ipfam="${v}" ${chainActive && v !== "v4" ? "disabled" : ""}>${esc(l)}</button>`).join("")}
            </div>
          </div>
          <div class="setting-row">
            <div class="setting-row-left">
              <div>
                <div class="setting-row-title">${t("purity_title")}</div>
                <div class="setting-row-sub" id="purity-sub">
                  ${pur.result ? `${esc(pur.result.ip || "")} · ${esc(pur.result.org || "")} · <span class="badge brand">${esc(pur.result.riskLabel || pur.result.type || "Checked")}</span>` : "—"}
                </div>
              </div>
            </div>
            <div class="list-toolbar">
              <button type="button" class="btn primary sm" id="btn-purity" ${pur.busy ? "disabled" : ""}>${pur.busy ? "Checking…" : t("purity_check")}</button>
              <button type="button" class="btn sm" id="btn-fix-tun2">${t("fix_tun")}</button>
              <button type="button" class="btn sm" id="btn-reset-proxy2">${t("reset_proxy")}</button>
            </div>
          </div>
          <div class="setting-row">
            <div class="setting-row-left">
              <div>
                <div class="setting-row-title">VORA v${esc(verStr)} <span class="badge ${c.ready ? "success" : "danger"}">${esc(c.version || (c.ready ? "mihomo" : "Missing"))}</span></div>
                <div class="setting-row-sub">${upd.hasUpdate ? `Latest: v${esc(String(upd.latest).replace(/^v+/i, ""))}` : (upd.error || `${esc(s.platform || "darwin")}/${esc(s.arch || "arm64")}`)}</div>
              </div>
            </div>
            <div class="list-toolbar">
              <button type="button" class="btn sm" id="btn-check-upd" ${upd.busy ? "disabled" : ""}>${t("check_update")}</button>
              ${upd.hasUpdate ? `<button type="button" class="btn primary sm" id="btn-apply-upd" ${upd.busy ? "disabled" : ""}>${t("apply_update")}</button>` : ""}
              <button type="button" class="btn sm" id="btn-dl-core" ${c.busy ? "disabled" : ""}>${t("download_core")}</button>
              <button type="button" class="btn danger sm" id="btn-quit">${t("quit_app")}</button>
            </div>
          </div>
        </div>
      </details>

      <!-- Accordion 2: 自定义规则与启动 (collapsed by default, matching video 20:11) -->
      <details class="panel settings-accordion">
        <summary class="accordion-head">
          <span class="accordion-title">${lang() === "en" ? "Custom Rules & Startup" : "自定义规则与启动"}</span>
          <span class="accordion-meta">${customDomainCount} ${lang() === "en" ? "rules" : "条规则"} · ${set.autoStart ? (lang() === "en" ? "Auto-start" : "开机自启") : (lang() === "en" ? "Manual" : "手动")}</span>
        </summary>
        <div class="accordion-body">
          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${t("launch_login")}</div></div>
            <label class="switch"><input type="checkbox" id="sw-auto-start" ${set.autoStart ? "checked" : ""}><span class="switch-track"></span></label>
          </div>
          <div class="setting-row">
            <div class="setting-row-left"><div class="setting-row-title">${t("auto_connect")}</div></div>
            <label class="switch"><input type="checkbox" id="sw-auto-conn" ${set.autoConnect ? "checked" : ""}><span class="switch-track"></span></label>
          </div>
          <div class="setting-row" style="flex-direction:column;align-items:stretch;gap:10px">
            <div class="field-grid" style="width:100%">
              <div class="field">
                <label class="field-label">${t("domain_direct")}</label>
                <textarea class="textarea" id="set-domain-direct" rows="2" placeholder="example.com">${esc((set.domainDirect || []).join("\n"))}</textarea>
              </div>
              <div class="field">
                <label class="field-label">${t("domain_proxy")}</label>
                <textarea class="textarea" id="set-domain-proxy" rows="2" placeholder="example.com">${esc((set.domainProxy || []).join("\n"))}</textarea>
              </div>
            </div>
            <div style="display:flex;justify-content:flex-end">
              <button type="button" class="btn primary sm" id="btn-save-set-routing">${t("save")}</button>
            </div>
            <div class="setting-row-sub">${t("domain_rules_hint")}</div>
          </div>
        </div>
      </details>

    `;

    const saveConn = () => {
      const port = parseInt(document.getElementById("in-mixed-port")?.value, 10) || 7891;
      const allowLan = !!document.getElementById("sw-allow-lan")?.checked;
      const payload = { mixedPort: port, allowLan };
      const uEl = document.getElementById("in-lan-user");
      const pEl = document.getElementById("in-lan-pass");
      if (uEl) payload.lanUser = uEl.value.trim();
      if (pEl) payload.lanPass = pEl.value;
      api("PUT", "/api/settings", payload).then(() => toast(t("saved")));
    };
    document.getElementById("btn-save-conn")?.addEventListener("click", saveConn);
    document.getElementById("sw-allow-lan")?.addEventListener("change", (e) => {
      api("PUT", "/api/settings", { allowLan: !!e.target.checked });
    });

    container.querySelectorAll("[data-exit-route]").forEach((b) => b.addEventListener("click", () => {
      const mode = b.dataset.exitRoute;
      api("PUT", "/api/settings", {
        psiphon: mode === "psiphon",
        vpnGate: mode === "vpngate",
        proton: mode === "proton",
        customExit: mode === "customexit"
      });
    }));

    document.getElementById("set-btn-custom-exit-save")?.addEventListener("click", () => {
      const url = (document.getElementById("set-custom-exit-url")?.value || "").trim();
      if (!url) { toast(t("custom_exit_invalid"), true); return; }
      api("PUT", "/api/settings", { customExitUrl: url, customExit: true })
        .then(() => toast(t("saved")))
        .catch((err) => toast(err?.message || String(err), true));
    });
    document.getElementById("set-btn-custom-exit-clear")?.addEventListener("click", () => {
      api("PUT", "/api/settings", { customExitUrl: "", customExit: false }).then(() => toast(t("saved")));
    });

    document.getElementById("set-psiphon-region")?.addEventListener("change", (e) => api("PUT", "/api/settings", { psiphonRegion: e.target.value }));
    document.getElementById("set-vg-region")?.addEventListener("change", (e) => api("PUT", "/api/settings", { vpnGateRegion: e.target.value }));
    document.getElementById("set-proton-region")?.addEventListener("change", (e) => api("PUT", "/api/settings", { protonRegion: e.target.value }));
    document.getElementById("set-btn-open-exits")?.addEventListener("click", () => {
      app.focusChain = true;
      selectSection("proxy");
    });
    document.getElementById("set-btn-proton-manage")?.addEventListener("click", () => {
      if (pr.loggedIn) {
        app.focusChain = true;
        selectSection("proxy");
      } else {
        openProtonAuthModal();
      }
    });

    document.getElementById("set-route-preset")?.addEventListener("change", (e) => api("PUT", "/api/settings", { proxyMode: e.target.value }));
    document.getElementById("sw-proxy-builtin")?.addEventListener("change", (e) => api("PUT", "/api/settings", { proxyBuiltin: !!e.target.checked }));
    document.getElementById("set-geo-dl")?.addEventListener("click", () => api("POST", "/api/geo/download"));
    document.getElementById("btn-save-set-routing")?.addEventListener("click", () => {
      const splitLines = (v) => v.split(/[\n,]+/).map((x) => x.trim()).filter(Boolean);
      const domainDirect = splitLines(document.getElementById("set-domain-direct")?.value || "");
      const domainProxy = splitLines(document.getElementById("set-domain-proxy")?.value || "");
      api("PUT", "/api/settings", { domainDirect, domainProxy }).then(() => toast(t("saved")));
    });

    container.querySelectorAll("[data-capture-mode]").forEach((b) => b.addEventListener("click", () => api("PUT", "/api/settings", { captureMode: b.dataset.captureMode })));
    document.getElementById("sw-auto-conn")?.addEventListener("change", (e) => api("PUT", "/api/settings", { autoConnect: !!e.target.checked }));
    document.getElementById("sw-auto-start")?.addEventListener("change", (e) => api("PUT", "/api/settings", { autoStart: !!e.target.checked }));
    container.querySelectorAll("[data-ipfam]").forEach((b) => b.addEventListener("click", () => api("PUT", "/api/settings", { ipFamily: b.dataset.ipfam })));
    container.querySelectorAll("[data-theme-set]").forEach((b) => b.addEventListener("click", () => api("PUT", "/api/settings", { theme: b.dataset.themeSet })));
    container.querySelectorAll("[data-lang]").forEach((b) => b.addEventListener("click", () => api("PUT", "/api/settings", { lang: b.dataset.lang })));
    document.getElementById("btn-quit")?.addEventListener("click", () => {
      if (window.confirm(t("quit_confirm"))) api("POST", "/api/quit");
    });

    document.getElementById("btn-dl-core")?.addEventListener("click", () => api("POST", "/api/core/download"));
    document.getElementById("btn-check-upd")?.addEventListener("click", () => api("POST", "/api/update/check"));
    document.getElementById("btn-apply-upd")?.addEventListener("click", () => api("POST", "/api/update/apply"));

    document.getElementById("btn-purity")?.addEventListener("click", () => api("POST", "/api/purity/check"));
    document.getElementById("btn-fix-tun2")?.addEventListener("click", () => api("POST", "/api/fix-tun"));
    document.getElementById("btn-reset-proxy2")?.addEventListener("click", () => api("POST", "/api/retry-proxy"));

  }

  /* ======================================================================
   * DEDICATED LOGS PAGE (Full-height live runtime log viewer)
   * ====================================================================== */
  function renderLogs(container) {
    const s = app.state;
    const total = (s.logs || []).length;
    container.innerHTML = `
      <section class="panel logs-page">
        <div class="logs-page-head">
          <div style="display:flex;align-items:center;gap:10px">
            <h2 class="page-title" style="margin:0;font-size:18px">${t("logs_title")}</h2>
            <span class="badge" id="logs-count-badge">${total} ${lang() === "en" ? "lines" : "条记录"}</span>
          </div>
          <div class="list-toolbar">
            <button type="button" class="btn sm" id="btn-copy-logs">${t("copy")}</button>
            <button type="button" class="btn sm" id="btn-export-logs">${t("export_logs")}</button>
            <button type="button" class="btn sm danger" id="btn-clear-logs">${t("clear_logs")}</button>
          </div>
        </div>
        <div class="logs-page-toolbar">
          <div class="list-toolbar">
            ${["all", "sessions", "core", "errors"].map((f) => `<button type="button" class="chip${app.logFilter === f ? " active" : ""}" data-log-f="${f}">${t(`log_${f === "errors" ? "err" : f}`)}</button>`).join("")}
          </div>
          <input type="search" class="input" id="log-search-in" style="width:220px" placeholder="${t("search")}" value="${esc(app.logSearch)}">
        </div>
        <div class="log-box logs-box-full" id="log-box"></div>
      </section>
    `;

    renderLogsInner();

    container.querySelectorAll("[data-log-f]").forEach((b) => b.addEventListener("click", () => {
      app.logFilter = b.dataset.logF;
      app.structSig = "";
      renderAll();
    }));
    document.getElementById("log-search-in")?.addEventListener("input", (e) => {
      app.logSearch = e.target.value;
      renderLogsInner();
    });
    document.getElementById("btn-copy-logs")?.addEventListener("click", async () => {
      try {
        const fullLog = await api("GET", "/api/logs");
        copyText(typeof fullLog === "string" ? fullLog : "");
      } catch (_) {}
    });
    document.getElementById("btn-export-logs")?.addEventListener("click", async () => {
      try {
        const fullLog = await api("GET", "/api/logs");
        const blob = new Blob([typeof fullLog === "string" ? fullLog : ""], { type: "text/plain;charset=utf-8" });
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        a.download = `xehn-logs-${new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19)}.txt`;
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      } catch (err) {
        toast(err?.message || String(err), true);
      }
    });
    document.getElementById("btn-clear-logs")?.addEventListener("click", () => api("POST", "/api/logs/clear"));
  }

  function createLogLineEl(l) {
    const cls = l.lv === 2 ? "err" : l.lv === 1 ? "warn" : l.core ? "core" : "info";
    const row = document.createElement("div");
    row.className = "log-line";
    const tm = document.createElement("span");
    tm.className = "log-time";
    tm.textContent = l.ts || "";
    const tg = document.createElement("span");
    tg.className = `log-tag ${cls}`;
    tg.textContent = cls.toUpperCase();
    const tx = document.createElement("span");
    tx.textContent = l.text || "";
    row.append(tm, tg, tx);
    return row;
  }

  function renderLogsInner() {
    const box = document.getElementById("log-box");
    if (!box || !app.state) return;
    const rawLogs = app.state.logs || [];
    const badgeEl = document.getElementById("logs-count-badge");
    if (badgeEl) badgeEl.textContent = `${rawLogs.length} ${lang() === "en" ? "lines" : "条记录"}`;

    const lastLog = rawLogs.length ? rawLogs[rawLogs.length - 1] : null;
    const filterKey = `${app.logFilter}|${app.logSearch}`;
    const renderSig = `${rawLogs.length}|${lastLog?.ts || ""}|${lastLog?.text || ""}|${filterKey}`;
    if (box.dataset.renderSig === renderSig) return;
    const prevCount = parseInt(box.dataset.rawCount || "-1", 10);
    const prevFirst = box.dataset.firstSig || "";
    const firstLog = rawLogs.length ? `${rawLogs[0]?.ts || ""}|${rawLogs[0]?.text || ""}` : "";
    const q = app.logSearch.trim().toLowerCase();
    const matchesFilter = (l) => {
      if (app.logFilter === "sessions" && !l.stage) return false;
      if (app.logFilter === "core" && !l.core) return false;
      if (app.logFilter === "errors" && l.lv < 2) return false;
      if (q && !(l.text || "").toLowerCase().includes(q)) return false;
      return true;
    };

    const nearBottom = (box.scrollHeight - box.scrollTop - box.clientHeight) < 40;
    const canAppend = box.dataset.filterKey === filterKey && prevCount > 0 && rawLogs.length > prevCount && prevFirst === firstLog && box.firstElementChild && box.firstElementChild.classList.contains("log-line");

    if (canAppend) {
      const frag = document.createDocumentFragment();
      let added = 0;
      for (let i = prevCount; i < rawLogs.length; i++) {
        if (matchesFilter(rawLogs[i])) {
          frag.appendChild(createLogLineEl(rawLogs[i]));
          added++;
        }
      }
      if (added > 0) {
        box.appendChild(frag);
        while (box.childElementCount > 300) {
          box.removeChild(box.firstElementChild);
        }
        if (nearBottom) box.scrollTop = box.scrollHeight;
      }
    } else {
      const lines = rawLogs.filter(matchesFilter).slice(-300);
      if (!lines.length) {
        box.innerHTML = `<span class="muted">—</span>`;
      } else {
        const frag = document.createDocumentFragment();
        for (let i = 0; i < lines.length; i++) frag.appendChild(createLogLineEl(lines[i]));
        box.replaceChildren(frag);
      }
      box.scrollTop = box.scrollHeight;
    }

    box.dataset.renderSig = renderSig;
    box.dataset.filterKey = filterKey;
    box.dataset.rawCount = String(rawLogs.length);
    box.dataset.firstSig = firstLog;
  }


  /* ======================================================================
   * DEDICATED ABOUT PAGE (Version, Core, Updates, Runtime & Credits)
   * ====================================================================== */
  function renderAbout(container) {
    const s = app.state;
    const c = s.core || {};
    const upd = s.update || {};
    const set = s.settings || {};
    const sess = s.session || {};
    const verStr = String(s.version || "4.6.18").replace(/^v+/i, "");

    container.innerHTML = `
      <section class="panel about-hero-card">
        <div class="about-hero-left">
          <div class="about-logo-box">
            <img src="./assets/branding/xehn-logo.png" alt="VORA" class="about-logo-img">
          </div>
          <div>
            <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
              <h2 class="page-title" style="margin:0;font-size:20px">${t("app_name")}</h2>
              <span class="badge brand">v${esc(verStr)}</span>
              <span class="badge ${c.ready ? "success" : "danger"}">${esc(c.version || (c.ready ? "mihomo" : "Missing"))}</span>
            </div>
            <p class="page-subtitle" style="margin:6px 0 0">${t("about_desc")}</p>
          </div>
        </div>
        <div class="list-toolbar">
          <button type="button" class="btn sm primary" id="about-check-upd" ${upd.busy ? "disabled" : ""}>${t("check_update")}</button>
          ${upd.hasUpdate ? `<button type="button" class="btn sm primary" id="about-apply-upd" ${upd.busy ? "disabled" : ""}>${t("apply_update")}</button>` : ""}
          <button type="button" class="btn sm" id="about-dl-core" ${c.busy ? "disabled" : ""}>${t("download_core")}</button>
          <button type="button" class="btn sm danger" id="about-quit">${t("quit_app")}</button>
        </div>
      </section>

      <section class="panel" style="margin-top:14px">
        <div class="panel-pad">
          <div class="panel-header" style="margin-bottom:10px">
            <span class="panel-title">${t("about_runtime")}</span>
          </div>
          <div class="about-kv-grid">
            <div class="about-kv"><span class="dock-k">${lang() === "en" ? "Platform" : "运行平台"}</span><span class="dock-v mono">${esc(s.platform || "darwin")} / ${esc(s.arch || "arm64")}</span></div>
            <div class="about-kv"><span class="dock-k">${lang() === "en" ? "Core Engine" : "内核版本"}</span><span class="dock-v mono">${esc(c.version || "mihomo")}</span></div>
            <div class="about-kv"><span class="dock-k">${lang() === "en" ? "Local Mixed Port" : "本地混合端口"}</span><span class="dock-v mono">127.0.0.1:${esc(set.mixedPort || 7891)}</span></div>
            <div class="about-kv"><span class="dock-k">${lang() === "en" ? "LAN Address" : "局域网地址"}</span><span class="dock-v mono">${esc(sess.lanIP || "—")}</span></div>
            <div class="about-kv"><span class="dock-k">${lang() === "en" ? "Geo Database" : "Geo 分流数据库"}</span><span class="dock-v">${c.geoReady ? t("geo_ready") : t("geo_missing")}</span></div>
            <div class="about-kv"><span class="dock-k">${lang() === "en" ? "Update Status" : "更新状态"}</span><span class="dock-v">${upd.hasUpdate ? `v${esc(String(upd.latest).replace(/^v+/i, ""))}` : (upd.error || (lang() === "en" ? "Up to date" : "已是最新"))}</span></div>
          </div>
        </div>
      </section>

      <section class="panel" style="margin-top:14px">
        <div class="panel-pad">
          <div class="panel-header" style="margin-bottom:10px">
            <span class="panel-title">${t("about_credits")}</span>
          </div>
          <div class="about-credits-list">
            <div class="about-credit-item"><strong>mihomo (Clash.Meta)</strong><span class="muted">Core proxy engine &amp; WireGuard / AmneziaWG / MASQUE / OpenVPN transport</span></div>
            <div class="about-credit-item"><strong>Psiphon Tunnel Core</strong><span class="muted">Resilient multi-protocol circumvention sidecar</span></div>
            <div class="about-credit-item"><strong>Proton VPN &amp; VPN Gate</strong><span class="muted">Free WireGuard guest &amp; public OpenVPN chained exit relays</span></div>
            <div class="about-credit-item"><strong>Natural Earth / world-atlas</strong><span class="muted">1:110m cartographic world boundaries (ISC License)</span></div>
          </div>
        </div>
      </section>
    `;

    document.getElementById("about-check-upd")?.addEventListener("click", () => api("POST", "/api/update/check"));
    document.getElementById("about-apply-upd")?.addEventListener("click", () => api("POST", "/api/update/apply"));
    document.getElementById("about-dl-core")?.addEventListener("click", () => api("POST", "/api/core/download"));
    document.getElementById("about-quit")?.addEventListener("click", () => {
      if (window.confirm(t("quit_confirm"))) api("POST", "/api/quit");
    });
  }

  /* ======================================================================
   * MODALS: Import Subscription / Nodes | Manage Sources | Proton VPN Auth
   * ====================================================================== */
  function closeModal() {
    const root = document.getElementById("modal-root");
    if (root) {
      root.hidden = true;
      root.innerHTML = "";
    }
    app.modal = null;
  }

  function openImportModal() {
    let tab = "url"; // url | text | file | qr
    const root = document.getElementById("modal-root");
    const renderModal = () => {
      root.hidden = false;
      root.innerHTML = `
        <div class="modal-card" role="dialog" aria-modal="true">
          <div class="modal-head">
            <h3 class="modal-title">${t("import_title")}</h3>
            <button type="button" class="btn ghost sm" id="m-close">${icon("close", 18)}</button>
          </div>
          <div class="segmented">
            <button type="button" class="seg-btn${tab === "url" ? " active" : ""}" data-itab="url">${t("import_url_tab")}</button>
            <button type="button" class="seg-btn${tab === "text" ? " active" : ""}" data-itab="text">${t("import_text_tab")}</button>
            <button type="button" class="seg-btn${tab === "file" ? " active" : ""}" data-itab="file">${t("import_file_tab")}</button>
            <button type="button" class="seg-btn${tab === "qr" ? " active" : ""}" data-itab="qr">${t("import_qr_tab")}</button>
          </div>
          <div class="field-grid">
            <div class="field">
              <label class="field-label">${t("sub_name_ph")}</label>
              <input type="text" class="input" id="m-sub-name" placeholder="${t("sub_name_ph")}">
            </div>
            <div class="field">
              <label class="field-label">${t("sub_group_ph")}</label>
              <input type="text" class="input" id="m-sub-group" placeholder="${t("sub_group_ph")}">
            </div>
          </div>
          ${tab === "url" ? `
            <div class="field">
              <label class="field-label">${t("import_url_tab")}</label>
              <input type="url" class="input addr" id="m-sub-url" placeholder="${t("sub_url_ph")}">
            </div>
          ` : tab === "text" ? `
            <div class="field">
              <label class="field-label">${t("import_text_tab")}</label>
              <textarea class="textarea" id="m-sub-text" rows="5" placeholder="${t("import_text_ph")}"></textarea>
            </div>
          ` : `
            <div class="field">
              <label class="field-label">${t(tab === "qr" ? "import_qr_tab" : "import_file_tab")}</label>
              <input type="file" class="input" id="m-sub-file" accept="${tab === "qr" ? "image/*" : ".yaml,.yml,.txt,.conf,.json"}">
            </div>
          `}
          <div class="modal-actions">
            <button type="button" class="btn" id="m-cancel">${t("cancel")}</button>
            <button type="button" class="btn primary" id="m-submit">${t("import_btn")}</button>
          </div>
        </div>
      `;
      root.querySelectorAll("[data-itab]").forEach((b) => b.addEventListener("click", () => { tab = b.dataset.itab; renderModal(); }));
      document.getElementById("m-close")?.addEventListener("click", closeModal);
      document.getElementById("m-cancel")?.addEventListener("click", closeModal);
      document.getElementById("m-submit")?.addEventListener("click", async () => {
        const name = document.getElementById("m-sub-name").value.trim();
        const group = document.getElementById("m-sub-group").value.trim();
        if (tab === "url") {
          await api("POST", "/api/subs/import", { kind: "url", name, group, url: document.getElementById("m-sub-url").value.trim() });
        } else if (tab === "text") {
          await api("POST", "/api/subs/import", { kind: "text", name, group, text: document.getElementById("m-sub-text").value });
        } else {
          const fi = document.getElementById("m-sub-file").files[0];
          if (!fi) { toast("Please select a file", true); return; }
          const fd = new FormData();
          fd.append("kind", tab);
          fd.append("name", name);
          fd.append("group", group);
          fd.append("file", fi);
          await api("POST", "/api/subs/import", fd);
        }
        closeModal();
      });
    };
    app.modal = "import";
    renderModal();
  }

  function openManageSubsModal() {
    const root = document.getElementById("modal-root");
    const sources = app.state?.subs?.sources || [];
    root.hidden = false;
    root.innerHTML = `
      <div class="modal-card" role="dialog" aria-modal="true">
        <div class="modal-head">
          <h3 class="modal-title">${t("manage_subs")}</h3>
          <button type="button" class="btn ghost sm" id="m-close">${icon("close", 18)}</button>
        </div>
        <div class="scroll-list">
          ${sources.map((src) => `
            <div class="list-item">
              <div class="list-item-main">
                <div class="list-item-title">${esc(src.name)} <span class="badge">${src.count || 0}</span></div>
                <div class="list-item-meta">${esc(src.group || src.kind)} · ${esc(src.url || "")}</div>
              </div>
              <div style="display:flex;gap:6px">
                ${src.kind === "url" ? `<button type="button" class="btn sm" data-refetch-sub="${esc(src.id)}">${t("refresh")}</button>` : ""}
                <button type="button" class="btn sm" data-edit-sub="${esc(src.id)}">${t("edit")}</button>
                <button type="button" class="btn sm danger" data-del-sub="${esc(src.id)}">${t("delete")}</button>
              </div>
            </div>
          `).join("") || `<div style="padding:16px" class="muted">${t("no_nodes")}</div>`}
        </div>
        <div class="modal-actions">
          <button type="button" class="btn" id="m-close2">${t("close")}</button>
        </div>
      </div>
    `;
    document.getElementById("m-close")?.addEventListener("click", closeModal);
    document.getElementById("m-close2")?.addEventListener("click", closeModal);
    root.querySelectorAll("[data-refetch-sub]").forEach((b) => b.addEventListener("click", async () => {
      await api("POST", "/api/subs/refresh", { id: b.dataset.refetchSub });
      closeModal();
    }));
    root.querySelectorAll("[data-edit-sub]").forEach((b) => b.addEventListener("click", () => {
      const src = (app.state?.subs?.sources || []).find((x) => x.id === b.dataset.editSub);
      if (src) openEditSubModal(src);
    }));
    root.querySelectorAll("[data-del-sub]").forEach((b) => b.addEventListener("click", async () => {
      await api("DELETE", `/api/subs/${encodeURIComponent(b.dataset.delSub)}`);
      openManageSubsModal();
    }));
  }

  function openEditSubModal(src) {
    const root = document.getElementById("modal-root");
    root.hidden = false;
    root.innerHTML = `
      <div class="modal-card" role="dialog" aria-modal="true">
        <div class="modal-head">
          <h3 class="modal-title">${t("edit")} · ${esc(src.name)}</h3>
          <button type="button" class="btn ghost sm" id="m-close">${icon("close", 18)}</button>
        </div>
        <div class="field">
          <label class="field-label">${t("sub_name_ph")}</label>
          <input type="text" class="input" id="m-edit-name" value="${esc(src.name)}">
        </div>
        <div class="field">
          <label class="field-label">${t("sub_group_ph")}</label>
          <input type="text" class="input" id="m-edit-group" value="${esc(src.group || "")}">
        </div>
        ${src.kind === "url" ? `
          <div class="field">
            <label class="field-label">${t("import_url_tab")}</label>
            <input type="url" class="input addr" id="m-edit-url" value="${esc(src.url || "")}">
          </div>
        ` : ""}
        <div class="modal-actions">
          <button type="button" class="btn" id="m-back-subs">${t("cancel")}</button>
          <button type="button" class="btn primary" id="m-edit-save">${t("save")}</button>
        </div>
      </div>
    `;
    document.getElementById("m-close")?.addEventListener("click", closeModal);
    document.getElementById("m-back-subs")?.addEventListener("click", openManageSubsModal);
    document.getElementById("m-edit-save")?.addEventListener("click", async () => {
      const payload = {
        name: document.getElementById("m-edit-name").value.trim(),
        group: document.getElementById("m-edit-group").value.trim()
      };
      if (src.kind === "url") payload.url = document.getElementById("m-edit-url").value.trim();
      await api("PUT", `/api/subs/${encodeURIComponent(src.id)}`, payload);
      openManageSubsModal();
    });
  }

  function openProtonAuthModal() {
    let tab = "account"; // account | wgconf
    let busy = false;
    const root = document.getElementById("modal-root");
    const pr = app.state?.proton || {};
    const render = () => {
      root.hidden = false;
      root.innerHTML = `
        <div class="modal-card" role="dialog" aria-modal="true">
          <div class="modal-head">
            <h3 class="modal-title">${t("proton_title")}</h3>
            <button type="button" class="btn ghost sm" id="m-close">${icon("close", 18)}</button>
          </div>
          <div class="proton-guest-banner">
            <div style="min-width:0;flex:1">
              <div style="font-weight:650;font-size:13px">${t("proton_guest")}</div>
              <div class="page-subtitle" style="margin:2px 0 0;font-size:12px">${t("proton_guest_hint")}</div>
            </div>
            <button type="button" class="btn sm primary" id="m-pr-guest" ${busy ? "disabled" : ""}>${busy ? t("proton_guest_busy") : t("proton_guest")}</button>
          </div>
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap">
            <div class="segmented">
              <button type="button" class="seg-btn${tab === "account" ? " active" : ""}" data-ptab="account">${t("proton_login")}</button>
              <button type="button" class="seg-btn${tab === "wgconf" ? " active" : ""}" data-ptab="wgconf">${t("proton_import_wg")}</button>
            </div>
            ${pr.loggedIn ? `<button type="button" class="btn sm danger" id="m-pr-logout">${t("proton_logout")}</button>` : ""}
          </div>
          ${tab === "account" ? `
            <div class="field">
              <label class="field-label">${t("proton_username")}</label>
              <input type="text" class="input" id="m-pr-user" autocomplete="username" placeholder="user@proton.me">
            </div>
            <div class="field">
              <label class="field-label">${t("proton_password")}</label>
              <input type="password" class="input" id="m-pr-pass" autocomplete="current-password">
            </div>
            <div class="field">
              <label class="field-label">${t("proton_totp")}</label>
              <input type="text" class="input mono" id="m-pr-totp" inputmode="numeric" maxlength="8" placeholder="123456">
            </div>
          ` : `
            <p class="page-subtitle" style="margin:0">${t("proton_wg_hint")}</p>
            <div class="field">
              <textarea class="textarea mono" id="m-pr-wg" rows="7" placeholder="[Interface]\nPrivateKey = ...\nAddress = 10.2.0.2/32\n\n[Peer]\nPublicKey = ...\nEndpoint = ...:51820"></textarea>
            </div>
            <div>
              <label class="btn sm">
                ${t("proton_choose_conf")}
                <input type="file" id="m-pr-wg-file" accept=".conf,.txt" style="display:none">
              </label>
            </div>
          `}
          <div class="modal-actions">
            <button type="button" class="btn" id="m-cancel">${t("cancel")}</button>
            <button type="button" class="btn primary" id="m-pr-submit" ${busy ? "disabled" : ""}>${tab === "account" ? t("proton_login") : t("proton_import_wg")}</button>
          </div>
        </div>
      `;
      root.querySelectorAll("[data-ptab]").forEach((b) => b.addEventListener("click", () => { tab = b.dataset.ptab; render(); }));
      document.getElementById("m-close")?.addEventListener("click", closeModal);
      document.getElementById("m-cancel")?.addEventListener("click", closeModal);
      document.getElementById("m-pr-guest")?.addEventListener("click", async () => {
        busy = true;
        render();
        try {
          await api("POST", "/api/proton/guest");
          toast(t("saved"));
          closeModal();
        } catch (err) {
          toast(err?.message || String(err), true);
          busy = false;
          render();
        }
      });
      document.getElementById("m-pr-logout")?.addEventListener("click", async () => {
        await api("POST", "/api/proton/logout");
        closeModal();
      });
      document.getElementById("m-pr-wg-file")?.addEventListener("change", async (e) => {
        const f = e.target.files && e.target.files[0];
        if (!f) return;
        const text = await f.text();
        const ta = document.getElementById("m-pr-wg");
        if (ta) ta.value = text;
      });
      document.getElementById("m-pr-submit")?.addEventListener("click", async () => {
        const btn = document.getElementById("m-pr-submit");
        if (btn) btn.disabled = true;
        try {
          if (tab === "account") {
            const username = document.getElementById("m-pr-user").value.trim();
            const password = document.getElementById("m-pr-pass").value;
            const totp = document.getElementById("m-pr-totp").value.trim();
            if (!username || !password) return;
            await api("POST", "/api/proton/login", { username, password, totp });
          } else {
            const content = document.getElementById("m-pr-wg").value.trim();
            if (!content) return;
            await api("POST", "/api/proton/import-wg", { content });
          }
          toast(t("saved"));
          closeModal();
        } catch (err) {
          toast(err?.message || String(err), true);
        } finally {
          if (btn) btn.disabled = false;
        }
      });
    };
    app.modal = "proton";
    render();
  }

  /* ======================================================================
   * BOOTSTRAP, SSE STREAM & KEYBOARD SHORTCUTS (Cmd/Ctrl+1..4, Cmd+, Esc)
   * ====================================================================== */
  function startSSE() {
    if (app.sse) app.sse.close();
    const es = new EventSource("/api/events");
    app.sse = es;
    es.addEventListener("state", (ev) => {
      try {
        onNewState(JSON.parse(ev.data));
      } catch (_) {}
    });
    es.addEventListener("tick", (ev) => {
      try {
        if (!app.state) return;
        const d = JSON.parse(ev.data);
        const sess = app.state.session || (app.state.session = {});
        if (typeof d.downBps === "number") sess.downBps = d.downBps;
        if (typeof d.upBps === "number") sess.upBps = d.upBps;
        if (typeof d.downTotal === "number") sess.downTotal = d.downTotal;
        if (typeof d.upTotal === "number") sess.upTotal = d.upTotal;
        if (Array.isArray(d.downHistory)) sess.downHistory = d.downHistory;
        if (Array.isArray(d.upHistory)) sess.upHistory = d.upHistory;
        if (typeof d.exitPingMS === "number") sess.exitPingMS = d.exitPingMS;
        if (typeof d.connectedAt === "number") app.state.connectedAt = d.connectedAt;
        if (!document.hidden && !window.__xehnOccluded && app.section === "home") {
          patchLiveDOM();
        }
      } catch (_) {}
    });
    es.onerror = () => {
      es.close();
      setTimeout(startSSE, 2000);
    };
  }

  window.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !document.getElementById("modal-root").hidden) {
      closeModal();
      return;
    }
    const mod = e.metaKey || e.ctrlKey;
    if (!mod || e.altKey || e.shiftKey) return;
    if (e.key === "1") { e.preventDefault(); selectSection("home"); }
    else if (e.key === "2") { e.preventDefault(); selectSection("profiles"); }
    else if (e.key === "3") { e.preventDefault(); selectSection("proxy"); }
    else if (e.key === "4" || e.key === ",") { e.preventDefault(); selectSection("settings"); }
    else if (e.key === "5") { e.preventDefault(); selectSection("logs"); }
    else if (e.key === "6") { e.preventDefault(); selectSection("about"); }
  });

  window.addEventListener("resize", () => {
    if (app.ring) app.ring.draw();
    if (app.chart) app.chart.draw();
  });

  if (window.matchMedia) {
    window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", applyTheme);
  }

  document.addEventListener("DOMContentLoaded", async () => {
    const params = new URLSearchParams(window.location.search);
    if (params.get("native") === "1" || window.webkit?.messageHandlers?.xehnBridge) {
      document.documentElement.dataset.nativeShell = "macos";
    }
    document.getElementById("modal-root")?.addEventListener("click", (e) => {
      if (e.target && e.target.id === "modal-root") {
        closeModal();
      }
    });
    renderNav();
    try {
      const s = await api("GET", "/api/state");
      onNewState(s);
    } catch (_) {}
    startSSE();
    window.__xehnSetOccluded = (occluded) => {
      const next = !!occluded;
      if (window.__xehnOccluded === next) return;
      window.__xehnOccluded = next;
      const pause = next || app.section !== "home";
      if (app.ring && app.ring.setPaused) app.ring.setPaused(pause);
      if (app.worldMap && app.worldMap.setPaused) app.worldMap.setPaused(pause);
      if (next && app.worldMap && app.worldMap.releaseCache) app.worldMap.releaseCache();
      if (!next && app.state && app.section === "home") {
        patchLiveDOM();
      }
    };
    app.durationTimer = setInterval(() => {
      if (document.hidden || window.__xehnOccluded) return;
      if (app.state && app.state.phase === "connected") {
        const el = document.getElementById("home-uptime");
        if (el) el.textContent = formatDuration(app.state.connectedAt);
      }
    }, 1000);
  });
})();
