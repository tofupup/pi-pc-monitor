// Draws the state the Kiosk's service pushes. Every rule lives in the service.
const dashboard = document.getElementById("dashboard");

function draw(state) {
  dashboard.hidden = state.screen !== "dashboard";
  if (!state.dashboard) return;
  for (const el of dashboard.querySelectorAll("[data-stat]")) {
    el.textContent = state.dashboard[el.dataset.stat] ?? "—";
  }
}

new EventSource("/events").onmessage = e => draw(JSON.parse(e.data));
