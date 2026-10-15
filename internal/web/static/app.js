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
    // A form that sets only some parameters (data-own) takes the rest from
    // the address as it is now: another card may have changed it since this
    // form's hidden copies were drawn.
    const elt = e.detail.elt;
    const own = elt && elt.dataset && elt.dataset.own;
    if (own) {
      const mine = own.split(" ");
      const del = function (k) { if (typeof p.delete === "function") p.delete(k); else delete p[k]; };
      elt.querySelectorAll('input[type="hidden"]').forEach(function (h) { del(h.name); });
      new URLSearchParams(window.location.search).forEach(function (v, k) {
        if (mine.indexOf(k) >= 0 || k === "flash") return;
        if (typeof p.append === "function") p.append(k, v); else p[k] = v;
      });
    }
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
      ico.className = "cat-ico";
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
  // A chart's period picker: "Custom range…" shows the two dates and waits
  // for Apply; anything else reloads the chart's card straight away.
  function showCustom(sel, on) {
    const box = sel.form && sel.form.querySelector(".range-custom");
    if (!box) return;
    box.hidden = !on;
    box.querySelectorAll("input").forEach(function (i) { i.disabled = !on; });
    if (on) {
      const first = box.querySelector("input");
      if (first) first.focus({ preventScroll: true });
    }
  }
  document.addEventListener("change", function (e) {
    const t = e.target;
    if (t.matches("select[data-range]")) {
      showCustom(t, t.value === "custom");
      if (t.value === "custom") return;
    }
    if (t.matches("[data-select-all]")) {
      document.querySelectorAll('input[name="ids"]').forEach(function (cb) { cb.checked = t.checked; });
    }
    if (t.matches('input[name="ids"], [data-select-all]')) updateBulk();
    // Any colour: picking one selects the "custom" choice next to it.
    if (t.matches("input[type=color][data-pick]")) {
      const radio = t.parentNode.querySelector('input[type="radio"]');
      if (radio) radio.checked = true;
    }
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
    if (e.target.closest("[data-print]")) window.print();
    const close = e.target.closest("[data-detail-close]");
    if (close) {
      const panel = close.closest(".detail");
      if (panel) { panel.hidden = true; panel.textContent = ""; }
    }
  });

  // ----- Detail panels: the transactions behind a chart's bar or slice -----
  function openDetail(id, query) {
    const panel = document.getElementById(id);
    if (!panel || !window.htmx) return;
    window.htmx.ajax("GET", "/detail?" + query, { target: panel, swap: "innerHTML" });
  }
  document.addEventListener("htmx:afterSwap", function (e) {
    const t = e.detail.target;
    if (t && t.classList && t.classList.contains("detail")) {
      t.hidden = false;
      t.scrollIntoView({ block: "nearest", behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
    }
  });
  const rangeQ = function (r) { return "from=" + r[0] + "&to=" + r[1]; };
  const join = function () {
    return Array.prototype.filter.call(arguments, function (s) { return s; }).join("&");
  };

  // ----- Charts -----
  const fmt = new Intl.NumberFormat("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const fmtAxis = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
  const gel = function (v) { return fmt.format(v) + " ₾"; };
  const axisGel = function (v) { return fmtAxis.format(v) + " ₾"; };
  // Flat colours: white for the line, blue for spending, green for income,
  // grey for "a year ago" and "Other"; categories bring their own.
  const C = {
    text: "rgba(255,255,255,0.7)", muted: "rgba(255,255,255,0.46)", grid: "rgba(255,255,255,0.08)", axis: "rgba(255,255,255,0.18)",
    blue: "#0a84ff", pos: "#30d158", white: "#ffffff", lastYear: "rgba(255,255,255,0.28)", neutral: "#6f737b",
    gap: "rgba(0,0,0,0)",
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
    tt.backgroundColor = "rgba(28,28,30,0.95)";
    tt.borderColor = "rgba(255,255,255,0.14)";
    tt.borderWidth = 1;
    tt.padding = 10;
    tt.cornerRadius = 12;
    tt.titleColor = "#ffffff";
    tt.bodyColor = "rgba(255,255,255,0.8)";
    tt.footerColor = "#ffffff";
    tt.boxPadding = 4;
    tt.usePointStyle = true;
    d.plugins.legend.labels.usePointStyle = true;
    d.plugins.legend.labels.pointStyle = "circle";
    d.plugins.legend.labels.boxWidth = 8;
    d.plugins.legend.labels.boxHeight = 8;
    d.plugins.legend.labels.color = C.text;
    d.plugins.legend.labels.padding = 16;
  }


  // Every chart is a canvas naming its drawer (data-chart), its JSON
  // (data-source) and the panel its clicks fill (data-detail).
  function clickable(el, pick) {
    return {
      onClick: function (evt, els, chart) {
        const q = pick(chart, evt);
        if (q != null && el.dataset.detail) openDetail(el.dataset.detail, q);
      },
      onHover: function (evt, els) {
        const t = evt.native && evt.native.target;
        if (t) t.style.cursor = els.length ? "pointer" : "default";
      },
    };
  }

  // hit is the bar or slice under the pointer, else the column under it.
  function hit(chart, evt) {
    const exact = chart.getElementsAtEventForMode(evt, "nearest", { intersect: true }, false);
    if (exact.length) return { index: exact[0].index, dataset: exact[0].datasetIndex, exact: true };
    const col = chart.getElementsAtEventForMode(evt, "index", { intersect: false }, false);
    return col.length ? { index: col[0].index, dataset: -1, exact: false } : null;
  }

  const gelAxis = { border: { display: false }, grid: { color: C.grid }, ticks: { color: C.muted, callback: axisGel } };
  const catAxis = { grid: { display: false }, border: { color: C.axis }, ticks: { color: C.muted, maxRotation: 0 } };
  const base = { responsive: true, maintainAspectRatio: false, interaction: { mode: "index", intersect: false } };

  function roundBars(label, values, color) {
    return { label: label, data: values, backgroundColor: color, hoverBackgroundColor: color, borderRadius: 6,
      borderSkipped: "bottom", maxBarThickness: 22, categoryPercentage: 0.7, barPercentage: 0.85 };
  }

  const drawers = {
    // Monthly spending, stacked by category. A click on a segment opens that
    // category's month; elsewhere in the column, the whole month.
    stack: function (d, el) {
      return {
        type: "bar",
        data: {
          labels: d.labels,
          datasets: d.series.map(function (s) {
            const color = s.color || (s.label === "Other" ? C.neutral : "#8e8e93");
            return { label: s.label, data: s.values, backgroundColor: color, hoverBackgroundColor: color, borderColor: C.gap,
              borderWidth: { top: 2, bottom: 0, left: 0, right: 0 }, borderSkipped: false, maxBarThickness: 26, stack: "spend" };
          }),
        },
        options: Object.assign({}, base, {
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
        }, clickable(el, function (chart, evt) {
          const h = hit(chart, evt);
          if (!h) return null;
          const s = h.exact ? d.series[h.dataset] : null;
          return join(rangeQ(d.ranges[h.index]), d.query, s && s.query);
        })),
      };
    },

    // One series of bars (spending per day, week or month) and its average.
    bars: function (d, el) {
      const dense = d.values.length > 60;
      const sets = [Object.assign(roundBars("Spent", d.values, C.blue),
        { borderRadius: dense ? 2 : 5, maxBarThickness: 28, categoryPercentage: dense ? 1 : 0.8, barPercentage: dense ? 0.8 : 0.85 })];
      if (d.avg > 0) {
        sets.push({ type: "line", label: "Average", data: d.values.map(function () { return d.avg; }), borderColor: C.lastYear,
          borderWidth: 1.5, borderDash: [5, 4], pointRadius: 0, pointHoverRadius: 0, fill: false });
      }
      return {
        type: "bar",
        data: { labels: d.labels, datasets: sets },
        options: Object.assign({}, base, {
          scales: {
            x: Object.assign({}, catAxis, { ticks: { color: C.muted, maxRotation: 0, autoSkip: true, maxTicksLimit: 10 } }),
            y: Object.assign({ beginAtZero: true }, gelAxis, { ticks: { color: C.muted, callback: axisGel, maxTicksLimit: 6 } }),
          },
          plugins: {
            legend: { display: false },
            tooltip: {
              filter: function (item) { return item.datasetIndex === 0; },
              callbacks: {
                title: function (items) { return items.length ? d.titles[items[0].dataIndex] : ""; },
                label: function (ctx) { return " " + gel(ctx.raw); },
                footer: function () { return d.avg > 0 ? "Average " + gel(d.avg) : ""; },
              },
            },
          },
        }, clickable(el, function (chart, evt) {
          const h = hit(chart, evt);
          return h ? join(rangeQ(d.ranges[h.index]), d.query) : null;
        })),
      };
    },

    // Net worth: a click opens the transactions of that day.
    line: function (d, el) {
      return {
        type: "line",
        data: {
          labels: d.labels,
          datasets: [{
            label: "Net worth", data: d.values, borderColor: C.white, borderWidth: 2, pointRadius: 0, pointHoverRadius: 5,
            pointHoverBackgroundColor: C.white, pointHoverBorderColor: C.blue, tension: 0, fill: true,
            backgroundColor: "rgba(255,255,255,0.07)",
          }],
        },
        options: Object.assign({}, base, {
          scales: { x: Object.assign({}, catAxis, { ticks: { color: C.muted, maxTicksLimit: 8, maxRotation: 0 } }), y: gelAxis },
          plugins: { legend: { display: false }, tooltip: { callbacks: { label: function (ctx) { return " " + gel(ctx.raw); } } } },
        }, clickable(el, function (chart, evt) {
          const h = hit(chart, evt);
          return h ? rangeQ([d.days[h.index], d.days[h.index]]) : null;
        })),
      };
    },

    // A savings goal: what the linked balances held, and the steady line
    // from the start to the target date.
    goal: function (d) {
      const sym = { GEL: "₾", USD: "$", EUR: "€", GBP: "£" }[d.symbol] || d.symbol;
      const money = function (v) { return fmt.format(v) + " " + sym; };
      const sets = [{
        label: "Saved", data: d.values, borderColor: C.white, borderWidth: 2, pointRadius: 0, pointHoverRadius: 5,
        pointHoverBackgroundColor: C.white, pointHoverBorderColor: C.blue, tension: 0, fill: true,
        backgroundColor: "rgba(255,255,255,0.07)",
      }];
      if (d.plan && d.plan.length) {
        sets.push({ label: "Steady pace", data: d.plan, borderColor: C.muted, borderWidth: 1.5, borderDash: [5, 5],
          pointRadius: 0, pointHoverRadius: 0, tension: 0, fill: false });
      }
      return {
        type: "line",
        data: { labels: d.labels, datasets: sets },
        options: Object.assign({}, base, {
          scales: {
            x: Object.assign({}, catAxis, { ticks: { color: C.muted, maxTicksLimit: 6, maxRotation: 0 } }),
            y: Object.assign({}, gelAxis, { suggestedMin: 0, suggestedMax: d.target,
              ticks: { color: C.muted, callback: function (v) { return fmtAxis.format(v) + " " + sym; } } }),
          },
          plugins: { legend: { display: false }, tooltip: { filter: function (i) { return i.raw != null; },
            callbacks: { label: function (ctx) { return " " + ctx.dataset.label + ": " + money(ctx.raw); } } } },
        }),
      };
    },

    // This year's months against last year's.
    yoy: function (d, el) {
      return {
        type: "bar",
        data: { labels: d.labels, datasets: [roundBars(d.names[0], d.last, C.lastYear), roundBars(d.names[1], d.this, C.blue)] },
        options: Object.assign({}, base, {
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
        }, clickable(el, function (chart, evt) {
          const h = hit(chart, evt);
          if (!h) return null;
          const r = h.exact && h.dataset === 0 ? d.rangesLast : d.rangesThis;
          return join(rangeQ(r[h.index]), d.query);
        })),
      };
    },

    // Income and spending per month (or day): a click opens one or the other.
    flow: function (d, el) {
      return {
        type: "bar",
        data: { labels: d.labels, datasets: [roundBars("Income", d.income, C.pos), roundBars("Spending", d.spending, C.blue)] },
        options: Object.assign({}, base, {
          scales: {
            x: Object.assign({}, catAxis, { ticks: { color: C.muted, maxRotation: 0, autoSkip: true, maxTicksLimit: 12 } }),
            y: Object.assign({ beginAtZero: true }, gelAxis, { ticks: { color: C.muted, callback: axisGel, maxTicksLimit: 5 } }),
          },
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
        }, clickable(el, function (chart, evt) {
          const h = hit(chart, evt);
          if (!h) return null;
          return join(rangeQ(d.ranges[h.index]), h.exact && h.dataset === 0 ? "kind=income" : "kind=spending");
        })),
      };
    },

    // Spending by category: a click on a slice opens that category.
    donut: function (d, el) {
      const total = d.values.reduce(function (s, v) { return s + v; }, 0);
      return {
        type: "doughnut",
        data: {
          labels: d.labels,
          datasets: [{ data: d.values, backgroundColor: d.colors.map(function (c) { return c || C.neutral; }),
            borderWidth: 0, spacing: 3, hoverOffset: 6, borderRadius: 5 }],
        },
        options: Object.assign({ responsive: true, maintainAspectRatio: false, cutout: "74%", layout: { padding: 6 },
          plugins: {
            legend: { display: false },
            tooltip: { callbacks: { label: function (ctx) {
              return " " + gel(ctx.raw) + (total ? " · " + Math.round(ctx.raw * 100 / total) + "%" : "");
            } } },
          },
        }, clickable(el, function (chart, evt) {
          const h = hit(chart, evt);
          return h && h.exact ? join(d.range, d.queries[h.index], "kind=spending") : null;
        })),
      };
    },
  };

  function drawAll() {
    setDefaults();
    if (!window.Chart) return;
    Object.keys(charts).forEach(function (id) {
      if (!charts[id].canvas.isConnected) { charts[id].destroy(); delete charts[id]; }
    });
    document.querySelectorAll("canvas[data-chart]").forEach(function (el) {
      const draw = drawers[el.dataset.chart];
      const src = document.getElementById(el.dataset.source);
      if (!draw || !src || !el.id) return;
      const old = charts[el.id];
      if (old) {
        if (old.canvas === el) return;
        old.destroy();
      }
      charts[el.id] = new window.Chart(el, draw(JSON.parse(src.textContent), el));
    });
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
