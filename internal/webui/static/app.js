const state = {
  view: "queue",
  filter: "all",
  search: "",
  jobs: [],
  selectedJobId: null,
  selectedInspect: null,
  selectedResult: null,
  liveEvents: [],
  sse: null,
  agents: [],
  plans: [],
  curia: [],
  status: null,
};

const $ = (id) => document.getElementById(id);

function esc(str) {
  return String(str ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

function fmtBytes(n) {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let i = 0, v = n;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(v >= 10 || i === 0 ? 0 : 1)} ${units[i]}`;
}

function fmtTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function fmtAgo(iso) {
  if (!iso) return "";
  const diff = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (diff < 60) return `${diff}s ago`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  return `${Math.floor(diff / 86400)}d ago`;
}

function statusTone(st) {
  switch (st) {
    case "succeeded": return "ok";
    case "running": case "pending": return "accent";
    case "awaiting_approval": return "warn";
    case "failed": case "rejected": case "cancelled": return "danger";
    default: return "";
  }
}

function showError(msg) {
  const el = $("banner-error");
  if (!msg) { el.classList.add("hidden"); el.textContent = ""; return; }
  el.textContent = msg;
  el.classList.remove("hidden");
}

let toastTimer = 0;
function toast(msg) {
  const el = $("toast");
  el.textContent = msg;
  el.classList.remove("hidden");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.add("hidden"), 2600);
}

async function apiFetch(path, opts = {}) {
  const res = await fetch(path, {
    headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
    ...opts,
  });
  const text = await res.text();
  if (!res.ok) throw new Error(text.trim() || `${res.status} ${res.statusText}`);
  return text ? JSON.parse(text) : null;
}

// Theme
function initTheme() {
  const saved = localStorage.getItem("tagit-theme");
  const prefersDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
  document.documentElement.dataset.theme = saved || (prefersDark ? "dark" : "light");
}
$("btn-theme").addEventListener("click", () => {
  const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  document.documentElement.dataset.theme = next;
  localStorage.setItem("tagit-theme", next);
});

// Navigation
const titles = { queue: "Runs", plans: "Plans & Approvals", agents: "Agents & Curia", memory: "Repository Memory" };
function setView(v) {
  state.view = v;
  $("view-title").textContent = titles[v] || v;
  document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.view === v));
  document.querySelectorAll(".view").forEach((s) => s.classList.toggle("active", s.id === `view-${v}`));
  if (v === "plans") loadPlans();
  if (v === "agents") loadAgentsAndCuria();
  if (v === "memory") loadMemoryInfo();
}
document.querySelectorAll(".nav-item").forEach((btn) => btn.addEventListener("click", () => setView(btn.dataset.view)));

// Data loaders
async function loadStatus() {
  try {
    const st = await apiFetch("/status");
    state.status = st;
    $("health-dot").className = "status-dot ok";
    $("kpi-queue").textContent = st.queue_items ?? 0;
    $("kpi-approvals").textContent = st.pending_approval_tasks ?? 0;
    $("kpi-sessions").textContent = st.sessions ?? 0;
    $("kpi-events").textContent = st.events ?? 0;
    $("db-pill").textContent = `sqlite: ${fmtBytes(st.sqlite_bytes)}`;
    const mb = st.memory_backend;
    $("mem-pill").textContent = mb ? `memory: ${mb.mode}${mb.namespace ? " · " + mb.namespace : ""}` : "memory: none";
    $("memory-backend-tag").textContent = mb ? `${mb.mode}${mb.target ? " · " + mb.target : ""}` : "disabled";
    showError("");
  } catch (err) {
    $("health-dot").className = "status-dot bad";
    showError(`Daemon unreachable: ${err.message}`);
  }
}

async function loadQueue() {
  try {
    const data = await apiFetch("/queue");
    const items = (data?.items || []).slice().sort((a, b) => new Date(b.created_at) - new Date(a.created_at));
    state.jobs = items;

    const activeCount = items.filter((j) => j.status === "running" || j.status === "pending").length;
    const badge = $("nav-badge-active");
    badge.textContent = activeCount;
    badge.classList.toggle("hidden", activeCount === 0);

    renderJobList();
    if (!state.selectedJobId && items.length > 0) {
      selectJob(items[0].id);
    } else if (state.selectedJobId) {
      const cur = items.find((j) => j.id === state.selectedJobId);
      if (cur && (cur.status === "running" || cur.status === "pending" || cur.status === "awaiting_approval")) {
        await refreshSelectedJob(false);
      }
    }
  } catch (err) {
    showError(`Failed to load queue: ${err.message}`);
  }
}

function filteredJobs() {
  const q = state.search.trim().toLowerCase();
  return state.jobs.filter((j) => {
    if (state.filter === "active" && j.status !== "running" && j.status !== "pending") return false;
    if (state.filter === "approval" && j.status !== "awaiting_approval") return false;
    if (state.filter === "succeeded" && j.status !== "succeeded") return false;
    if (state.filter === "failed" && !["failed", "rejected", "cancelled"].includes(j.status)) return false;
    if (!q) return true;
    return [j.id, j.prompt, j.working_dir, j.starter_agent, j.mode, j.status].some((f) => String(f || "").toLowerCase().includes(q));
  });
}

function renderJobList() {
  const list = $("job-list");
  const items = filteredJobs();
  if (items.length === 0) {
    list.innerHTML = `<div class="empty-state"><p class="empty-title">No matching runs</p><p class="empty-sub">Click "New Task" to dispatch an agent run.</p></div>`;
    return;
  }
  list.innerHTML = items.map((j) => {
    const repoName = (j.working_dir || "").split("/").filter(Boolean).pop() || j.working_dir || "—";
    return `<button class="job-row${j.id === state.selectedJobId ? " selected" : ""}" data-id="${esc(j.id)}">
      <div class="job-row-top">
        <span class="pill ${statusTone(j.status)}">${esc(j.status)}</span>
        <span class="pill">${esc(j.mode || "rage")}</span>
        <span class="mono muted" style="margin-left:auto;font-size:11px">${esc(fmtAgo(j.created_at))}</span>
      </div>
      <div class="job-prompt">${esc(j.prompt || "(graph run)")}</div>
      <div class="job-meta mono">
        <span>${esc(j.starter_agent || "default")}</span>
        <span class="repo" title="${esc(j.working_dir)}">${esc(repoName)}</span>
      </div>
    </button>`;
  }).join("");

  list.querySelectorAll(".job-row").forEach((el) => el.addEventListener("click", () => selectJob(el.dataset.id)));
}

function closeSSE() {
  if (state.sse) { state.sse.close(); state.sse = null; }
}

async function selectJob(id) {
  state.selectedJobId = id;
  state.liveEvents = [];
  closeSSE();
  renderJobList();
  await refreshSelectedJob(true);
}

async function refreshSelectedJob(openStream) {
  const id = state.selectedJobId;
  if (!id) return;
  try {
    const inspect = await apiFetch(`/queue-inspect/${encodeURIComponent(id)}`);
    state.selectedInspect = inspect;
    state.liveEvents = inspect.events || [];
    state.selectedResult = null;
    if (inspect.job?.session_id && ["succeeded", "failed", "rejected", "cancelled"].includes(inspect.job.status)) {
      try { state.selectedResult = await apiFetch(`/results/${encodeURIComponent(inspect.job.session_id)}`); } catch (_) {}
    }
    renderJobDetail();
    if (openStream && inspect.job && ["pending", "running", "awaiting_approval"].includes(inspect.job.status)) {
      subscribeJobSSE(id);
    }
  } catch (err) {
    $("job-detail").innerHTML = `<div class="banner error">${esc(err.message)}</div>`;
  }
}

function subscribeJobSSE(id) {
  closeSSE();
  const seen = new Set(state.liveEvents.map((e) => e.id));
  const es = new EventSource(`/queue-events/${encodeURIComponent(id)}`);
  state.sse = es;
  es.onmessage = (ev) => {
    try {
      const rec = JSON.parse(ev.data);
      if (rec.id && seen.has(rec.id)) return;
      if (rec.id) seen.add(rec.id);
      state.liveEvents.push(rec);
      renderEventLogOnly();
    } catch (_) {}
  };
  es.onerror = () => {
    if (state.sse === es) { es.close(); state.sse = null; }
  };
}

function eventSummary(e) {
  const p = e.payload || {};
  const parts = [];
  if (p.agent_id) parts.push(`@${p.agent_id}`);
  if (p.line) parts.push(p.line);
  else if (p.summary) parts.push(p.summary);
  else if (p.reason) parts.push(p.reason);
  else if (p.status) parts.push(`status=${p.status}`);
  else if (e.reason_code) parts.push(e.reason_code);
  return parts.join(" · ") || JSON.stringify(p);
}

function renderEventLogOnly() {
  const box = $("live-event-log");
  if (!box) return;
  const rows = state.liveEvents.slice(-120).map((e) => `
    <div class="event-item">
      <span class="mono muted">${esc(fmtTime(e.occurred_at))}</span>
      <span class="mono event-type">${esc(e.type)}</span>
      <span class="event-msg mono">${esc(eventSummary(e))}</span>
    </div>`).join("");
  box.innerHTML = rows || `<div class="empty-state"><p class="empty-sub">No events recorded yet.</p></div>`;
  box.scrollTop = box.scrollHeight;
}

function renderJobDetail() {
  const pane = $("job-detail");
  const d = state.selectedInspect;
  if (!d || !d.job) return;
  const j = d.job;
  const canApprove = j.status === "awaiting_approval";
  const canCancel = j.status === "pending" || j.status === "running" || j.status === "awaiting_approval";

  const finalPayload = state.selectedResult?.artifact?.payload;
  const finalText = finalPayload
    ? (finalPayload.answer || finalPayload.summary || finalPayload.output || JSON.stringify(finalPayload, null, 2))
    : (state.selectedResult?.message || "");

  let curiaHtml = "";
  if (d.curia && d.curia.scoreboard && d.curia.scoreboard.length > 0) {
    curiaHtml = `<div class="section-block">
      <h3>Curia Scoreboard (${esc(d.curia.winning_mode || "vote")})</h3>
      <div class="panel"><table class="table">
        <thead><tr><th>Proposal</th><th>Raw</th><th>Weighted</th><th>Reviewers</th><th>Vetoes</th></tr></thead>
        <tbody>${d.curia.scoreboard.map((s) => `<tr>
          <td class="mono">${esc(s.proposal_id)}</td>
          <td class="mono">${s.raw_score}</td>
          <td class="mono">${s.weighted_score}</td>
          <td class="mono">${s.reviewer_count}</td>
          <td class="mono">${s.veto_count}</td>
        </tr>`).join("")}</tbody>
      </table></div>
    </div>`;
  }

  let rageHtml = "";
  if (d.rage_reviews && d.rage_reviews.length > 0) {
    rageHtml = `<div class="section-block">
      <h3>Foreman Review Rounds (${d.rage_reviews.length})</h3>
      <div class="panel"><table class="table">
        <thead><tr><th>Round</th><th>Progress</th><th>Missing / Next</th></tr></thead>
        <tbody>${d.rage_reviews.map((r) => `<tr>
          <td class="mono">#${r.round}</td>
          <td>${esc(r.progress || "—")}</td>
          <td>${esc(r.missing || r.next || "—")}</td>
        </tr>`).join("")}</tbody>
      </table></div>
    </div>`;
  }

  pane.innerHTML = `
    <div class="detail-head">
      <div>
        <h2 class="detail-title">${esc(j.prompt || j.id)}</h2>
        <div class="detail-meta mono">
          <span class="pill ${statusTone(j.status)}">${esc(j.status)}</span>
          <span>id=${esc(j.id)}</span>
          ${j.session_id ? `<span>session=${esc(j.session_id)}</span>` : ""}
          <span>agent=${esc(j.starter_agent || "default")}</span>
          <span>mode=${esc(j.mode || "rage")}</span>
          <span>dir=${esc(j.working_dir)}</span>
        </div>
      </div>
      <div class="detail-actions">
        ${canApprove ? `<button class="btn ok sm" id="act-approve">Approve</button><button class="btn danger sm" id="act-reject">Reject</button>` : ""}
        ${canCancel ? `<button class="btn secondary sm" id="act-cancel">Cancel</button>` : ""}
      </div>
    </div>
    ${j.error ? `<div class="banner error" style="margin:0 0 14px">${esc(j.error)}</div>` : ""}
    ${finalText ? `<div class="section-block"><h3>Final Outcome</h3><pre class="code-box">${esc(finalText)}</pre></div>` : ""}
    ${curiaHtml}
    ${rageHtml}
    <div class="section-block">
      <h3>Event Timeline (${state.liveEvents.length})</h3>
      <div id="live-event-log" class="event-log"></div>
    </div>
  `;

  renderEventLogOnly();
  $("act-approve")?.addEventListener("click", () => jobAction(j.id, "approve"));
  $("act-reject")?.addEventListener("click", () => jobAction(j.id, "reject"));
  $("act-cancel")?.addEventListener("click", () => jobAction(j.id, "cancel"));
}

async function jobAction(id, action) {
  try {
    await apiFetch(`/queue/${encodeURIComponent(id)}/${action}`, { method: "POST", body: "{}" });
    toast(`Job ${action}d`);
    await Promise.all([loadStatus(), loadQueue(), refreshSelectedJob(action === "approve")]);
  } catch (err) {
    showError(`${action} failed: ${err.message}`);
  }
}

// Plans view
async function loadPlans() {
  const body = $("plans-body");
  try {
    const data = await apiFetch("/plans/inbox");
    const items = data?.items || [];
    state.plans = items;
    const pending = items.filter((p) => p.human_approval_required && p.status !== "applied" && p.status !== "rejected").length;
    const badge = $("nav-badge-plans");
    badge.textContent = pending;
    badge.classList.toggle("hidden", pending === 0);

    if (items.length === 0) {
      body.innerHTML = `<div class="empty-state"><p class="empty-title">No execution plans in inbox</p><p class="empty-sub">Execution plans produced by gated tasks appear here for diff review and apply.</p></div>`;
      return;
    }
    body.innerHTML = `<div class="panel"><table class="table">
      <thead><tr><th>Artifact</th><th>Goal</th><th>Status</th><th>Files</th><th>Actions</th></tr></thead>
      <tbody>${items.map((p) => `<tr>
        <td class="mono">${esc(p.artifact_id)}</td>
        <td>${esc(p.goal || p.last_reason || "—")}</td>
        <td><span class="pill ${p.conflict ? "danger" : p.human_approval_required ? "warn" : "ok"}">${esc(p.status)}</span></td>
        <td class="mono">${esc((p.expected_files || []).slice(0, 3).join(", ") || "—")}</td>
        <td>
          <button class="btn secondary sm" data-plan-act="preview" data-id="${esc(p.artifact_id)}" data-sess="${esc(p.session_id)}" data-task="${esc(p.task_id)}">Preview</button>
          <button class="btn ok sm" data-plan-act="apply" data-id="${esc(p.artifact_id)}" data-sess="${esc(p.session_id)}" data-task="${esc(p.task_id)}">Apply</button>
          <button class="btn ghost sm" data-plan-act="rollback" data-id="${esc(p.artifact_id)}" data-sess="${esc(p.session_id)}" data-task="${esc(p.task_id)}">Rollback</button>
        </td>
      </tr>`).join("")}</tbody>
    </table></div><div id="plan-output" style="margin-top:14px"></div>`;

    body.querySelectorAll("[data-plan-act]").forEach((btn) => btn.addEventListener("click", async () => {
      const act = btn.dataset.planAct;
      try {
        const res = await apiFetch(`/plans/${act}`, {
          method: "POST",
          body: JSON.stringify({ artifact_id: btn.dataset.id, session_id: btn.dataset.sess, task_id: btn.dataset.task, dry_run: act === "preview" }),
        });
        $("plan-output").innerHTML = `<pre class="code-box">${esc(JSON.stringify(res, null, 2))}</pre>`;
        toast(`Plan ${act} completed`);
        if (act !== "preview") loadPlans();
      } catch (err) {
        $("plan-output").innerHTML = `<div class="banner error" style="margin:0">${esc(err.message)}</div>`;
      }
    }));
  } catch (err) {
    body.innerHTML = `<div class="banner error" style="margin:0">${esc(err.message)}</div>`;
  }
}

// Agents & Curia view
async function loadAgentsAndCuria() {
  try {
    const [agData, curiaData] = await Promise.all([apiFetch("/agents"), apiFetch("/curia/reputation")]);
    state.agents = agData?.items || [];
    state.curia = curiaData?.items || [];
    renderAgents();
    renderCuria();
    populateAgentSelectors();
  } catch (err) {
    showError(`Failed to load agents: ${err.message}`);
  }
}

function renderAgents() {
  $("agents-count").textContent = `${state.agents.length} configured`;
  if (state.agents.length === 0) {
    $("agents-table").innerHTML = `<div class="empty-state"><p class="empty-title">No coding agents registered</p><p class="empty-sub">Click "Sync & Prune" to auto-discover installed CLIs.</p></div>`;
    return;
  }
  $("agents-table").innerHTML = `<table class="table">
    <thead><tr><th>ID</th><th>Name</th><th>Command</th><th>Status</th><th>Aliases</th></tr></thead>
    <tbody>${state.agents.map((a) => `<tr>
      <td class="mono"><strong>${esc(a.id)}</strong></td>
      <td>${esc(a.display_name)}</td>
      <td class="mono muted">${esc(a.command)}</td>
      <td><span class="pill ${a.availability === "available" ? "ok" : "warn"}">${esc(a.availability)}</span></td>
      <td class="mono muted">${esc((a.aliases || []).join(", ") || "—")}</td>
    </tr>`).join("")}</tbody>
  </table>`;
}

function renderCuria() {
  $("curia-count").textContent = `${state.curia.length} senators`;
  if (state.curia.length === 0) {
    $("curia-table").innerHTML = `<div class="empty-state"><p class="empty-sub">No Curia review history yet. Run a senate task to build reviewer weights.</p></div>`;
    return;
  }
  $("curia-table").innerHTML = `<table class="table">
    <thead><tr><th>Senator</th><th>Effective Weight</th><th>Reviews</th><th>Alignments</th><th>Vetoes</th><th>Arbitrations</th></tr></thead>
    <tbody>${state.curia.map((r) => `<tr>
      <td class="mono"><strong>${esc(r.agent_id)}</strong></td>
      <td class="mono">${r.effective_weight}</td>
      <td class="mono">${r.review_count}</td>
      <td class="mono">${r.alignment_count}</td>
      <td class="mono">${r.veto_count}</td>
      <td class="mono">${r.arbitration_count}</td>
    </tr>`).join("")}</tbody>
  </table>`;
}

async function detectAgents(add, prune) {
  try {
    const rep = await apiFetch("/agents/detect", { method: "POST", body: JSON.stringify({ add, prune_missing: prune }) });
    const parts = [`Found ${(rep.detected || []).length}`];
    if (rep.added?.length) parts.push(`added: ${rep.added.join(", ")}`);
    if (rep.pruned?.length) parts.push(`pruned: ${rep.pruned.join(", ")}`);
    toast(parts.join(" · "));
    await loadAgentsAndCuria();
  } catch (err) {
    showError(`Agent detect failed: ${err.message}`);
  }
}
$("btn-detect-agents").addEventListener("click", () => detectAgents(false, false));
$("btn-sync-agents").addEventListener("click", () => detectAgents(true, true));

// Memory view
async function loadMemoryInfo() {
  try {
    const info = await apiFetch("/memory/info");
    $("memory-backend-tag").textContent = `${info.mode}${info.target ? " · " + info.target : ""}${info.namespace ? " (" + info.namespace + ")" : ""}`;
  } catch (_) {}
}

$("memory-search-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const repo = $("mem-repo").value.trim();
  const query = $("mem-query").value.trim();
  const out = $("memory-results");
  out.innerHTML = `<p class="muted">Searching...</p>`;
  try {
    const rec = await apiFetch("/memory/recall", { method: "POST", body: JSON.stringify({ repo, query, limit: 10 }) });
    const facts = rec.knowledge || [];
    const eps = rec.episodes || [];
    if (facts.length === 0 && eps.length === 0) {
      out.innerHTML = `<div class="empty-state"><p class="empty-sub">No matching memories found.</p></div>`;
      return;
    }
    out.innerHTML = [
      ...facts.map((f) => `<div class="mem-card"><div class="mem-card-head"><span class="pill accent">fact</span><span class="mono">${esc((f.tags || []).join(", "))}</span></div><p class="mem-card-body">${esc(f.text)}</p></div>`),
      ...eps.map((ep) => `<div class="mem-card"><div class="mem-card-head"><span class="pill ${ep.success ? "ok" : "danger"}">${ep.success ? "run ok" : "run fail"}</span><span class="mono">${esc(ep.agent || "")} · ${esc(ep.mode || "")}</span></div><p class="mem-card-body mono">${esc(ep.summary)}</p></div>`),
    ].join("");
  } catch (err) {
    out.innerHTML = `<div class="banner error" style="margin:0">${esc(err.message)}</div>`;
  }
});

$("memory-note-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const repo = $("note-repo").value.trim();
  const fact = $("note-fact").value.trim();
  const tags = $("note-tags").value.split(",").map((s) => s.trim()).filter(Boolean);
  $("note-feedback").textContent = "Saving...";
  try {
    await apiFetch("/memory/note", { method: "POST", body: JSON.stringify({ repo, fact, tags }) });
    $("note-fact").value = "";
    $("note-feedback").textContent = "Saved.";
    toast("Note stored in memory");
  } catch (err) {
    $("note-feedback").textContent = err.message;
  }
});

// New Task Modal
function populateAgentSelectors() {
  const avail = state.agents.filter((a) => a.availability === "available");
  const list = avail.length > 0 ? avail : state.agents;
  const sel = $("task-starter");
  const prev = sel.value;
  sel.innerHTML = list.map((a) => `<option value="${esc(a.id)}">${esc(a.display_name)} (${esc(a.id)})</option>`).join("");
  if (prev && list.some((a) => a.id === prev)) sel.value = prev;
  $("task-delegates").innerHTML = list.map((a) => `
    <label class="check-chip"><input type="checkbox" value="${esc(a.id)}"><span>${esc(a.display_name)}</span></label>
  `).join("");
}

function openModal() {
  if (!$("task-cwd").value) {
    $("task-cwd").value = localStorage.getItem("tagit-last-cwd") || state.jobs[0]?.working_dir || "";
  }
  $("submit-error").textContent = "";
  $("modal-backdrop").classList.remove("hidden");
  $("task-prompt").focus();
}
function closeModal() { $("modal-backdrop").classList.add("hidden"); }

$("btn-new-task").addEventListener("click", openModal);
$("modal-close").addEventListener("click", closeModal);
$("modal-cancel").addEventListener("click", closeModal);
$("modal-backdrop").addEventListener("click", (e) => { if (e.target === $("modal-backdrop")) closeModal(); });
window.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closeModal();
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); openModal(); }
});

$("submit-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const prompt = $("task-prompt").value.trim();
  const working_dir = $("task-cwd").value.trim();
  const mode = $("task-mode").value;
  const starter_agent = $("task-starter").value;
  const delegates = Array.from($("task-delegates").querySelectorAll("input:checked")).map((el) => el.value).filter((id) => id !== starter_agent);
  $("submit-error").textContent = "";
  $("btn-submit-task").disabled = true;
  try {
    const res = await apiFetch("/submit", {
      method: "POST",
      body: JSON.stringify({ prompt, working_dir, mode, starter_agent, delegates }),
    });
    localStorage.setItem("tagit-last-cwd", working_dir);
    $("task-prompt").value = "";
    closeModal();
    toast(`Dispatched ${res.job_id}`);
    setView("queue");
    await Promise.all([loadStatus(), loadQueue()]);
    if (res.job_id) selectJob(res.job_id);
  } catch (err) {
    $("submit-error").textContent = err.message;
  } finally {
    $("btn-submit-task").disabled = false;
  }
});

// Filters & Search
$("queue-filters").addEventListener("click", (e) => {
  const btn = e.target.closest(".seg-btn");
  if (!btn) return;
  state.filter = btn.dataset.filter;
  document.querySelectorAll("#queue-filters .seg-btn").forEach((b) => b.classList.toggle("active", b === btn));
  renderJobList();
});
$("queue-search").addEventListener("input", (e) => { state.search = e.target.value; renderJobList(); });
$("btn-refresh").addEventListener("click", () => refreshAll());

async function refreshAll() {
  await Promise.all([loadStatus(), loadQueue(), loadAgentsAndCuria()]);
  if (state.view === "plans") await loadPlans();
}

initTheme();
refreshAll();
setInterval(() => { loadStatus(); loadQueue(); }, 5000);
