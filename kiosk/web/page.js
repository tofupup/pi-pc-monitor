// Draws the state the Kiosk's service pushes. Every rule lives in the service.
const dashboard = document.getElementById("dashboard");
const badge = document.getElementById("badge");

const shown = value => value ?? "—";

function draw(state) {
  dashboard.hidden = state.screen !== "dashboard";
  if (!state.dashboard) return;
  const cues = state.dashboard.cues ?? {};
  badge.hidden = state.no_report_s === undefined;
  badge.textContent = `No Report for ${state.no_report_s} s`;
  for (const el of dashboard.querySelectorAll("[data-stat]")) {
    el.textContent = shown(state.dashboard[el.dataset.stat]);
    el.dataset.cue = cues[el.dataset.stat] ?? "";
  }
  for (const arc of dashboard.querySelectorAll("[data-dial]")) {
    const pct = state.dashboard[arc.dataset.dial] ?? null;
    arc.style.visibility = pct === null ? "hidden" : "visible";
    // The path is 100 long. The gap is longer, so no second dash starts.
    arc.style.strokeDasharray = `${pct ?? 0} 200`;
    arc.dataset.cue = cues[arc.dataset.temp] ?? "";
  }
  drawDrives(state.dashboard.drives);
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

new EventSource("/events").onmessage = e => draw(JSON.parse(e.data));
