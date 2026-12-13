/**
 * Minimal approval UI. It proxies the investigator API and renders the queue.
 * The compose stack also serves the same flow from the Go process at /ui/.
 *
 *   INVESTIGATOR_URL=http://127.0.0.1:8080 npm start
 */
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

const upstream = process.env.INVESTIGATOR_URL ?? "http://127.0.0.1:8080";
const port = Number(process.env.PORT ?? 5173);

type Investigation = {
  session_id: string;
  status: string;
  message?: string;
  proposal?: unknown;
  outputs?: Record<string, unknown>;
  nodes?: string[];
  error?: string;
};

const server = createServer(async (req, res) => {
  try {
    const url = new URL(req.url ?? "/", "http://localhost");
    if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/webhook/")) {
      await proxy(req, res, url);
      return;
    }
    if (url.pathname === "/" || url.pathname === "/ui") {
      const list = await getJSON<{ investigations: Investigation[] }>("/api/investigations");
      const selected = url.searchParams.get("session");
      const detail = selected
        ? await getJSON<Investigation>("/api/investigations/" + encodeURIComponent(selected))
        : null;
      html(res, render(list.investigations ?? [], detail));
      return;
    }
    res.writeHead(404).end("not found");
  } catch (err) {
    res.writeHead(502, { "content-type": "text/plain" }).end(err instanceof Error ? err.message : "upstream failed");
  }
});

server.listen(port, () => {
  console.log(`approval UI on http://127.0.0.1:${port} -> ${upstream}`);
});

async function proxy(req: IncomingMessage, res: ServerResponse, url: URL): Promise<void> {
  const body = req.method === "GET" || req.method === "HEAD" ? undefined : await readBody(req);
  const upstreamRes = await fetch(upstream + url.pathname + url.search, {
    method: req.method,
    headers: { "content-type": req.headers["content-type"] ?? "application/json" },
    body,
  });
  res.writeHead(upstreamRes.status, { "content-type": upstreamRes.headers.get("content-type") ?? "application/json" });
  res.end(Buffer.from(await upstreamRes.arrayBuffer()));
}

function render(items: Investigation[], detail: Investigation | null): string {
  const rows = items
    .map(
      (item) =>
        `<li><a href="/?session=${encodeURIComponent(item.session_id)}"><strong>${escapeHTML(item.session_id)}</strong> <span>${escapeHTML(item.status)}</span></a></li>`,
    )
    .join("");
  const panel = detail
    ? `<h2>${escapeHTML(detail.session_id)}</h2><p>${escapeHTML(detail.status)}</p><p>${escapeHTML(detail.message ?? "")}</p>${banner(detail)}<pre>${escapeHTML(JSON.stringify(detail.proposal ?? detail.outputs ?? {}, null, 2))}</pre>${actions(detail)}`
    : "<p>Select an investigation.</p>";
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Approvals</title>
<style>body{font:15px/1.5 system-ui;margin:0;background:#fafaf9;color:#1c1917}header,main{padding:16px 24px}main{display:grid;grid-template-columns:260px 1fr;gap:16px}a{color:inherit;text-decoration:none}li{margin:8px 0}pre{background:#1c1917;color:#f5f5f4;padding:12px;border-radius:8px;white-space:pre-wrap}button{font:inherit;color:#fff;border:0;border-radius:6px;padding:8px 12px;margin-right:8px;cursor:pointer}.ok{background:#166534}.no{background:#9a3412}</style>
</head><body><header><h1>Payments incident approvals</h1><p>Proposals come from the investigator. This page only records a human decision.</p></header>
<main><section><h2>Queue</h2><ul>${rows || "<li>No investigations yet.</li>"}</ul></section><section>${panel}</section></main>
<script>
async function decide(id, approved) {
  const approver = prompt("Approver", "dipjyoti") || "dipjyoti";
  const res = await fetch("/api/investigations/" + encodeURIComponent(id) + "/decision", {
    method: "POST", headers: {"content-type": "application/json"},
    body: JSON.stringify({approved, approver})
  });
  if (!res.ok) alert(await res.text());
  location.reload();
}
</script></body></html>`;
}

function banner(item: Investigation): string {
  const proposal = item.proposal as { action?: string } | undefined;
  const action = proposal?.action ?? "";
  if (action === "activate-rule-shadow") {
    return "<p><strong>Shadow mode.</strong> Approving stores the rule. It does not block customers.</p>";
  }
  if (action === "refund" || action === "chargeback" || action === "provisional-credit") {
    return "<p><strong>Money movement.</strong> The dispute id and amount are bound into the approval token.</p>";
  }
  return "";
}

function actions(item: Investigation): string {
  if (item.status !== "awaiting_approval") return "";
  const id = JSON.stringify(item.session_id);
  return `<p><button class="ok" onclick='decide(${id}, true)'>Approve</button><button class="no" onclick='decide(${id}, false)'>Reject</button></p>`;
}

async function getJSON<T>(path: string): Promise<T> {
  const res = await fetch(upstream + path);
  if (!res.ok) throw new Error(path + " " + res.status);
  return (await res.json()) as T;
}

function html(res: ServerResponse, body: string): void {
  res.writeHead(200, { "content-type": "text/html; charset=utf-8" }).end(body);
}

function readBody(req: IncomingMessage): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    req.on("data", (c: Buffer) => chunks.push(c));
    req.on("end", () => resolve(Buffer.concat(chunks)));
    req.on("error", reject);
  });
}

function escapeHTML(value: string): string {
  return value.replace(/[&<>"']/g, (ch) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[ch] ?? ch);
}
