"use strict";
const $ = selector => document.querySelector(selector);
const all = selector => [...document.querySelectorAll(selector)];
const element = (tag, text, className = "") => {
  const node = document.createElement(tag);
  node.className = className;
  node.textContent = text;
  return node;
};
const key = (app, item) => app.id + "/" + item.id;
const results = new Map();
let apps, fixtures, app, item, running, prebuilt, suffix, persistent;

function switchView(name) {
  for (const button of all("[data-view]")) {
    const active = name === button.dataset.view;
    button.setAttribute("aria-pressed", String(active));
    $("#" + button.dataset.view).hidden = !active;
  }
}

function progress() {
  const passed = [...results.values()].filter(result => result.passed).length;
  const done = app.cases.filter(c => results.get(key(app, c))?.passed).length;
  const total = apps.reduce((sum, project) => sum + project.cases.length, 0);
  $("#score").textContent = passed + " of " + total + " complete";
  $("progress").max = total;
  $("progress").value = passed;
  $("#count").textContent = done + " / " + app.cases.length;
  $("#reset").disabled = !results.size || Boolean(running);
  for (const [i, button] of all(".case").entries()) {
    const complete = results.get(key(app, app.cases[i]))?.passed;
    button.firstChild.textContent = complete ? "✓" : i + 1;
    button.firstChild.classList.toggle("complete", Boolean(complete));
    button.setAttribute("aria-label", app.cases[i].title + (complete ? ", completed" : ""));
  }
}

function displayResult() {
  const current = key(app, item);
  const result = results.get(current);
  $("#run").disabled = Boolean(running);
  $("#run span").textContent = running ? "Running…" : result ? "Run again" : "Run scenario";
  const status = $("#status");
  const trace = $("#trace");
  status.replaceChildren();
  trace.replaceChildren();
  progress();
  $("#inspect-server").hidden = !persistent || !result || Boolean(running);
  if (running === current) {
    status.append(element("p", persistent ? "Calling the live MockAgents server." : "Starting a fresh local mock and running the client…"));
    return;
  }
  if (!result) return;
  const outcome = element("div", "", result.passed ? "outcome" : "outcome bad");
  status.append(outcome);
  if (result.error) {
    outcome.append(element("strong", result.error));
    return;
  }
  outcome.append(element("strong", result.passed ? "Check passed · " + result.decision :
    "Check failed · expected " + item.expected + ", received " + result.decision + ". Inspect the trace."),
    element("span", result.elapsed + " ms"));
  status.append(element("p", result.summary));
  trace.append(element("h3", "Run trace"));
  for (const [i, event] of result.events.entries()) {
    const entry = element("details", "");
    const code = element("pre", JSON.stringify(event.data, null, 2));
    code.tabIndex = 0;
    entry.append(element("summary", (i + 1) + ". " + event.title), element("p", event.detail), code);
    trace.append(entry);
  }
}

function chooseItem(next) {
  item = next;
  const index = app.cases.indexOf(item);
  all(".case").forEach((button, i) => button.setAttribute("aria-pressed", String(i === index)));
  $("#position").textContent = app.language + "  /  Scenario 0" + (index + 1);
  for (const id of ["title", "prompt", "inspect", "practice"]) $("#" + id).textContent = item[id];
  $(".practice").open = false;
  $("#source").textContent = "demo/workshop/" + app.id + "/fixtures/" + item.fixture + ".yaml";
  $("#fixture pre").textContent = fixtures[key(app, item)];
  const path = "demo/workshop/" + app.id;
  const clients = { invoices: "python " + path + "/app.py", dispatch: "node " + path + "/app.mts",
    incident: "go run ./" + path };
  const [command, independent] = all("#cli pre");
  const bin = "./demo/workshop/bin/";
  if (prebuilt) clients.incident = bin + "incident" + suffix;
  command.textContent = "python demo/workshop/workshop.py run " + app.id + " " + item.id +
    (prebuilt ? " --prebuilt" : "");
  independent.textContent = (prebuilt ? bin + "mockagents" + suffix : "mockagents") +
    " start --host 127.0.0.1 --agents-dir " + path + "/fixtures\n\n" +
    clients[app.id] + " " + item.id;
  switchView("lesson");
  displayResult();
}

