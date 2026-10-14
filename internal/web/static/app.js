// Dashboard behaviour: bulk selection, auto-submitting selects, charts.
(function () {
  "use strict";

  // ----- Bulk selection on the Transactions page -----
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
    if (t.matches("[data-autosubmit]")) t.form.submit();
  });

  // ----- Budgets: fill empty limits with the suggested averages -----
  document.addEventListener("click", function (e) {
    const btn = e.target.closest("[data-fill-suggestions]");
    if (!btn) return;
    btn.form.querySelectorAll("input[data-suggest]").forEach(function (input) {
      const v = input.dataset.suggest;
      if (input.value === "" && v && v !== "0.00") input.value = v;
    });
  });
  document.addEventListener("htmx:afterSwap", updateBulk);

  // ----- Trends chart -----
  const css = function (name) { return getComputedStyle(document.documentElement).getPropertyValue(name).trim(); };
  const fmt = new Intl.NumberFormat("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const fmtAxis = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
  let chart = null;

  function drawTrends() {
    const el = document.getElementById("trend-chart");
    const dataEl = document.getElementById("trend-data");
    if (!el || !dataEl || !window.Chart) return;
    const data = JSON.parse(dataEl.textContent);
    const surface = css("--surface");
    const datasets = data.series.map(function (s) {
      const color = s.slot > 0 ? css("--series-" + s.slot) : css(s.slot < 0 ? "--series-uncat" : "--series-other");
      return {
        label: s.label,
        data: s.values,
        backgroundColor: color,
        hoverBackgroundColor: color,
        borderColor: surface,              // 2px surface gap between stacked segments
        borderWidth: { top: 2, bottom: 0, left: 0, right: 0 },
        borderSkipped: false,
        maxBarThickness: 24,
        stack: "spend",
      };
    });
    if (chart) chart.destroy();
    chart = new Chart(el, {
      type: "bar",
      data: { labels: data.labels, datasets: datasets },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: false,
        interaction: { mode: "index", intersect: false },
        scales: {
          x: { stacked: true, grid: { display: false }, border: { color: css("--axis") },
               ticks: { color: css("--muted") } },
          y: { stacked: true, beginAtZero: true, border: { display: false },
               grid: { color: css("--grid"), lineWidth: 1 },
               ticks: { color: css("--muted"), callback: function (v) { return fmtAxis.format(v) + " ₾"; } } },
        },
        plugins: {
          legend: { position: "bottom", labels: { color: css("--text-2"), boxWidth: 10, boxHeight: 10, useBorderRadius: true, borderRadius: 2 } },
          tooltip: {
            filter: function (item) { return item.raw > 0; },
            itemSort: function (a, b) { return b.raw - a.raw; },
            callbacks: {
              label: function (ctx) { return " " + ctx.dataset.label + ": " + fmt.format(ctx.raw) + " ₾"; },
              footer: function (items) {
                const total = items.reduce(function (sum, i) { return sum + i.raw; }, 0);
                return "Total: " + fmt.format(total) + " ₾";
              },
            },
          },
        },
      },
    });
  }

  // ----- Net worth line -----
  let nwChart = null;

  function drawNetWorth() {
    const el = document.getElementById("networth-chart");
    const dataEl = document.getElementById("networth-data");
    if (!el || !dataEl || !window.Chart) return;
    const data = JSON.parse(dataEl.textContent);
    const color = css("--series-1");
    if (nwChart) nwChart.destroy();
    nwChart = new Chart(el, {
      type: "line",
      data: {
        labels: data.labels,
        datasets: [{
          label: "Net worth",
          data: data.values,
          borderColor: color,
          backgroundColor: color,
          borderWidth: 2,
          pointRadius: 0,
          pointHoverRadius: 4,
          tension: 0,
        }],
      },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: false,
        interaction: { mode: "index", intersect: false },
        scales: {
          x: { grid: { display: false }, border: { color: css("--axis") },
               ticks: { color: css("--muted"), maxTicksLimit: 8, maxRotation: 0 } },
          y: { border: { display: false }, grid: { color: css("--grid"), lineWidth: 1 },
               ticks: { color: css("--muted"), callback: function (v) { return fmtAxis.format(v) + " ₾"; } } },
        },
        plugins: {
          legend: { display: false },
          tooltip: { callbacks: { label: function (ctx) { return " " + fmt.format(ctx.raw) + " ₾"; } } },
        },
      },
    });
  }

  // ----- Year over year: each month next to the same month a year earlier -----
  let yoyChart = null;

  function drawYoY() {
    const el = document.getElementById("yoy-chart");
    const dataEl = document.getElementById("yoy-data");
    if (!el || !dataEl || !window.Chart) return;
    const data = JSON.parse(dataEl.textContent);
    const last = css("--series-other"), now = css("--series-1");
    const bars = function (label, values, color) {
      return { label: label, data: values, backgroundColor: color, hoverBackgroundColor: color,
        borderRadius: 3, maxBarThickness: 18, categoryPercentage: 0.7, barPercentage: 0.9 };
    };
    if (yoyChart) yoyChart.destroy();
    yoyChart = new Chart(el, {
      type: "bar",
      data: { labels: data.labels, datasets: [bars(data.names[0], data.last, last), bars(data.names[1], data.this, now)] },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: false,
        interaction: { mode: "index", intersect: false },
        scales: {
          x: { grid: { display: false }, border: { color: css("--axis") }, ticks: { color: css("--muted"), maxRotation: 0 } },
          y: { beginAtZero: true, border: { display: false }, grid: { color: css("--grid"), lineWidth: 1 },
               ticks: { color: css("--muted"), callback: function (v) { return fmtAxis.format(v) + " ₾"; } } },
        },
        plugins: {
          legend: { position: "bottom", labels: { color: css("--text-2"), boxWidth: 10, boxHeight: 10, useBorderRadius: true, borderRadius: 2 } },
          tooltip: {
            callbacks: {
              label: function (ctx) {
                return ctx.raw == null ? " " + ctx.dataset.label + ": no data" : " " + ctx.dataset.label + ": " + fmt.format(ctx.raw) + " ₾";
              },
              footer: function (items) {
                const a = items.find(function (i) { return i.datasetIndex === 0; });
                const b = items.find(function (i) { return i.datasetIndex === 1; });
                if (!a || !b || a.raw == null) return "";
                const d = b.raw - a.raw;
                return (d >= 0 ? "▲ " : "▼ ") + fmt.format(Math.abs(d)) + " ₾ vs a year earlier";
              },
            },
          },
        },
      },
    });
  }

  function drawAll() { drawTrends(); drawNetWorth(); drawYoY(); }
  document.addEventListener("DOMContentLoaded", drawAll);

  // Installable web app: the worker only provides an offline notice.
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(function () {});
  }
  // Redraw in the other theme's colours when the OS theme flips.
  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", drawAll);
})();
