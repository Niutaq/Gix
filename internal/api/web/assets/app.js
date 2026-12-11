(() => {
  const CURRENCIES = ["EUR", "USD", "GBP", "CHF", "AUD", "CAD", "DKK", "NOK", "SEK", "CZK", "HUF", "UAH", "RON", "TRY", "BGN", "ISK", "LEK"];
  const LANGS = [
    { code: "EN", name: "English" },
    { code: "PL", name: "Polski" },
    { code: "DE", name: "Deutsch" },
  ];

  const savedHome = (() => {
    try { return JSON.parse(localStorage.getItem("gix_home_loc") || "null"); } catch { return null; }
  })();

  const state = {
    currency: localStorage.getItem("gix_curr") || "EUR",
    langIdx: Number(localStorage.getItem("gix_lang_idx") || 0) % LANGS.length,
    sort: "DIST",
    query: "",
    chartMode: "SELL",
    historyDays: 7,
    selectedID: null,
    cpOpen: false,
    cpTab: "cost",
    cantors: [],
    rates: {},
    historyPts: [],
    userLoc: savedHome, // { lat, lon, label }
    map: null,
    markers: [],
  };

  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(() => {});
  }

  // Theme toggle
  const savedTheme = localStorage.getItem("gix_theme") || "dark";
  document.documentElement.setAttribute("data-theme", savedTheme);
  document.getElementById("themeBtn").addEventListener("click", () => {
    const next = document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark";
    document.documentElement.setAttribute("data-theme", next);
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

  function esc(str) {
    return String(str ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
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
    bar.innerHTML = CURRENCIES.map(
      (c) => `<button class="curr-btn ${c === state.currency ? "active" : ""}" data-curr="${c}">${c}</button>`
    ).join("");
    bar.querySelectorAll("button").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.currency = btn.dataset.curr;
        localStorage.setItem("gix_curr", state.currency);
        document.getElementById("pairLabel").textContent = `${state.currency}/PLN`;
        document.getElementById("snapCurr").textContent = state.currency;
        renderCurrencies();
        fetchRatesForVisible();
        fetchHistory();
      });
    });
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
      fetchRatesForVisible();
      fetchHistory();
    } catch {
      dot.classList.add("offline");
      document.getElementById("cantorList").innerHTML = `<div class="empty-box">Backend unavailable. Check connection.</div>`;
    }
  }

  async function fetchRatesForVisible() {
    const curr = state.currency;
    await Promise.allSettled(
      state.cantors.slice(0, 32).map(async (c) => {
        try {
          const res = await fetch(`/api/v1/rates?cantor_id=${encodeURIComponent(c.id)}&currency=${encodeURIComponent(curr)}`);
          if (!res.ok) return;
          const r = await res.json();
          if (r && r.buyRate && r.sellRate) state.rates[`${c.id}:${curr}`] = r;
        } catch {}
      })
    );
    renderAll();
  }

  async function fetchHistory() {
    const cid = state.selectedID || 0;
    try {
      const res = await fetch(`/api/v1/history?currency=${encodeURIComponent(state.currency)}&days=${state.historyDays}&cantor_id=${cid}`);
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

    if (vals.length === 0) {
      svg.innerHTML = `<text x="160" y="78" text-anchor="middle" fill="#6b7280" font-size="12">Collecting history…</text>`;
      document.getElementById("chartMin").textContent = "—";
      document.getElementById("chartMax").textContent = "—";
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
    const linePath = coords.map(([x, y], i) => `${i === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
    const areaPath = `${linePath} L${coords[coords.length - 1][0].toFixed(1)},${H} L${coords[0][0].toFixed(1)},${H} Z`;
    const [lx, ly] = coords[coords.length - 1];

    svg.innerHTML = `
      <defs>
        <linearGradient id="gixArea" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="#ffbe14" stop-opacity="0.35" />
          <stop offset="100%" stop-color="#ffbe14" stop-opacity="0.0" />
        </linearGradient>
      </defs>
      <path d="${areaPath}" fill="url(#gixArea)" />
      <path d="${linePath}" fill="none" stroke="#ffbe14" stroke-width="2.4" stroke-linejoin="round" stroke-linecap="round" />
      <circle cx="${lx.toFixed(1)}" cy="${ly.toFixed(1)}" r="4" fill="#ffbe14" />
    `;
    document.getElementById("chartMin").textContent = min.toFixed(3);
    document.getElementById("chartMax").textContent = max.toFixed(3);
    if (vals[0].t) {
      const d = new Date(vals[0].t * 1000);
      document.getElementById("chartStart").textContent = d.toLocaleDateString(undefined, { day: "2-digit", month: "short" });
    }
  }

  function getFilteredItems() {
    const q = state.query.trim().toLowerCase();
    const curr = state.currency;
    const items = state.cantors
      .filter((c) => !q || (c.displayName || "").toLowerCase().includes(q) || (c.address || "").toLowerCase().includes(q))
      .map((c) => {
        const rate = state.rates[`${c.id}:${curr}`] || null;
        const buy = rate ? parseFloat(rate.buyRate) : 0;
        const sell = rate ? parseFloat(rate.sellRate) : 0;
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
    state.selectedID = item.id;
    const notch = document.getElementById("selectedNotch");
    notch.classList.remove("hidden");
    document.getElementById("notchDist").textContent = item.dist !== null ? `${item.dist.toFixed(1)} km` : state.currency;
    document.getElementById("notchName").textContent = item.displayName || item.name;
    document.getElementById("notchAddr").textContent = item.address || "Poland";
    if (state.map && item.latitude && item.longitude) {
      state.map.setView([item.latitude, item.longitude], 14, { animate: true });
    }
    renderAll();
    fetchHistory();
  }

  function renderAll() {
    const items = getFilteredItems();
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

    document.getElementById("snapBestBuy").textContent = bestBuy > 0 ? `${bestBuy.toFixed(3)} zł` : "—";
    document.getElementById("snapBestSell").textContent = bestSell < Infinity ? `${bestSell.toFixed(3)} zł` : "—";
    document.getElementById("snapAvgSpread").textContent = quotes > 0 ? (spreadSum / quotes).toFixed(3) : "—";
    document.getElementById("snapQuotes").textContent = String(quotes);
    document.getElementById("locStatus").textContent = state.userLoc ? `Origin: ${state.userLoc.label}` : "";

    const listEl = document.getElementById("cantorList");
    if (items.length === 0) {
      listEl.innerHTML = `<div class="empty-box">No cantors match your search.</div>`;
    } else {
      listEl.innerHTML = items
        .map((c) => {
          const isBestBuy = bestBuy > 0 && Math.abs(c.buy - bestBuy) < 0.0006;
          const isBestSell = bestSell < Infinity && Math.abs(c.sell - bestSell) < 0.0006;
          const sel = c.id === state.selectedID ? "selected" : "";
          const distStr = c.dist !== null ? `${c.dist.toFixed(1)} km · ` : "";
          const buyStr = c.buy > 0 ? `${c.buy.toFixed(3)} zł` : "—";
          const sellStr = c.sell > 0 ? `${c.sell.toFixed(3)} zł` : "—";
          const spStr = c.buy > 0 && c.sell > 0 ? (c.sell - c.buy).toFixed(3) : "—";
          return `
            <article class="cantor-card ${sel}" data-id="${c.id}">
              <div class="cantor-info">
                <div class="cantor-name">${esc(c.displayName || c.name)}</div>
                <div class="cantor-sub">${esc(distStr)}${esc(c.address || "Poland")}</div>
              </div>
              <div class="cantor-rates">
                <div class="rate-cell ${isBestBuy ? "best" : ""}"><span class="rl">Buy</span><span class="rv">${buyStr}</span></div>
                <div class="rate-cell ${isBestSell ? "best" : ""}"><span class="rl">Sell</span><span class="rv">${sellStr}</span></div>
                <div class="rate-cell spread"><span class="rl">Spread</span><span class="rv">${spStr}</span></div>
              </div>
            </article>`;
        })
        .join("");

      listEl.querySelectorAll(".cantor-card").forEach((el) => {
        el.addEventListener("click", () => {
          const id = Number(el.dataset.id);
          const found = items.find((x) => x.id === id);
          if (found) selectCantor(found);
        });
      });
    }

    if (state.map && typeof L !== "undefined") {
      state.markers.forEach((m) => m.remove());
      state.markers = [];
      for (const c of items) {
        if (!c.latitude || !c.longitude) continue;
        const isTop = (bestBuy > 0 && Math.abs(c.buy - bestBuy) < 0.0006) || (bestSell < Infinity && Math.abs(c.sell - bestSell) < 0.0006);
        const rateInfo = c.buy > 0 && c.sell > 0
          ? `<br/><b>${esc(state.currency)}</b>: Buy ${c.buy.toFixed(3)} · Sell ${c.sell.toFixed(3)}`
          : `<br/><i>${esc(state.currency)}: fetching…</i>`;
        const distInfo = c.dist !== null ? `<br/><b>${c.dist.toFixed(1)} km</b>` : "";
        const m = L.circleMarker([c.latitude, c.longitude], {
          radius: isTop ? 8 : 6,
          color: "#111318",
          weight: 2,
          fillColor: isTop ? "#ffbe14" : "#8b92a6",
          fillOpacity: 0.95,
        })
          .bindPopup(`<strong>${isTop ? "★ " : ""}${esc(c.displayName)}</strong>${rateInfo}${distInfo}<br/><small>${esc(c.address || "")}</small>`)
          .on("click", () => selectCantor(c))
          .addTo(state.map);
        state.markers.push(m);
      }
    }
  }

  // GPS & Home City
  function locateGPS() {
    const status = document.getElementById("locStatus");
    if (!("geolocation" in navigator)) {
      status.textContent = "GPS unsupported";
      return;
    }
    status.textContent = "Locating GPS…";
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        state.userLoc = { lat: pos.coords.latitude, lon: pos.coords.longitude, label: `GPS (±${Math.round(pos.coords.accuracy)} m)` };
        if (state.map) state.map.setView([state.userLoc.lat, state.userLoc.lon], 12, { animate: true });
        renderAll();
      },
      () => {
        status.textContent = "GPS unavailable (set Home city in Control Panel → Geo)";
      },
      { enableHighAccuracy: true, timeout: 8000 }
    );
  }

  document.getElementById("homeCityForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const city = document.getElementById("homeCityInput").value.trim();
    const msg = document.getElementById("homeCityMsg");
    if (!city) return;
    msg.textContent = `Geocoding ${city}…`;
    try {
      const res = await fetch(`https://nominatim.openstreetmap.org/search?q=${encodeURIComponent(city)}&format=json&limit=1&countrycodes=pl`);
      const data = await res.json();
      if (!Array.isArray(data) || !data[0]) {
        msg.textContent = `City not found in Poland: ${city}`;
        return;
      }
      state.userLoc = { lat: parseFloat(data[0].lat), lon: parseFloat(data[0].lon), label: city };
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
    if (!q) { locateGPS(); return; }
    renderAll();
    try {
      const res = await fetch(`https://nominatim.openstreetmap.org/search?q=${encodeURIComponent(q)}&format=json&limit=1&countrycodes=pl`);
      const geo = await res.json();
      if (state.map && Array.isArray(geo) && geo[0]) {
        state.map.setView([parseFloat(geo[0].lat), parseFloat(geo[0].lon)], 12, { animate: true });
      }
    } catch {}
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
      state.historyDays = Number(b.dataset.days);
      document.getElementById("tfBar").querySelectorAll("button").forEach((x) => x.classList.toggle("active", x === b));
      fetchHistory();
    });
  });
  document.getElementById("mobileMapToggle").addEventListener("click", () => {
    const mp = document.getElementById("mapPane");
    mp.classList.toggle("mobile-hidden");
    if (!mp.classList.contains("mobile-hidden") && state.map) setTimeout(() => state.map.invalidateSize(), 150);
  });

  // Control Panel right-rail switch (matches desktop Gio!)
  async function loadCostManagement() {
    const el = document.getElementById("cpTabCost");
    el.innerHTML = `<p class="cp-muted">Loading Cost Management…</p>`;
    try {
      const [finRes, flowRes] = await Promise.all([fetch("/api/v1/finops"), fetch("/api/v1/finops/flow")]);
      const fin = finRes.ok ? await finRes.json() : {};
      const flow = flowRes.ok ? await flowRes.json() : {};
      const breakdown = fin.service_breakdown || {};
      const catRows = Object.entries(breakdown)
        .map(([k, v]) => `<div class="bar-head"><span>${esc(k)}</span><strong>$${esc(v)}</strong></div>`)
        .join("");
      const edges = Array.isArray(flow.edges) ? flow.edges : [];
      const maxUsd = edges.reduce((m, e) => Math.max(m, e.usd || 0), 0.0001);
      const flowBars = edges
        .slice(0, 6)
        .map((e) => {
          const pct = Math.max(6, Math.min(100, ((e.usd || 0) / maxUsd) * 100));
          return `
            <div class="bar-item">
              <div class="bar-head"><span>${esc(e.category)} · ${esc(e.source)}</span><strong>$${(e.usd || 0).toFixed(4)}</strong></div>
              <div class="bar-track"><div class="bar-fill" style="width:${pct}%"></div></div>
            </div>`;
        })
        .join("");

      el.innerHTML = `
        <div><div class="cp-kpi">$${esc(fin.real_spend_24h_usd || "0.0000")}</div><div class="cp-sub">24H Burn Rate</div></div>
        <div class="cp-kv">
          Governance: <strong>${fin.is_governance_active ? "Active ($0.05/day)" : "Off"}</strong><br/>
          Breaker: <strong>${(fin.blocked_providers || []).length ? `Throttled (${fin.blocked_providers.length})` : "HEALTHY"}</strong><br/>
          Scrapes: <strong>${esc(fin.total_scrapes ?? 0)}</strong>
        </div>
        <div class="cp-section-lbl">FOCUS 1.0 CATEGORIES (24H)</div>
        ${catRows || '<p class="cp-muted">No scrape events yet.</p>'}
        <div class="cp-section-lbl">CLUSTER & FOCUS COST FLOW</div>
        ${flowBars || '<p class="cp-muted">Local Mode · App Unit Estimator (FOCUS)</p>'}
      `;
    } catch {
      el.innerHTML = `<p class="cp-muted">Could not load Cost Management data.</p>`;
    }
  }

  function setControlPanel(open) {
    state.cpOpen = open;
    document.getElementById("analysisView").classList.toggle("hidden", open);
    document.getElementById("cpView").classList.toggle("hidden", !open);
    if (open) {
      loadCostManagement();
      document.getElementById("debugInfo").textContent = JSON.stringify(
        { currency: state.currency, cantors: state.cantors.length, location: state.userLoc || "none", theme: document.documentElement.getAttribute("data-theme") },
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
  fetchCantors();
  setInterval(fetchRatesForVisible, 30000);
})();