function chooseApp(next) {
  app = next;
  all(".app").forEach((button, i) => button.setAttribute("aria-pressed", String(apps[i] === app)));
  $("#cases").replaceChildren();
  for (const scenario of app.cases) {
    const button = element("button", "", "case");
    button.append(element("span", "", "number"), element("span", scenario.title));
    button.onclick = () => chooseItem(scenario);
    $("#cases").append(button);
  }
  $("#intro").textContent = app.intro;
  $("#steps").replaceChildren();
  app.steps.forEach((step, i) => {
    if (i) $("#steps").append(element("i", "→"));
    $("#steps").append(element("span", step));
  });
  chooseItem(app.cases[0]);
}

function start(data) {
  ({ apps, fixtures, prebuilt, suffix, persistent } = data);
  $("#server").hidden = !persistent;
  $("#mode").textContent = persistent
    ? "The three apps share a running MockAgents process. Open Live server to compare the client trace with the server log."
    : "Isolated mode starts a new MockAgents process per scenario. Restart without --isolated to inspect live traffic.";
  for (const project of apps) {
    const button = element("button", "", "app");
    const copy = element("span", "");
    copy.append(element("span", project.language, "language"), element("strong", project.name),
      element("small", project.topic));
    const ns = "http://www.w3.org/2000/svg";
    const art = document.createElementNS(ns, "svg");
    art.setAttribute("class", "art");
    art.setAttribute("viewBox", "0 0 100 88");
    art.setAttribute("aria-hidden", "true");
    const use = document.createElementNS(ns, "use");
    use.setAttribute("href", "#" + project.id);
    art.append(use);
    button.append(copy, art);
    button.onclick = () => chooseApp(project);
    $("#apps").append(button);
  }
  $("#loading").hidden = true;
  $("#workspace").hidden = false;
  chooseApp(apps[0]);
}

for (const button of all("[data-view]")) button.onclick = () => switchView(button.dataset.view);
$("#reset").onclick = () => {
  results.clear();
  chooseApp(apps[0]);
  $(".app").focus();
};
$("#next").onclick = () => {
  const next = app.cases[app.cases.indexOf(item) + 1];
  if (next) chooseItem(next);
  else chooseApp(apps[(apps.indexOf(app) + 1) % apps.length]);
  $("#title").tabIndex = -1;
  $("#title").focus();
};
$("#run").onclick = async () => {
  const current = key(app, item);
  running = current;
  displayResult();
  try {
    const response = await fetch("/run/" + current, { method: "POST", headers: { "X-Workshop": "run" } });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error);
    results.set(current, result);
  } catch (error) {
    results.set(current, { error: "Run failed. " + error.message });
  } finally {
    running = null;
    displayResult();
  }
};
fetch("/catalog").then(response => response.json()).then(start).catch(error => {
  $("#loading").hidden = false;
  $("#loading").textContent = "Unable to load exercises. " + error.message;
});


let paused = false, pending = false, lastSnapshot;
const dash = "—";
const clock = time => new Date(time).toLocaleTimeString();

function rows(selector, records, empty) {
  const body = $(selector);
  body.replaceChildren();
  if (!records.length) {
    const cell = element("td", empty, "empty");
    cell.colSpan = 6;
    body.insertRow().append(cell);
  }
  for (const record of records) {
    const row = body.insertRow();
    for (const value of record) {
      const cell = row.insertCell();
      if (value instanceof Node) cell.append(value);
      else cell.textContent = value ?? dash;
    }
  }
}

function renderLog() {
  const agent = $("#filter").value;
  const entries = lastSnapshot.logs.filter(log => !agent || log.agent_name === agent);
  rows("#log", entries.map(log => {
    const code = log.response_status;
    const source = log.streaming ? "Stream" : log.source === "pipeline" ? "Pipeline" : "HTTP";
    return [clock(log.timestamp), log.agent_name, log.scenario_name || dash, source,
      element("span", code || "Node", code >= 400 ? "warning" : "ok"), log.latency_ms + " ms"];
  }), agent ? "No recent calls for this agent." : "Run a stock or incident exercise to see server activity.");
}

