// Draws the state the Kiosk's service pushes. Every rule lives in the service,
// except fitting the alerts onto the takeover, which needs the page's layout
// (ADR-0003).
const dashboard = document.getElementById("dashboard");
const takeover = document.getElementById("takeover");
const badge = document.getElementById("badge");

// The state drawn last, to draw again once the font has loaded and text takes
// its real size.
let drawn;

const shown = value => value ?? "—";
const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

function draw(state) {
  drawn = state;
  dashboard.hidden = state.screen !== "dashboard";
  takeover.hidden = state.screen !== "takeover";
  if (state.screen === "dashboard") drawDashboard(state);
  if (state.screen === "takeover") drawTakeover(state);
}

function drawDashboard(state) {
  badge.hidden = state.no_report_s === undefined;
  badge.textContent = `No Report for ${state.no_report_s} s`;
  const sign = document.getElementById("dismissed");
  sign.hidden = !state.dismissed_alerts;
  sign.textContent = `⚠ ${plural(state.dismissed_alerts, "dismissed alert")}`;
  drawStats(dashboard, state.dashboard);
  const cues = state.dashboard.cues ?? {};
  for (const arc of dashboard.querySelectorAll("[data-dial]")) {
    const pct = state.dashboard[arc.dataset.dial] ?? null;
    arc.style.visibility = pct === null ? "hidden" : "visible";
    // The path is 100 long. The gap is longer, so no second dash starts.
    arc.style.strokeDasharray = `${pct ?? 0} 200`;
    arc.dataset.cue = cues[arc.dataset.temp] ?? "";
  }
  drawDrives(state.dashboard.drives);
}

// drawStats fills in every Stat inside an element, with its cue. With no values
// at all, every one is "—".
function drawStats(within, values) {
  const cues = values?.cues ?? {};
  for (const el of within.querySelectorAll("[data-stat]")) {
    el.textContent = shown(values?.[el.dataset.stat]);
    el.dataset.cue = cues[el.dataset.stat] ?? "";
  }
}

function drawDrives(drives) {
  const spans = drives.map(drive => {
    const span = document.createElement("span");
    const temp = document.createElement("b");
    temp.textContent = shown(drive.temp_c);
    temp.dataset.cue = drive.cue ?? "";
    span.append(drive.label, " ", temp, " °C");
    return span;
  });
  document.getElementById("drives").replaceChildren(...(spans.length ? spans : ["—"]));
}

function drawTakeover(state) {
  const n = state.alerts.length;
  document.getElementById("alert-count").textContent = n > 1 ? ` · ${n}` : "";
  const dismissed = state.dismissed_alerts ?? 0;
  document.getElementById("not-shown").textContent = dismissed ? `+ ${plural(dismissed, "dismissed alert")} not shown` : "";
  drawStats(takeover, state.dashboard);
  document.getElementById("live").hidden = !!state.pc_not_reporting;
  document.getElementById("not-reporting").hidden = !state.pc_not_reporting;
  // Last, once everything else on the takeover takes its room.
  fitAlerts(state.alerts.map(alert => {
    const li = document.createElement("li");
    const title = document.createElement("h3");
    title.textContent = alert.title;
    li.append(title);
    if (alert.detail) li.append(paragraph("detail", alert.detail));
    if (alert.since) li.append(paragraph("since", `since ${alert.since}`));
    return li;
  }));
}

// fitAlerts shows the alerts' rows in the first of these steps that fits: full
// rows, each detail clipped to one line, titles only, then as many titles as fit
// followed by "+N more". Titles only are clipped to three lines each, so the
// first always fits with "+N more". Nothing pages or moves.
function fitAlerts(rows) {
  const list = document.getElementById("alerts");
  list.replaceChildren(...rows);
  const fits = () => list.scrollHeight <= list.clientHeight;
  for (const step of ["full", "clipped", "titles"]) {
    list.dataset.fit = step;
    if (fits()) return;
  }
  const more = document.createElement("li");
  more.className = "more";
  list.append(more);
  for (let i = rows.length - 1; i >= 0; i--) {
    rows[i].hidden = true;
    more.textContent = `+${rows.length - i} more`;
    if (fits()) return;
  }
}

function paragraph(className, text) {
  const p = document.createElement("p");
  p.className = className;
  p.textContent = text;
  return p;
}

new EventSource("/events").onmessage = e => draw(JSON.parse(e.data));
document.fonts.onloadingdone = () => drawn && draw(drawn);
