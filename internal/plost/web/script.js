(() => {
  const s = document.currentScript;
  if (!s || !s.src) return;
  if (navigator.webdriver) {
    if (!window.plost) window.plost = window.litestats = { track: function () {} };
    return;
  }
  try {
    const q = new URLSearchParams(location.search);
    const flag = q.get("plost_ignore");
    if (flag === "1" || flag === "0") {
      if (flag === "1") localStorage.setItem("plost:ignore", "1");
      else localStorage.removeItem("plost:ignore");
      q.delete("plost_ignore");
      const rest = q.toString();
      if (typeof history !== "undefined" && typeof history.replaceState === "function") {
        history.replaceState(history.state, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
      }
    }
    if (localStorage.getItem("plost:ignore") === "1") {
      if (!window.plost) window.plost = window.litestats = { track: function () {} };
      return;
    }
  } catch (e) {}
  const domain = s.getAttribute("data-domain");
  const customApi = s.getAttribute("data-api");
  let endpoint, retryEndpoint;
  try {
    endpoint = new URL(customApi || "/api/send", s.src).href;
    retryEndpoint = new URL(customApi || "/e", s.src).href;
  } catch (e) { return; }
  const installed = window.__litestatsTrackers || (window.__litestatsTrackers = Object.create(null));
  const trackerKey = JSON.stringify([endpoint, domain]);
  if (installed[trackerKey]) return;
  installed[trackerKey] = true;
  const trackOutbound = s.getAttribute("data-outbound") !== "false";
  const trackFiles = s.getAttribute("data-file-downloads") !== "false";
  const trackVitals = s.getAttribute("data-vitals") !== "false";
  const trackButtons = s.getAttribute("data-buttons") !== "false";
  const trackForms = s.getAttribute("data-forms") !== "false";
  let trackScroll = false;
  let extrasStarted = false;
  let vitalEndpoint = "";
  try {
    if (!customApi || customApi.charAt(0) === "/") vitalEndpoint = new URL("/api/vital", s.src).href;
  } catch (e) {}
  const visitor = (function () {
    const key = "litestats:visitor-id";
    try {
      const saved = localStorage.getItem(key);
      if (saved && /^[A-Za-z0-9_-]{8,64}$/.test(saved)) return saved;
      const id = window.crypto && typeof window.crypto.randomUUID === "function" ? window.crypto.randomUUID() : "v" + Date.now().toString(36) + Math.random().toString(36).slice(2, 12);
      localStorage.setItem(key, id);
      return id;
    } catch (e) { return ""; }
  })();
  let pageKey = "";
  let lastNotFoundKey = "";
  const entryReferrer = document.referrer;
  function normHost(h) {
    return String(h || "").toLowerCase().replace(/^www\./, "");
  }
  function checkNotFound(key) {
    if (key === lastNotFoundKey) return;
    if (document.documentElement && /404|not found/i.test(document.title)) {
      lastNotFoundKey = key;
      send({ n: "404", p: { path: location.pathname } });
    }
  }
  function beacon(data, url) {
    try { return !!navigator.sendBeacon && navigator.sendBeacon(url, new Blob([JSON.stringify(data)], { type: "text/plain;charset=UTF-8" })); } catch (e) { return false; }
  }
  function retry(data) {
    const viaBeacon = function () { beacon(Object.assign({}, data, { x: "beacon" }), retryEndpoint); };
    try {
      const copy = Object.assign({}, data, { x: "img" });
      let query = JSON.stringify(copy);
      if (query.length > 6000) { copy.t = ""; copy.r = String(copy.r || "").slice(0, 500); copy.u = String(copy.u).slice(0, 2000); query = JSON.stringify(copy); }
      const img = new Image();
      img.onerror = viaBeacon;
      img.src = retryEndpoint + (retryEndpoint.indexOf("?") < 0 ? "?" : "&") + "p=" + encodeURIComponent(query);
    } catch (e) { viaBeacon(); }
  }
  function eventBody(data) {
    const payload = { website: data.d, hostname: location.hostname, screen: data.s, language: data.l, title: data.t, url: data.u, referrer: data.r, v: data.v, i: data.i, w: data.w };
    if (data.n !== "pageview") { payload.name = data.n; if (data.p) payload.data = data.p; }
    return JSON.stringify({ type: "event", payload: payload });
  }
  function deliver(data, attempt) {
    const body = customApi ? JSON.stringify(data) : eventBody(data);
    const plain = function () { if (!beacon(Object.assign({}, data, { x: "beacon" }), retryEndpoint)) retry(data); };
    if (typeof fetch !== "function") { plain(); return; }
    try {
      fetch(endpoint, { method: "POST", body, headers: { "Content-Type": customApi ? "text/plain;charset=UTF-8" : "application/json" }, credentials: "omit", keepalive: true }).then(function (response) {
        if (!extrasStarted && data.n === "pageview" && response.ok && response.headers) {
          const flags = response.headers.get("X-Plost-Collect");
          if (flags) startExtras(flags);
        }
        if (response.status !== 503 || attempt >= 2) return;
        return response.json().then(function (result) {
          if (result && result.error === "event_buffer_full") window.setTimeout(function () { deliver(data, attempt + 1); }, (attempt + 1) * 1000);
        });
      }, function () { retry(data); }).catch(function () {});
    } catch (e) { plain(); }
  }
  function send(payload) {
    if (document.prerendering) return;
    try {
      const data = Object.assign({
        n: "pageview", d: domain, u: location.href, r: entryReferrer, w: innerWidth,
        v: visitor || undefined, t: document.title || "", l: navigator.language || "",
        s: (screen.width && screen.height) ? (screen.width + "x" + screen.height) : "",
        i: Date.now().toString(36) + Math.random().toString(36).slice(2, 10)
      }, payload || {});
      deliver(data, 0);
    } catch (e) {}
  }
  let ready = false;
  let maxScroll = 0;
  let hasScrolled = false;
  let scrollSent = false;
  let scrollPath = location.pathname || "/";
  function updateMaxScroll() {
    if (!trackScroll || document.prerendering) return;
    try {
      const doc = document.documentElement;
      const total = Math.max(1, (doc && doc.scrollHeight) || (document.body && document.body.scrollHeight) || 1);
      const pct = Math.min(100, Math.max(0, Math.round(((window.scrollY + window.innerHeight) / total) * 100)));
      if (pct > maxScroll) maxScroll = pct;
    } catch (e) {}
  }
  function flushScroll() {
    if (!trackScroll || scrollSent || document.prerendering) return;
    if (!hasScrolled && !(window.scrollY > 0)) return;
    updateMaxScroll();
    if (maxScroll < 10) return;
    scrollSent = true;
    send({ n: "Scroll Depth", p: { depth: maxScroll, path: scrollPath } });
  }
  function pageview(force) {
    if (!ready || document.prerendering) return;
    const url = location.href;
    const key = url.split("#")[0];
    if (!force && key === pageKey) return;
    const initial = pageKey === "";
    if (!initial) {
      flushScroll();
      maxScroll = 0;
      hasScrolled = false;
      scrollSent = false;
      scrollPath = location.pathname || "/";
    }
    pageKey = key;
    send({ u: url });
    if (!initial) {
      window.setTimeout(function () {
        if (location.href.split("#")[0] === key) checkNotFound(key);
      }, 50);
    }
  }
  function start() {
    if (ready || document.readyState !== "complete") return;
    ready = true;
    pageview();
    checkNotFound(pageKey);
  }
  function begin() {
    if (document.readyState === "complete") start();
    else document.addEventListener("readystatechange", start);
  }
  if (document.prerendering) document.addEventListener("prerenderingchange", begin, { once: true });
  else begin();
  ["pushState", "replaceState"].forEach(function (name) {
    const original = history[name];
    history[name] = function () { const result = original.apply(this, arguments); pageview(); return result; };
  });
  window.addEventListener("popstate", function () { pageview(); });
  window.addEventListener("pageshow", function (ev) { if (ev.persisted) pageview(true); });
  let lastBtnLabel = "", lastBtnAt = 0;
  if (trackOutbound || trackFiles) document.addEventListener("click", function (ev) {
    const target = ev.target && ev.target.closest ? ev.target : null;
    const a = target ? target.closest("a") : null;
    if (a && a.href) {
      let url;
      try { url = new URL(a.href); } catch (e) { url = null; }
      if (url) {
        if (trackOutbound && url.host && normHost(url.host) !== normHost(location.host)) send({ n: "Outbound Link: Click", p: { url: url.href } });
        if (trackFiles && /\.(pdf|zip|csv|docx?|xlsx?|pptx?|rar|7z|mp4|mp3|dmg|pkg|exe|msi|apk|deb|rpm|tgz|gz|epub)(\?|#|$)/i.test(url.pathname)) send({ n: "File Download", p: { url: url.href } });
      }
    }
  }, true);
  function startExtras(flags) {
    extrasStarted = true;
    const events = flags.includes("e");
    trackScroll = events && s.getAttribute("data-scroll") !== "false";
    if (events && trackButtons) document.addEventListener("click", function (ev) {
      const target = ev.target && ev.target.closest ? ev.target : null;
      if (target) {
        const btn = target.closest("button,[role='button'],input[type='submit'],input[type='button'],a[data-plost-button]");
        if (btn && !btn.disabled && btn.getAttribute("aria-disabled") !== "true") {
          const label = String(btn.getAttribute("data-plost-label") || btn.getAttribute("aria-label") || (btn.tagName === "INPUT" ? btn.value : btn.innerText) || "").replace(/\s+/g, " ").trim().slice(0, 64);
          const now = Date.now();
          if (label && (label !== lastBtnLabel || now - lastBtnAt > 500)) {
            lastBtnLabel = label;
            lastBtnAt = now;
            send({ n: "Button Click", p: { label: label, path: location.pathname || "/" } });
          }
        }
      }
    }, true);
    if (events && trackForms) document.addEventListener("submit", function (ev) {
      const form = ev.target;
      if (!form || form.tagName !== "FORM") return;
      const formName = String(form.getAttribute("data-plost-form") || form.getAttribute("name") || form.getAttribute("id") || location.pathname || "/").replace(/\s+/g, " ").trim().slice(0, 64);
      if (formName) send({ n: "Form Submit", p: { form: formName, path: location.pathname || "/" } });
    }, true);
    if (trackScroll) {
      let scrollTimer = 0;
      window.addEventListener("scroll", function () {
        hasScrolled = true;
        if (scrollTimer) return;
        scrollTimer = window.setTimeout(function () { scrollTimer = 0; updateMaxScroll(); }, 250);
      }, { passive: true });
      document.addEventListener("visibilitychange", function () { if (document.visibilityState === "hidden") flushScroll(); });
      window.addEventListener("pagehide", flushScroll);
    }
    if (flags.includes("v") && trackVitals && vitalEndpoint && typeof PerformanceObserver === "function") {
      try {
        let lcp, inp, cls = 0, clsSeen = false, ttfb, vitalsSent = false;
        const obs = (type, opts, fn) => { try { const o = new PerformanceObserver(l => l.getEntries().forEach(fn)); o.observe(Object.assign({ type, buffered: true }, opts || {})); return o; } catch (e) {} };
        obs("largest-contentful-paint", null, e => { lcp = Math.round(e.startTime); });
        obs("layout-shift", null, e => { if (!e.hadRecentInput) { cls += e.value; clsSeen = true; } });
        obs("event", { durationThreshold: 40 }, e => { if (e.interactionId && (!inp || e.duration > inp)) inp = Math.round(e.duration); });
        const flushVitals = function () {
          if (vitalsSent || document.prerendering) return;
          try {
            const nav = performance.getEntriesByType && performance.getEntriesByType("navigation")[0];
            if (nav && nav.responseStart > 0) ttfb = Math.round(nav.responseStart);
          } catch (e) {}
          if (lcp === undefined && inp === undefined && !clsSeen && ttfb === undefined) return;
          vitalsSent = true;
          const body = JSON.stringify({ d: domain, u: location.href, w: innerWidth, lcp, inp, cls: clsSeen ? Number(cls.toFixed(4)) : undefined, ttfb });
          if (!beacon(JSON.parse(body), vitalEndpoint) && typeof fetch === "function") {
            fetch(vitalEndpoint, { method: "POST", body, headers: { "Content-Type": "text/plain;charset=UTF-8" }, credentials: "omit", keepalive: true }).catch(function () {});
          }
        };
        document.addEventListener("visibilitychange", function () { if (document.visibilityState === "hidden") flushVitals(); });
        window.addEventListener("pagehide", flushVitals);
      } catch (e) {}
    }
  }
  window.plost = window.litestats = {
    track: function (name, props) { send({ n: name, p: props || {} }); },
    visitorId: function () { return visitor; }
  };
})();