function renderPlatform(data) {
  $("#health").textContent = "MockAgents is " + data.status + " at";
  $("#address").textContent = "http://127.0.0.1:" + data.port;
  $("#updated").textContent = "Latest 100 entries, newest first. Updated " + clock(Date.now()) + ".";
  const stats = [["Agents", data.agents.length], ["Pipelines", data.pipelines.length],
    ["Recent interactions", data.logs.length], ["Recent runs", data.runs.length]];
  $("#stats").replaceChildren(...stats.map(([label, value]) => {
    const block = element("div", label);
    block.append(element("strong", value));
    return block;
  }));
  const filter = $("#filter");
  if (JSON.stringify(lastSnapshot?.agents) !== JSON.stringify(data.agents)) {
    const value = filter.value;
    filter.replaceChildren(new Option("All agents", ""), ...data.agents.map(a => new Option(a.name, a.name)));
    filter.value = data.agents.some(a => a.name === value) ? value : "";
    rows("#agents", data.agents.map(a => [a.name, a.model, a.protocol, a.scenario_count,
      a.tool_count, a.file]), "No agents registered.");
  }
  lastSnapshot = data;
  renderLog();
  rows("#runs", data.runs.map(run => {
    const usage = run.usage;
    // Failed batch lines can have an error file entry with no HTTP response.
    const outcome = run.batch
      ? run.batch.completed + " of " + run.batch.total + " completed · " + run.batch.failed + " failed"
      : run.statuses.join(" → ") || dash;
    const check = run.chunks != null ? run.chunks + " chunks" : "";
    return [run.app + " / " + run.case, run.nodes.join(" → ") || dash,
      outcome, [run.fault, check].filter(Boolean).join(" · ") || dash,
      usage ? usage.prompt_tokens + " / " + usage.completion_tokens : dash,
      element("span", (run.passed ? "Pass · " : "Fail · ") + run.decision, run.passed ? "ok" : "warning")];
  }), "Run an exercise to see the client’s decision and usage.");
  $("#graph").textContent = data.pipelines.map(p =>
    p.name + " · " + p.topology + " · " + p.agent_count + " agents · " + p.edge_count + " edges").join(", ");
  $("#retention").textContent = data.keepLogs
    ? "Interaction metadata is saved under workshop-state. Run summaries last until shutdown."
    : "This session is temporary. Start with --data-dir to retain server metadata across restarts.";
}

async function refreshPlatform() {
  if (pending || $("#dashboard").hidden) return;
  pending = true;
  try {
    const response = await fetch("/platform");
    const data = await response.json();
    if (!response.ok) throw new Error(data.error);
    renderPlatform(data);
    $("#problem").hidden = true;
  } catch (error) {
    $("#health").textContent = "Disconnected. Displayed data may be stale.";
    $("#address").textContent = "";
    $("#problem").textContent = error.message;
    $("#problem").hidden = false;
  } finally {
    pending = false;
  }
}

function changeView(live) {
  $("#labs").hidden = live;
  $("#dashboard").hidden = !live;
  $("#learn").setAttribute("aria-pressed", String(!live));
  $("#server").setAttribute("aria-pressed", String(live));
  if (live) {
    $("#live-title").focus();
    refreshPlatform();
  }
  window.scrollTo(0, 0);
}

$("#learn").onclick = () => changeView(false);
$("#server").onclick = $("#inspect-server").onclick = () => changeView(true);
$("#refresh").onclick = refreshPlatform;
$("#filter").onchange = renderLog;
$("#pause").onclick = () => {
  paused = !paused;
  $("#pause").textContent = paused ? "Resume updates" : "Pause updates";
  if (!paused) refreshPlatform();
};
setInterval(() => {
  if (!paused && !document.hidden) refreshPlatform();
}, 2500);
