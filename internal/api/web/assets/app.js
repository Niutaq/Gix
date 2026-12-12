(() => {
  const CURRENCIES = ["EUR", "USD", "GBP", "CHF", "AUD", "CAD", "DKK", "NOK", "SEK", "CZK", "HUF", "UAH", "RON", "TRY", "BGN", "ISK", "LEK"];
  const ALLOWED_DAYS = new Set([1, 7, 30]);
  const LANGS = [
    { code: "EN", name: "English" },
    { code: "PL", name: "Polski" },
    { code: "DE", name: "Deutsch" },
  ];

  function safeCurrency(val) {
    return CURRENCIES.includes(val) ? val : "EUR";
  }

  function safeDays(val) {
    const n = Number(val);
    return ALLOWED_DAYS.has(n) ? n : 7;
  }

  function safeCantorId(val) {
    const n = Number(val);
    return Number.isInteger(n) && n > 0 ? n : 0;
  }

  const savedHome = (() => {
    try {
      return JSON.parse(localStorage.getItem("gix_home_loc") || "null");
    } catch {
      return null;
    }
  })();

  const state = {
    currency: safeCurrency(localStorage.getItem("gix_curr") || "EUR"),
    langIdx: Number(localStorage.getItem("gix_lang_idx") || 0) % LANGS.length,
    sort: "DIST",
    query: "",
    chartMode: "SELL",
    historyDays: 7,
    selectedID: 0,
    cpOpen: false,
    cpTab: "cost",
    cantors: [],
    rates: new Map(),
    historyPts: [],
    userLoc: savedHome,
    map: null,
    markers: [],
  };

  if ("serviceWorker" in navigator) {
    void navigator.serviceWorker.register("/sw.js").catch(() => {});
  }

  // Theme toggle
  const savedTheme = localStorage.getItem("gix_theme") || "dark";
  document.documentElement.dataset.theme = savedTheme;
  document.getElementById("themeBtn").addEventListener("click", () => {
    const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
    document.documentElement.dataset.theme = next;
    localStorage.setItem("gix_theme", next);
  });

  // Language quick switcher
  function syncLangBtn() {
    const l = LANGS[state.langIdx];
    document.getElementById("langCode").textContent = l.code;
    document.getElementById("langName").textContent = l.name;
  }
  syncLangBtn();
  document.getElementById("langBtn").addEventListener("click", () => {
    state.langIdx = (state.langIdx + 1) % LANGS.length;
    localStorage.setItem("gix_lang_idx", String(state.langIdx));
    syncLangBtn();
  });

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function svgEl(tag, attrs) {
    const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(attrs)) {
      node.setAttribute(k, String(v));
    }
    return node;
  }

  function haversineKm(lat1, lon1, lat2, lon2) {
    const r = (d) => (d * Math.PI) / 180;
    const a = Math.sin(r(lat2 - lat1) / 2) ** 2 + Math.cos(r(lat1)) * Math.cos(r(lat2)) * Math.sin(r(lon2 - lon1) / 2) ** 2;
    return 2 * 6371 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
  }

  function initMap() {
    if (typeof L === "undefined") return;
    const center = state.userLoc ? [state.userLoc.lat, state.userLoc.lon] : [52.2297, 21.0122];
    state.map = L.map("map", { zoomControl: true }).setView(center, state.userLoc ? 12 : 6);
    L.tileLayer("https://tile.openstreetmap.org/{z}/{x}/{y}.png", {
      maxZoom: 19,
      attribution: "&copy; OpenStreetMap",
    }).addTo(state.map);
  }

  function renderCurrencies() {
    const bar = document.getElementById("currencyBar");
    bar.replaceChildren();
    for (const c of CURRENCIES) {
      const btn = el("button", `curr-btn${c === state.currency ? " active" : ""}`, c);
      btn.dataset.curr = c;
      btn.addEventListener("click", () => {
        state.currency = safeCurrency(c);
        localStorage.setItem("gix_curr", state.currency);
        document.getElementById("pairLabel").textContent = `${state.currency}/PLN`;
        document.getElementById("snapCurr").textContent = state.currency;
        renderCurrencies();
        void fetchRatesForVisible();
        void fetchHistory();
      });
      bar.appendChild(btn);
    }
  }

  async function fetchCantors() {
    const dot = document.getElementById("liveDot");
    try {
      const res = await fetch("/api/v1/cantors");
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      state.cantors = Array.isArray(data) ? data : [];
      dot.classList.remove("offline");
      renderAll();
      void fetchRatesForVisible();
      void fetchHistory();
    } catch {
      dot.classList.add("offline");
      const listEl = document.getElementById("cantorList");
      listEl.replaceChildren(el("div", "empty-box", "Backend unavailable. Check connection."));
    }
  }

  async function fetchRatesForVisible() {
    const curr = safeCurrency(state.currency);
    await Promise.allSettled(
      state.cantors.slice(0, 32).map(async (c) => {
        const cid = safeCantorId(c.id);
        if (!cid) return;
        try {
          const params = new URLSearchParams({ cantor_id: String(cid), currency: curr });
          const res = await fetch(`/api/v1/rates?${params.toString()}`);
          if (!res.ok) return;
          const r = await res.json();
          if (r?.buyRate && r?.sellRate) {
            state.rates.set(`${cid}:${curr}`, r);
          }
        } catch {
          // Ignore transient per-cantor rate failures
        }
      })
    );
    renderAll();
  }

  async function fetchHistory() {
    const cid = safeCantorId(state.selectedID);
    const curr = safeCurrency(state.currency);
    const days = safeDays(state.historyDays);
    try {
      const params = new URLSearchParams({
        currency: curr,
        days: String(days),
        cantor_id: String(cid),
      });
      const res = await fetch(`/api/v1/history?${params.toString()}`);
      if (!res.ok) return;
      const data = await res.json();
      state.historyPts = Array.isArray(data?.points) ? data.points : [];
      renderChart();
    } catch {
      state.historyPts = [];
      renderChart();
    }
  }

  function renderChart() {
    const svg = document.getElementById("trendSvg");
    const vals = state.historyPts
      .map((p) => ({
        t: p.time || 0,
        v: (state.chartMode === "BUY" ? p.buyRate : p.sellRate) / 1000,
      }))
      .filter((p) => p.v > 0);

    document.getElementById("snapHistPts").textContent = String(vals.length);
    document.getElementById("snapHint").textContent =
      vals.length < 2 ? "Limited rate history for the selected period." : "";

    svg.replaceChildren();
    if (vals.length === 0) {
      const txt = svgEl("text", { x: 160, y: 78, "text-anchor": "middle", fill: "#6b7280", "font-size": 12 });
      txt.textContent = "Collecting history...";
      svg.appendChild(txt);
      document.getElementById("chartMin").textContent = "-";
      document.getElementById("chartMax").textContent = "-";
      return;
    }

    const series = vals.length === 1 ? [vals[0], vals[0]] : vals;
    const min = Math.min(...series.map((p) => p.v));
    const max = Math.max(...series.map((p) => p.v));
    const span = max - min || 0.01;
    const padY = 18;
    const W = 320;
    const H = 150;

    const coords = series.map((p, i) => {
      const x = (i / (series.length - 1)) * (W - 16) + 8;
      const y = H - padY - ((p.v - min) / span) * (H - padY * 2);
      return [x, y];
    });
    const lastCoord = coords.at(-1);
    const linePath = coords.map(([x, y], i) => `${i === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
    const areaPath = `${linePath} L${lastCoord[0].toFixed(1)},${H} L${coords[0][0].toFixed(1)},${H} Z`;

    const defs = svgEl("defs", {});
    const grad = svgEl("linearGradient", { id: "gixArea", x1: 0, y1: 0, x2: 0, y2: 1 });
    grad.appendChild(svgEl("stop", { offset: "0%", "stop-color": "#ffbe14", "stop-opacity": "0.35" }));
    grad.appendChild(svgEl("stop", { offset: "100%", "stop-color": "#ffbe14", "stop-opacity": "0.0" }));
    defs.appendChild(grad);
    svg.appendChild(defs);
    svg.appendChild(svgEl("path", { d: areaPath, fill: "url(#gixArea)" }));
    svg.appendChild(svgEl("path", { d: linePath, fill: "none", stroke: "#ffbe14", "stroke-width": "2.4", "stroke-linejoin": "round", "stroke-linecap": "round" }));
    svg.appendChild(svgEl("circle", { cx: lastCoord[0].toFixed(1), cy: lastCoord[1].toFixed(1), r: "4", fill: "#ffbe14" }));

    document.getElementById("chartMin").textContent = min.toFixed(3);
    document.getElementById("chartMax").textContent = max.toFixed(3);
    if (vals[0].t) {
      const d = new Date(vals[0].t * 1000);
      document.getElementById("chartStart").textContent = d.toLocaleDateString(undefined, { day: "2-digit", month: "short" });
    }
  }

  function getFilteredItems() {
    const q = state.query.trim().toLowerCase();
    const curr = safeCurrency(state.currency);
    const items = state.cantors
      .filter((c) => !q || (c.displayName || "").toLowerCase().includes(q) || (c.address || "").toLowerCase().includes(q))
      .map((c) => {
        const cid = safeCantorId(c.id);
        const rate = state.rates.get(`${cid}:${curr}`) || null;
        const buy = rate ? Number.parseFloat(rate.buyRate) : 0;
        const sell = rate ? Number.parseFloat(rate.sellRate) : 0;
        const dist =
          state.userLoc && c.latitude && c.longitude
            ? haversineKm(state.userLoc.lat, state.userLoc.lon, c.latitude, c.longitude)
            : null;
        return { ...c, buy, sell, dist };
      });

    items.sort((a, b) => {
      if (state.sort === "BUY") return (b.buy || 0) - (a.buy || 0);
      if (state.sort === "SELL") return (a.sell || 9999) - (b.sell || 9999);
      if (state.sort === "DIST") return (a.dist ?? 99999) - (b.dist ?? 99999);
      return (a.displayName || "").localeCompare(b.displayName || "");
    });
    return items;
  }

  function selectCantor(item) {
    state.selectedID = safeCantorId(item.id);
    const notch = document.getElementById("selectedNotch");
    notch.classList.remove("hidden");
    document.getElementById("notchDist").textContent = item.dist !== null ? `${item.dist.toFixed(1)} km` : state.currency;
    document.getElementById("notchName").textContent = item.displayName || item.name || "";
    document.getElementById("notchAddr").textContent = item.address || "Poland";
    if (state.map && item.latitude && item.longitude) {
      state.map.setView([item.latitude, item.longitude], 14, { animate: true });
    }
    renderAll();
    void fetchHistory();
  }

  function computeMarketSnapshot(items) {
    let bestBuy = 0;
    let bestSell = Infinity;
    let spreadSum = 0;
    let quotes = 0;
    for (const it of items) {
      if (it.buy > 0 && it.sell > 0) {
        quotes++;
        spreadSum += it.sell - it.buy;
        if (it.buy > bestBuy) bestBuy = it.buy;
        if (it.sell < bestSell) bestSell = it.sell;
      }
    }
    return { bestBuy, bestSell, avgSpread: quotes > 0 ? spreadSum / quotes : 0, quotes };
  }

  function buildRateCell(label, value, extraClass) {
    const cell = el("div", `rate-cell${extraClass ? ` ${extraClass}` : ""}`);
    cell.appendChild(el("span", "rl", label));
    cell.appendChild(el("span", "rv", value));
    return cell;
  }

  function buildCantorCard(c, snap) {
    const isBestBuy = snap.bestBuy > 0 && Math.abs(c.buy - snap.bestBuy) < 0.0006;
    const isBestSell = snap.bestSell < Infinity && Math.abs(c.sell - snap.bestSell) < 0.0006;
    const card = el("article", `cantor-card${c.id === state.selectedID ? " selected" : ""}`);
    card.dataset.id = String(c.id);

    const info = el("div", "cantor-info");
    info.appendChild(el("div", "cantor-name", c.displayName || c.name || ""));
    const distPrefix = c.dist !== null ? `${c.dist.toFixed(1)} km · ` : "";
    info.appendChild(el("div", "cantor-sub", `${distPrefix}${c.address || "Poland"}`));

    const rates = el("div", "cantor-rates");
    rates.appendChild(buildRateCell("Buy", c.buy > 0 ? `${c.buy.toFixed(3)} zł` : "-", isBestBuy ? "best" : ""));
    rates.appendChild(buildRateCell("Sell", c.sell > 0 ? `${c.sell.toFixed(3)} zł` : "-", isBestSell ? "best" : ""));
    const spStr = c.buy > 0 && c.sell > 0 ? (c.sell - c.buy).toFixed(3) : "-";
    rates.appendChild(buildRateCell("Spread", spStr, "spread"));

    card.appendChild(info);
    card.appendChild(rates);
    card.addEventListener("click", () => selectCantor(c));
    return card;
  }

  function renderCantorList(items, snap) {
    const listEl = document.getElementById("cantorList");
    if (items.length === 0) {
      listEl.replaceChildren(el("div", "empty-box", "No cantors match your search."));
      return;
    }
    const frag = document.createDocumentFragment();
    for (const c of items) {
      frag.appendChild(buildCantorCard(c, snap));
    }
    listEl.replaceChildren(frag);
  }

  function buildPopupNode(c, isTop) {
    const wrap = el("div", "");
    wrap.appendChild(el("strong", "", `${isTop ? "★ " : ""}${c.displayName || c.name || ""}`));
    wrap.appendChild(document.createElement("br"));
    if (c.buy > 0 && c.sell > 0) {
      wrap.appendChild(el("b", "", `${state.currency}: `));
      wrap.appendChild(document.createTextNode(`Buy ${c.buy.toFixed(3)} · Sell ${c.sell.toFixed(3)}`));
    } else {
      wrap.appendChild(el("i", "", `${state.currency}: fetching...`));
    }
    if (c.dist !== null) {
      wrap.appendChild(document.createElement("br"));
      wrap.appendChild(el("b", "", `${c.dist.toFixed(1)} km`));
    }
    if (c.address) {
      wrap.appendChild(document.createElement("br"));
      wrap.appendChild(el("small", "", c.address));
    }
    return wrap;
  }

  function renderMapMarkers(items, snap) {
    if (!state.map || typeof L === "undefined") return;
    for (const m of state.markers) {
      m.remove();
    }
    state.markers = [];
    for (const c of items) {
      if (!c.latitude || !c.longitude) continue;
      const isTop =
        (snap.bestBuy > 0 && Math.abs(c.buy - snap.bestBuy) < 0.0006) ||
        (snap.bestSell < Infinity && Math.abs(c.sell - snap.bestSell) < 0.0006);
      const marker = L.circleMarker([c.latitude, c.longitude], {
        radius: isTop ? 8 : 6,
        color: "#111318",
        weight: 2,
        fillColor: isTop ? "#ffbe14" : "#8b92a6",
        fillOpacity: 0.95,
      })
        .bindPopup(buildPopupNode(c, isTop))
        .on("click", () => selectCantor(c))
        .addTo(state.map);
      state.markers.push(marker);
    }
  }

  function renderAll() {
    const items = getFilteredItems();
    const snap = computeMarketSnapshot(items);

    document.getElementById("snapBestBuy").textContent = snap.bestBuy > 0 ? `${snap.bestBuy.toFixed(3)} zł` : "-";
    document.getElementById("snapBestSell").textContent = snap.bestSell < Infinity ? `${snap.bestSell.toFixed(3)} zł` : "-";
    document.getElementById("snapAvgSpread").textContent = snap.quotes > 0 ? snap.avgSpread.toFixed(3) : "-";
    document.getElementById("snapQuotes").textContent = String(snap.quotes);
    document.getElementById("locStatus").textContent = state.userLoc ? `Origin: ${state.userLoc.label}` : "";

    renderCantorList(items, snap);
    renderMapMarkers(items, snap);
  }

  // GPS & Home City
  function locateGPS() {
    const status = document.getElementById("locStatus");
    if (!("geolocation" in navigator)) {
      status.textContent = "GPS unsupported";
      return;
    }
    status.textContent = "Locating GPS...";
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        state.userLoc = {
          lat: pos.coords.latitude,
          lon: pos.coords.longitude,
          label: `GPS (±${Math.round(pos.coords.accuracy)} m)`,
        };
        if (state.map) state.map.setView([state.userLoc.lat, state.userLoc.lon], 12, { animate: true });
        renderAll();
      },
      () => {
        status.textContent = "GPS unavailable (set Home city in Control Panel -> Geo)";
      },
      { enableHighAccuracy: true, timeout: 8000 }
    );
  }

  document.getElementById("homeCityForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const city = document.getElementById("homeCityInput").value.trim();
    const msg = document.getElementById("homeCityMsg");
    if (!city) return;
    msg.textContent = `Geocoding ${city}...`;
    try {
      const params = new URLSearchParams({ q: city, format: "json", limit: "1", countrycodes: "pl" });
      const res = await fetch(`https://nominatim.openstreetmap.org/search?${params.toString()}`);
      const data = await res.json();
      if (!Array.isArray(data) || !data[0]) {
        msg.textContent = `City not found in Poland: ${city}`;
        return;
      }
      state.userLoc = {
        lat: Number.parseFloat(data[0].lat),
        lon: Number.parseFloat(data[0].lon),
        label: city,
      };
      localStorage.setItem("gix_home_loc", JSON.stringify(state.userLoc));
      msg.textContent = `Saved: ${city} (${state.userLoc.lat.toFixed(4)}, ${state.userLoc.lon.toFixed(4)})`;
      if (state.map) state.map.setView([state.userLoc.lat, state.userLoc.lon], 12, { animate: true });
      renderAll();
    } catch {
      msg.textContent = "Geocoding failed.";
    }
  });
  document.getElementById("useGpsBtn").addEventListener("click", locateGPS);

  // Search, Sort, Chart controls
  document.getElementById("searchInput").addEventListener("input", (e) => {
    state.query = e.target.value;
    document.getElementById("locateBtn").textContent = state.query.trim() ? "Search" : "Locate";
    renderAll();
  });
  document.getElementById("searchForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const q = state.query.trim();
    if (!q) {
      locateGPS();
      return;
    }
    renderAll();
    try {
      const params = new URLSearchParams({ q, format: "json", limit: "1", countrycodes: "pl" });
      const res = await fetch(`https://nominatim.openstreetmap.org/search?${params.toString()}`);
      const geo = await res.json();
      if (state.map && Array.isArray(geo) && geo[0]) {
        state.map.setView([Number.parseFloat(geo[0].lat), Number.parseFloat(geo[0].lon)], 12, { animate: true });
      }
    } catch {
      // Ignore transient search geocode error
    }
  });
  document.getElementById("sortBar").querySelectorAll("button").forEach((b) => {
    b.addEventListener("click", () => {
      state.sort = b.dataset.sort;
      document.getElementById("sortBar").querySelectorAll("button").forEach((x) => x.classList.toggle("active", x === b));
      renderAll();
    });
  });
  document.getElementById("modeBar").querySelectorAll("button").forEach((b) => {
    b.addEventListener("click", () => {
      state.chartMode = b.dataset.mode;
      document.getElementById("modeBar").querySelectorAll("button").forEach((x) => x.classList.toggle("active", x === b));
      renderChart();
    });
  });
  document.getElementById("tfBar").querySelectorAll("button").forEach((b) => {
    b.addEventListener("click", () => {
      state.historyDays = safeDays(b.dataset.days);
      document.getElementById("tfBar").querySelectorAll("button").forEach((x) => x.classList.toggle("active", x === b));
      void fetchHistory();
    });
  });
  document.getElementById("mobileMapToggle").addEventListener("click", () => {
    const mp = document.getElementById("mapPane");
    mp.classList.toggle("mobile-hidden");
    if (!mp.classList.contains("mobile-hidden") && state.map) {
      setTimeout(() => state.map.invalidateSize(), 150);
    }
  });

  function buildKvLine(label, value) {
    const line = el("div", "");
    line.appendChild(document.createTextNode(`${label}: `));
    line.appendChild(el("strong", "", value));
    return line;
  }

  // Control Panel right-rail switch
  async function loadCostManagement() {
    const container = document.getElementById("cpTabCost");
    container.replaceChildren(el("p", "cp-muted", "Loading Cost Management..."));
    try {
      const [finRes, flowRes] = await Promise.all([fetch("/api/v1/finops"), fetch("/api/v1/finops/flow")]);
      const fin = finRes.ok ? await finRes.json() : {};
      const flow = flowRes.ok ? await flowRes.json() : {};
      const frag = document.createDocumentFragment();

      const kpiWrap = el("div", "");
      kpiWrap.appendChild(el("div", "cp-kpi", `$${fin.real_spend_24h_usd || "0.0000"}`));
      kpiWrap.appendChild(el("div", "cp-sub", "24H Burn Rate"));
      frag.appendChild(kpiWrap);

      const kv = el("div", "cp-kv");
      kv.appendChild(buildKvLine("Governance", fin.is_governance_active ? "Active ($0.05/day)" : "Off"));
      const blockedCount = Array.isArray(fin.blocked_providers) ? fin.blocked_providers.length : 0;
      kv.appendChild(buildKvLine("Breaker", blockedCount ? `Throttled (${blockedCount})` : "HEALTHY"));
      kv.appendChild(buildKvLine("Scrapes", String(fin.total_scrapes ?? 0)));
      frag.appendChild(kv);

      frag.appendChild(el("div", "cp-section-lbl", "FOCUS 1.0 CATEGORIES (24H)"));
      const breakdown = fin.service_breakdown || {};
      const entries = Object.entries(breakdown);
      if (entries.length === 0) {
        frag.appendChild(el("p", "cp-muted", "No scrape events yet."));
      } else {
        for (const [k, v] of entries) {
          const row = el("div", "bar-head");
          row.appendChild(el("span", "", k));
          row.appendChild(el("strong", "", `$${v}`));
          frag.appendChild(row);
        }
      }

      frag.appendChild(el("div", "cp-section-lbl", "CLUSTER & FOCUS COST FLOW"));
      const edges = Array.isArray(flow.edges) ? flow.edges : [];
      if (edges.length === 0) {
        frag.appendChild(el("p", "cp-muted", "FOCUS App Estimator · Active"));
      } else {
        const maxUsd = edges.reduce((m, e) => Math.max(m, e.usd || 0), 0.0001);
        for (const edge of edges.slice(0, 6)) {
          const pct = Math.max(6, Math.min(100, ((edge.usd || 0) / maxUsd) * 100));
          const item = el("div", "bar-item");
          const head = el("div", "bar-head");
          head.appendChild(el("span", "", `${edge.category} · ${edge.source}`));
          head.appendChild(el("strong", "", `$${(edge.usd || 0).toFixed(4)}`));
          const track = el("div", "bar-track");
          const fill = el("div", "bar-fill");
          fill.style.width = `${pct}%`;
          track.appendChild(fill);
          item.appendChild(head);
          item.appendChild(track);
          frag.appendChild(item);
        }
      }
      container.replaceChildren(frag);
    } catch {
      container.replaceChildren(el("p", "cp-muted", "Could not load Cost Management data."));
    }
  }

  function setControlPanel(open) {
    state.cpOpen = open;
    document.getElementById("analysisView").classList.toggle("hidden", open);
    document.getElementById("cpView").classList.toggle("hidden", !open);
    if (open) {
      void loadCostManagement();
      document.getElementById("debugInfo").textContent = JSON.stringify(
        {
          currency: state.currency,
          cantors: state.cantors.length,
          location: state.userLoc || "none",
          theme: document.documentElement.dataset.theme,
        },
        null,
        2
      );
    }
  }
  document.getElementById("cpToggleBtn").addEventListener("click", () => setControlPanel(!state.cpOpen));
  document.getElementById("cpCloseBtn").addEventListener("click", () => setControlPanel(false));
  document.getElementById("cpTabs").querySelectorAll("button").forEach((b) => {
    b.addEventListener("click", () => {
      state.cpTab = b.dataset.tab;
      document.getElementById("cpTabs").querySelectorAll("button").forEach((x) => x.classList.toggle("active", x === b));
      document.getElementById("cpTabCost").classList.toggle("hidden", state.cpTab !== "cost");
      document.getElementById("cpTabGeo").classList.toggle("hidden", state.cpTab !== "geo");
      document.getElementById("cpTabDebug").classList.toggle("hidden", state.cpTab !== "debug");
    });
  });

  if (state.userLoc?.label) {
    document.getElementById("homeCityInput").value = state.userLoc.label;
  }

  initMap();
  renderCurrencies();
  void fetchCantors();
  setInterval(() => {
    void fetchRatesForVisible();
  }, 30000);
})();
