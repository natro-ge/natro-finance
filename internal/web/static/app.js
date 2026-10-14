// Dashboard behaviour: page navigation (htmx boost), the menu drawer, custom
// dropdowns, bulk selection and the charts.
(function () {
  "use strict";

  const sprite = function () {
    const m = document.querySelector('meta[name="sprite"]');
    return m ? m.content : "/static/icons.svg";
  };
  const svg = function (id, cls) {
    return '<svg class="ico' + (cls ? " " + cls : "") + '" aria-hidden="true"><use href="' + sprite() + "#" + id + '"></use></svg>';
  };

  // ----- Menu drawer (phones) -----
  function setDrawer(open) {
    document.body.classList.toggle("drawer-open", open);
    document.querySelectorAll("[data-drawer-open]").forEach(function (b) { b.setAttribute("aria-expanded", open ? "true" : "false"); });
    if (open) {
      const first = document.querySelector('#nav a[aria-current="page"]') || document.querySelector("#nav a");
      if (first) first.focus({ preventScroll: true });
    }
  }
  document.addEventListener("click", function (e) {
    if (e.target.closest("[data-drawer-open]")) {
      setDrawer(!document.body.classList.contains("drawer-open"));
    } else if (e.target.closest("[data-drawer-close]") || e.target.closest("#nav a")) {
      setDrawer(false);
    }
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && document.body.classList.contains("drawer-open")) setDrawer(false);
  });

  // ----- Navigation progress and errors -----
  let progressTimer = 0;
  document.addEventListener("htmx:beforeRequest", function () {
    clearTimeout(progressTimer);
    progressTimer = setTimeout(function () {
      document.documentElement.classList.remove("loaded");
      document.documentElement.classList.add("loading");
    }, 120);
  });
  document.addEventListener("htmx:afterRequest", function () {
    clearTimeout(progressTimer);
    const root = document.documentElement;
    if (root.classList.contains("loading")) {
      root.classList.replace("loading", "loaded");
      setTimeout(function () { root.classList.remove("loaded"); }, 500);
    }
  });
  document.addEventListener("htmx:beforeSwap", function (e) {
    closeDropdown(false);
    setDrawer(false);
    // A logged-out session lands on the login page: load it as a full page.
    const url = e.detail.xhr && e.detail.xhr.responseURL;
    if (url) {
      const path = new URL(url).pathname;
      if (path === "/login" || path === "/setup") {
        e.preventDefault();
        window.location.href = url;
      }
    }
  });
  // Filter forms: leave empty fields out of the address.
  document.addEventListener("htmx:configRequest", function (e) {
    if (e.detail.verb !== "get") return;
    const p = e.detail.parameters;
    const keys = typeof p.keys === "function" ? Array.from(p.keys()) : Object.keys(p);
    keys.forEach(function (k) {
      const v = typeof p.get === "function" ? p.get(k) : p[k];
      if (v === "") { if (typeof p.delete === "function") p.delete(k); else delete p[k]; }
    });
  });
  document.addEventListener("htmx:responseError", function (e) {
    toast("Something went wrong (" + e.detail.xhr.status + "). Try again, or reload the page.");
  });
  document.addEventListener("htmx:sendError", function () {
    toast("Can't reach the server. Check the connection.");
  });
  function toast(text) {
    const el = document.createElement("div");
    el.className = "flash error toast";
    el.setAttribute("role", "alert");
    el.innerHTML = svg("i-alert");
    const span = document.createElement("span");
    span.textContent = text;
    el.appendChild(span);
    document.body.appendChild(el);
    setTimeout(function () { el.remove(); }, 5000);
  }

  // ----- Custom dropdowns: each <select> gets a button and a styled list;
  // the select stays in the form and receives the choice. -----
  let dd = null; // the open dropdown
  let ddSeq = 0;

  function optionBody(opt, el, textClass) {
    const key = opt.dataset.icon;
    if (key && /^[a-z-]+$/.test(key)) {
      const ico = document.createElement("span");
      ico.className = "cat-ico" + (opt.hasAttribute("data-dark") ? " dark" : "");
      ico.style.setProperty("--c", opt.dataset.color || "#7c8a9a");
      ico.innerHTML = svg("c-" + key);
      el.appendChild(ico);
    }
    const t = document.createElement("span");
    t.className = textClass;
    t.textContent = opt.textContent.trim();
    el.appendChild(t);
  }

  function renderButton(sel) {
    const btn = sel.previousElementSibling;
    if (!btn) return;
    const opt = sel.options[sel.selectedIndex];
    btn.textContent = "";
    if (opt) optionBody(opt, btn, "dd-text");
    btn.insertAdjacentHTML("beforeend", svg("i-chevron-down", "dd-chev"));
    btn.classList.toggle("placeholder", sel.required && !sel.value);
    const label = sel.dataset.ddLabel;
    btn.setAttribute("aria-label", (label ? label + ": " : "") + (opt ? opt.textContent.trim() : ""));
  }

  function enhanceSelect(sel) {
    if (sel.dataset.dd || sel.multiple || sel.hasAttribute("data-native")) return;
    sel.dataset.dd = "1";
    const wrap = document.createElement("span");
    wrap.className = "dd";
    sel.parentNode.insertBefore(wrap, sel);
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "dd-btn";
    btn.setAttribute("aria-haspopup", "listbox");
    btn.setAttribute("aria-expanded", "false");
    btn.disabled = sel.disabled;
    wrap.appendChild(btn);
    wrap.appendChild(sel);
    sel.classList.add("dd-native");
    sel.tabIndex = -1;
    sel.setAttribute("aria-hidden", "true");
    let label = sel.getAttribute("aria-label");
    const lab = sel.closest("label");
    if (!label && lab && lab.firstChild && lab.firstChild.nodeType === 3) label = lab.firstChild.textContent.trim();
    sel.dataset.ddLabel = label || "";
    renderButton(sel);
    btn.addEventListener("click", function () {
      if (dd && dd.sel === sel) closeDropdown(true); else openDropdown(sel);
    });
    btn.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        openDropdown(sel);
      }
    });
    sel.addEventListener("change", function () { renderButton(sel); });
    sel.addEventListener("focus", function () { btn.focus(); });
    sel.addEventListener("invalid", function () { btn.focus(); });
  }

  function openDropdown(sel) {
    closeDropdown(false);
    const btn = sel.previousElementSibling;
    const sheet = window.matchMedia("(max-width: 640px)").matches;
    const pop = document.createElement("div");
    pop.className = "dd-pop" + (sheet ? " sheet" : "");
    const id = "dd-" + (++ddSeq);
    if (sheet) {
      const head = document.createElement("div");
      head.className = "dd-sheet-head";
      head.textContent = sel.dataset.ddLabel || "Choose";
      pop.appendChild(head);
    }
    let search = null;
    if (sel.options.length > 8) {
      search = document.createElement("input");
      search.type = "search";
      search.className = "dd-search";
      search.placeholder = "Search…";
      search.setAttribute("aria-label", "Search options");
      search.setAttribute("aria-controls", id);
      search.autocomplete = "off";
      pop.appendChild(search);
    }
    const list = document.createElement("div");
    list.className = "dd-list";
    list.id = id;
    list.tabIndex = -1;
    list.setAttribute("role", "listbox");
    if (sel.dataset.ddLabel) list.setAttribute("aria-label", sel.dataset.ddLabel);
    Array.prototype.forEach.call(sel.options, function (o, i) {
      const el = document.createElement("div");
      el.className = "dd-opt";
      el.id = id + "-" + i;
      el.dataset.index = i;
      el.setAttribute("role", "option");
      el.setAttribute("aria-selected", i === sel.selectedIndex ? "true" : "false");
      if (o.disabled) el.setAttribute("aria-disabled", "true");
      optionBody(o, el, "dd-label");
      el.insertAdjacentHTML("beforeend", svg("i-check", "dd-check"));
      list.appendChild(el);
    });
    const empty = document.createElement("div");
    empty.className = "dd-empty";
    empty.textContent = "No matches";
    empty.hidden = true;
    list.appendChild(empty);
    pop.appendChild(list);

    let scrim = null;
    if (sheet) {
      scrim = document.createElement("div");
      scrim.className = "dd-scrim";
      scrim.addEventListener("click", function () { closeDropdown(true); });
      document.body.appendChild(scrim);
    }
    document.body.appendChild(pop);
    dd = { sel: sel, btn: btn, pop: pop, list: list, search: search, empty: empty, scrim: scrim, active: -1 };
    btn.setAttribute("aria-expanded", "true");
    btn.setAttribute("aria-controls", id);
    placeDropdown();
    setActive(sel.selectedIndex >= 0 ? sel.selectedIndex : firstVisible(), true);
    // On phones the search box waits for a tap, so the keyboard doesn't cover the list.
    (sheet ? list : search || list).focus({ preventScroll: true });

    list.addEventListener("click", function (e) {
      const o = e.target.closest(".dd-opt");
      if (o && o.getAttribute("aria-disabled") !== "true") choose(+o.dataset.index);
    });
    list.addEventListener("mousemove", function (e) {
      const o = e.target.closest(".dd-opt");
      if (o && +o.dataset.index !== dd.active) setActive(+o.dataset.index, false);
    });
    if (search) search.addEventListener("input", filterOptions);
    pop.addEventListener("keydown", onDropdownKey);
  }

  function placeDropdown() {
    if (!dd || dd.pop.classList.contains("sheet")) return;
    const r = dd.btn.getBoundingClientRect();
    const pop = dd.pop;
    const below = window.innerHeight - r.bottom - 12;
    const above = r.top - 12;
    const up = below < 260 && above > below;
    pop.style.minWidth = Math.max(200, r.width) + "px";
    pop.style.maxHeight = Math.max(160, Math.min(400, (up ? above : below) - 6)) + "px";
    let left = r.left;
    const w = pop.offsetWidth;
    if (left + w > window.innerWidth - 12) left = Math.max(12, window.innerWidth - 12 - w);
    pop.style.left = left + "px";
    if (up) {
      pop.style.top = "auto";
      pop.style.bottom = (window.innerHeight - r.top + 6) + "px";
    } else {
      pop.style.bottom = "auto";
      pop.style.top = (r.bottom + 6) + "px";
    }
    pop.classList.toggle("up", up);
  }
  window.addEventListener("resize", placeDropdown);
  window.addEventListener("scroll", function (e) {
    if (dd && !dd.pop.contains(e.target)) placeDropdown();
  }, true);

  function optionEls() { return dd ? dd.list.querySelectorAll(".dd-opt") : []; }
  function visibleIndexes() {
    const out = [];
    optionEls().forEach(function (el) {
      if (!el.hidden && el.getAttribute("aria-disabled") !== "true") out.push(+el.dataset.index);
    });
    return out;
  }
  function firstVisible() { const v = visibleIndexes(); return v.length ? v[0] : -1; }

  function setActive(i, scroll) {
    if (!dd) return;
    const els = optionEls();
    if (dd.active >= 0 && els[dd.active]) els[dd.active].classList.remove("active");
    dd.active = i;
    const el = els[i];
    const owners = [dd.list, dd.search].filter(Boolean);
    owners.forEach(function (o) { if (el) o.setAttribute("aria-activedescendant", el.id); else o.removeAttribute("aria-activedescendant"); });
    if (!el) return;
    el.classList.add("active");
    if (scroll) el.scrollIntoView({ block: "nearest" });
  }

  function filterOptions() {
    const q = dd.search.value.trim().toLowerCase();
    let shown = 0;
    optionEls().forEach(function (el) {
      const hit = !q || el.textContent.toLowerCase().indexOf(q) >= 0;
      el.hidden = !hit;
      if (hit) shown++;
    });
    dd.empty.hidden = shown > 0;
    const vis = visibleIndexes();
    if (vis.indexOf(dd.active) < 0) setActive(vis.length ? vis[0] : -1, true);
  }

  function onDropdownKey(e) {
    if (!dd) return;
    const vis = visibleIndexes();
    const pos = vis.indexOf(dd.active);
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        if (vis.length) setActive(vis[Math.min(vis.length - 1, pos + 1)], true);
        break;
      case "ArrowUp":
        e.preventDefault();
        if (vis.length) setActive(vis[Math.max(0, pos - 1)], true);
        break;
      case "Home":
      case "End":
        if (!dd.search || e.target !== dd.search) {
          e.preventDefault();
          if (vis.length) setActive(e.key === "Home" ? vis[0] : vis[vis.length - 1], true);
        }
        break;
      case "Enter":
        e.preventDefault();
        if (vis.indexOf(dd.active) >= 0) choose(dd.active);
        break;
      case "Escape":
        e.preventDefault();
        e.stopPropagation();
        closeDropdown(true);
        break;
      case "Tab":
        closeDropdown(false);
        break;
      default:
        // Type-ahead when there's no search box.
        if (!dd.search && e.key.length === 1 && !e.ctrlKey && !e.metaKey) {
          const k = e.key.toLowerCase();
          const els = optionEls();
          const order = vis.slice(pos + 1).concat(vis.slice(0, pos + 1));
          for (let j = 0; j < order.length; j++) {
            if (els[order[j]].textContent.trim().toLowerCase().indexOf(k) === 0) { setActive(order[j], true); break; }
          }
        }
    }
  }

  function choose(i) {
    const sel = dd.sel;
    const changed = sel.selectedIndex !== i;
    sel.selectedIndex = i;
    closeDropdown(true);
    if (changed) {
      sel.dispatchEvent(new Event("input", { bubbles: true }));
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    }
  }

  function closeDropdown(refocus) {
    if (!dd) return;
    const d = dd;
    dd = null;
    d.pop.remove();
    if (d.scrim) d.scrim.remove();
    d.btn.setAttribute("aria-expanded", "false");
    d.btn.removeAttribute("aria-controls");
    if (refocus && d.btn.isConnected) d.btn.focus({ preventScroll: true });
  }
  document.addEventListener("pointerdown", function (e) {
    if (dd && !dd.pop.contains(e.target) && !dd.btn.contains(e.target) && (!dd.scrim || e.target !== dd.scrim)) closeDropdown(false);
  }, true);

  // ----- Forms: auto-submitting selects, filters, file picker, bulk selection -----
  function updateBulk() {
    const bar = document.getElementById("bulk");
    if (!bar) return;
    const n = document.querySelectorAll('input[name="ids"]:checked').length;
    bar.hidden = n === 0;
    const count = bar.querySelector("[data-bulk-count]");
    if (count) count.textContent = n;
  }
  document.addEventListener("change", function (e) {
    const t = e.target;
    if (t.matches("[data-select-all]")) {
      document.querySelectorAll('input[name="ids"]').forEach(function (cb) { cb.checked = t.checked; });
    }
    if (t.matches('input[name="ids"], [data-select-all]')) updateBulk();
    if (t.matches("[data-autosubmit]") && t.form) {
      if (t.form.requestSubmit) t.form.requestSubmit(); else t.form.submit();
    }
    if (t.matches('input[type="file"]')) {
      const label = t.closest(".drop");
      const name = label && label.querySelector("[data-file-name]");
      if (name) name.textContent = t.files.length ? t.files[0].name : "Tap to choose a file";
      if (label) label.classList.toggle("has-file", t.files.length > 0);
    }
  });
  document.addEventListener("click", function (e) {
    const toggle = e.target.closest("[data-toggle-filters]");
    if (toggle) {
      const open = toggle.form.classList.toggle("open");
      toggle.setAttribute("aria-expanded", open ? "true" : "false");
    }
    // Budgets: fill empty limits with the suggested averages.
    const btn = e.target.closest("[data-fill-suggestions]");
    if (btn) {
      btn.form.querySelectorAll("input[data-suggest]").forEach(function (input) {
        const v = input.dataset.suggest;
        if (input.value === "" && v && v !== "0.00") input.value = v;
      });
    }
  });

  // ----- Charts -----
  const fmt = new Intl.NumberFormat("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const fmtAxis = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
  const gel = function (v) { return fmt.format(v) + " ₾"; };
  const axisGel = function (v) { return fmtAxis.format(v) + " ₾"; };
  const C = {
    text: "#aab3be", muted: "#78828e", grid: "rgba(255,255,255,0.06)", axis: "rgba(255,255,255,0.14)",
    accent: "#22d3ee", accentDeep: "#0e7f99", pos: "#3ddc97", posDeep: "#14805a", steel: "#5b6470", steelHi: "#8b95a1",
    neutral: "#5b6470", gap: "#15191e",
  };
  const charts = {};

  function setDefaults() {
    if (!window.Chart || setDefaults.done) return;
    setDefaults.done = true;
    const d = window.Chart.defaults;
    d.color = C.muted;
    d.font.family = getComputedStyle(document.body).fontFamily;
    d.font.size = 12;
    d.borderColor = C.grid;
    d.animation.duration = 500;
    d.animation.easing = "easeOutQuart";
    const tt = d.plugins.tooltip;
    tt.backgroundColor = "rgba(22,26,32,0.96)";
    tt.borderColor = "rgba(255,255,255,0.14)";
    tt.borderWidth = 1;
    tt.padding = 10;
    tt.cornerRadius = 10;
    tt.titleColor = "#e9edf2";
    tt.bodyColor = "#c7ced6";
    tt.footerColor = "#e9edf2";
    tt.boxPadding = 4;
    tt.usePointStyle = true;
    d.plugins.legend.labels.usePointStyle = true;
    d.plugins.legend.labels.pointStyle = "circle";
    d.plugins.legend.labels.boxWidth = 8;
    d.plugins.legend.labels.boxHeight = 8;
    d.plugins.legend.labels.color = C.text;
    d.plugins.legend.labels.padding = 16;
  }

  // vertical gradient for bars and areas
  function gradient(top, bottom) {
    return function (ctx) {
      const area = ctx.chart.chartArea;
      if (!area) return top;
      const g = ctx.chart.ctx.createLinearGradient(0, area.top, 0, area.bottom);
      g.addColorStop(0, top);
      g.addColorStop(1, bottom);
      return g;
    };
  }

  function data(id) {
    const el = document.getElementById(id);
    return el ? JSON.parse(el.textContent) : null;
  }

  function make(id, config) {
    const el = document.getElementById(id);
    if (charts[id]) {
      if (charts[id].canvas === el) return;
      charts[id].destroy();
      delete charts[id];
    }
    if (!el || !window.Chart) return;
    charts[id] = new window.Chart(el, config);
  }

  const gelAxis = { border: { display: false }, grid: { color: C.grid }, ticks: { color: C.muted, callback: axisGel } };
  const catAxis = { grid: { display: false }, border: { color: C.axis }, ticks: { color: C.muted, maxRotation: 0 } };

  function drawTrends() {
    const d = data("trend-data");
    if (!d) return;
    make("trend-chart", {
      type: "bar",
      data: {
        labels: d.labels,
        datasets: d.series.map(function (s) {
          const color = s.color || (s.label === "Other" ? C.neutral : "#8b929c");
          return { label: s.label, data: s.values, backgroundColor: color, hoverBackgroundColor: color, borderColor: C.gap,
            borderWidth: { top: 2, bottom: 0, left: 0, right: 0 }, borderSkipped: false, maxBarThickness: 26, stack: "spend" };
        }),
      },
      options: {
        responsive: true, maintainAspectRatio: false, interaction: { mode: "index", intersect: false },
        scales: { x: Object.assign({ stacked: true }, catAxis), y: Object.assign({ stacked: true, beginAtZero: true }, gelAxis) },
        plugins: {
          legend: { position: "bottom" },
          tooltip: {
            filter: function (item) { return item.raw > 0; },
            itemSort: function (a, b) { return b.raw - a.raw; },
            callbacks: {
              label: function (ctx) { return " " + ctx.dataset.label + ": " + gel(ctx.raw); },
              footer: function (items) { return "Total: " + gel(items.reduce(function (s, i) { return s + i.raw; }, 0)); },
            },
          },
        },
      },
    });
  }

  function drawNetWorth() {
    const d = data("networth-data");
    if (!d) return;
    make("networth-chart", {
      type: "line",
      data: {
        labels: d.labels,
        datasets: [{
          label: "Net worth", data: d.values, borderColor: C.accent, borderWidth: 2.2, pointRadius: 0, pointHoverRadius: 5,
          pointHoverBackgroundColor: C.accent, pointHoverBorderColor: "#fff", tension: 0, fill: true,
          backgroundColor: gradient("rgba(34,211,238,0.30)", "rgba(34,211,238,0)"),
        }],
      },
      options: {
        responsive: true, maintainAspectRatio: false, interaction: { mode: "index", intersect: false },
        scales: { x: Object.assign({}, catAxis, { ticks: { color: C.muted, maxTicksLimit: 8, maxRotation: 0 } }), y: gelAxis },
        plugins: { legend: { display: false }, tooltip: { callbacks: { label: function (ctx) { return " " + gel(ctx.raw); } } } },
      },
    });
  }

  function roundBars(label, values, top, bottom) {
    return { label: label, data: values, backgroundColor: gradient(top, bottom), hoverBackgroundColor: top, borderRadius: 6,
      borderSkipped: "bottom", maxBarThickness: 22, categoryPercentage: 0.7, barPercentage: 0.85 };
  }

  function drawYoY() {
    const d = data("yoy-data");
    if (!d) return;
    make("yoy-chart", {
      type: "bar",
      data: { labels: d.labels, datasets: [roundBars(d.names[0], d.last, C.steelHi, C.steel), roundBars(d.names[1], d.this, C.accent, C.accentDeep)] },
      options: {
        responsive: true, maintainAspectRatio: false, interaction: { mode: "index", intersect: false },
        scales: { x: catAxis, y: Object.assign({ beginAtZero: true }, gelAxis) },
        plugins: {
          legend: { position: "bottom" },
          tooltip: {
            callbacks: {
              label: function (ctx) { return " " + ctx.dataset.label + ": " + (ctx.raw == null ? "no data" : gel(ctx.raw)); },
              footer: function (items) {
                const a = items.find(function (i) { return i.datasetIndex === 0; });
                const b = items.find(function (i) { return i.datasetIndex === 1; });
                if (!a || !b || a.raw == null) return "";
                const diff = b.raw - a.raw;
                return (diff >= 0 ? "+" : "−") + gel(Math.abs(diff)) + " vs a year earlier";
              },
            },
          },
        },
      },
    });
  }

  function drawFlow() {
    const d = data("flow-data");
    if (!d) return;
    make("flow-chart", {
      type: "bar",
      data: { labels: d.labels, datasets: [roundBars("Income", d.income, C.pos, C.posDeep), roundBars("Spending", d.spending, C.accent, C.accentDeep)] },
      options: {
        responsive: true, maintainAspectRatio: false, interaction: { mode: "index", intersect: false },
        scales: { x: catAxis, y: Object.assign({ beginAtZero: true }, gelAxis, { ticks: { color: C.muted, callback: axisGel, maxTicksLimit: 5 } }) },
        plugins: {
          legend: { position: "bottom" },
          tooltip: {
            callbacks: {
              label: function (ctx) { return " " + ctx.dataset.label + ": " + gel(ctx.raw); },
              footer: function (items) {
                if (items.length < 2) return "";
                const net = items[0].raw - items[1].raw;
                return "Net: " + (net >= 0 ? "+" : "−") + gel(Math.abs(net));
              },
            },
          },
        },
      },
    });
  }

  function drawDonut() {
    const d = data("donut-data");
    if (!d) return;
    const total = d.values.reduce(function (s, v) { return s + v; }, 0);
    make("donut-chart", {
      type: "doughnut",
      data: {
        labels: d.labels,
        datasets: [{ data: d.values, backgroundColor: d.colors.map(function (c) { return c || C.neutral; }),
          borderColor: C.gap, borderWidth: 2, hoverOffset: 6, borderRadius: 4 }],
      },
      options: {
        responsive: true, maintainAspectRatio: false, cutout: "74%", layout: { padding: 6 },
        plugins: {
          legend: { display: false },
          tooltip: { callbacks: { label: function (ctx) {
            return " " + gel(ctx.raw) + (total ? " · " + Math.round(ctx.raw * 100 / total) + "%" : "");
          } } },
        },
      },
    });
  }

  function drawAll() {
    setDefaults();
    Object.keys(charts).forEach(function (id) {
      if (!charts[id].canvas.isConnected) { charts[id].destroy(); delete charts[id]; }
    });
    drawTrends(); drawNetWorth(); drawYoY(); drawFlow(); drawDonut();
  }

  // ----- Start-up and after each page swap -----
  let pending = false;
  function onNewContent(root) {
    root.querySelectorAll("select").forEach(enhanceSelect);
    if (root.matches && root.matches("select")) enhanceSelect(root);
    updateBulk();
    if (!pending) {
      pending = true;
      requestAnimationFrame(function () { pending = false; drawAll(); });
    }
  }
  if (window.htmx) {
    window.htmx.onLoad(onNewContent);
  } else {
    document.addEventListener("DOMContentLoaded", function () { onNewContent(document.body); });
  }

  // Installable web app: the worker only provides an offline notice.
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(function () {});
  }
})();
