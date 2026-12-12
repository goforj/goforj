import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";

let browser;
before(async () => {
  browser = await chromium.launch(
    process.env.CHROME_BIN ? { executablePath: process.env.CHROME_BIN } : { channel: "chrome" },
  );
});
after(() => browser?.close());

const root = "http://localhost/lighthouse/";
const agents = [
  { source: "jobs", capabilities: ["jobs", "queue", "queue:resources"] },
  { source: "scheduler", capabilities: ["schedule"] },
  { source: "http", capabilities: ["routes"] },
].map((a) => ({ ...a, started_at: new Date().toISOString(), last_seen: new Date().toISOString() }));
const resources = [
  { name: "default", driver: "sync", queue: "mail", default: true, pause: true, admin: false },
  { name: "outbox", driver: "redis", queue: "mail", workers: 3, pause: true, admin: true },
];
const summary = (source, name, index) => ({
  trace_id: "capture-" + index,
  agent_key: source,
  otel_trace_id: "abc123",
  name,
  source,
  status: index === 2 ? "error" : "ok",
  labels:
    source === "jobs" ? { connection: "outbox", driver: "redis", queue: "mail", attempt: "1", job_id: "n1" } : {},
  max_query_ms: source === "http" ? 120 : 0,
  duration_ms: 700,
  started_at: new Date(Date.now() - (4 - index) * 1000).toISOString(),
  event_count: 2,
});
const records = [summary("jobs", "SendReceipt", 2), summary("http", "GET /orders", 1)];

async function consolePage(t, options = {}) {
  const captures = options.records || records;
  const page = await browser.newPage({ viewport: { width: 1440, height: 960 } });
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  await page.route("**/*", (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname.slice("/lighthouse/".length);
    const json = (value) => route.fulfill({ json: value });
    if (path === "auth") {
      options.status = 200;
      return json({});
    }
    if (path === "api/agents") {
      if (options.offline) return route.abort();
      if (options.status && options.status !== 200) return route.fulfill({ status: options.status });
      return json(options.agents ?? agents);
    }
    if (path === "api/local") return options.localError ? route.abort() : json({ local: false });
    if (path === "api/about")
      return json({
        environment: {
          app_name: "Workshop",
          module: "example.com/workshop",
          environment: "local",
          go_version: "1.27",
          goforj_version: "v1",
        },
        network: { app_url: "http://localhost:3000" },
      });
    if (path === "api/inspect")
      return json({
        inspects: captures.filter(
          (r) => !url.searchParams.has("source") || r.source === url.searchParams.get("source"),
        ),
      });
    if (path.startsWith("api/inspect/"))
      return json({
        summary: captures.find((r) => path.endsWith(r.trace_id)),
        events: [
          {
            seq: 1,
            kind: "query",
            name: "select",
            at: new Date().toISOString(),
            attributes: { shape: "SELECT * FROM orders", raw_sql: "SELECT 1", duration_ms: 120 },
          },
          {
            seq: 2,
            kind: "queue",
            name: "dispatch",
            at: new Date().toISOString(),
            attributes: { driver: "redis", queue: "mail", job_name: "SendReceipt" },
          },
        ],
      });
    return route.fulfill({
      path: fileURLToPath(
        new URL("../../dist/" + (path.startsWith("assets/") ? path : "index.html"), import.meta.url),
      ),
    });
  });
  const commands = [];
  await page.routeWebSocket("**/*", (socket) => {
    options.socket = socket;
    socket.onMessage((raw) => {
      const {
        destination,
        id,
        payload: { name, params },
      } = JSON.parse(raw);
      const op = params.operation || name;
      commands.push({ destination, name, op, ...params });
      const reply = (data, error) =>
        socket.send(
          JSON.stringify({
            type: "response",
            reply_to: id,
            source: destination,
            payload: { ok: !error, data, error },
          }),
        );
      if (options.delay && op === "queue:jobs") {
        options.ready();
        options.release = () => reply({ total: 1, jobs: [{ id: "stale", type: "OldJob" }] });
        return;
      }
      if (op === "queue:resources") return reply({ resources });
      if (op === "queue:queues")
        return reply({
          queues: [
            { name: "mail", pending: 2, active: 1, failed: 0, processed: 4, retry: 0, scheduled: 0, archived: 0 },
          ],
        });
      if (op === "queue:jobs")
        return reply({
          total: 51,
          jobs: [
            {
              id: "job-" + params.page,
              type: "bus:job",
              application_type: "SendReceipt",
              payload: '{"receipt":34}',
              attempt: 1,
              max_retry: 3,
            },
          ],
        });
      if (op === "queue:metrics:all") return reply({ points_by_queue: {} });
      if (op === "queue:pause") return reply(null, "Driver unavailable");
      if (options.deferSchedules && op === "schedule:list") {
        options.scheduleRequested(() => reply({ schedules: [] }));
        return;
      }
      if (op.startsWith("schedule:"))
        return reply({
          schedules: [
            {
              id: "daily",
              name: "SendReceipt",
              type: "job",
              schedule: "Every minute",
              tags: ["billing"],
              handler: "Send",
              next_run: new Date(Date.now() + 58000).toISOString(),
            },
          ],
        });
      if (op === "routes:list")
        return reply({ routes: [{ path: "/orders", methods: ["GET"], handler: "Orders" }] });
      return reply({});
    });
  });
  page.on("dialog", (d) => d.accept());
  const shot = async (name) => {
    if (process.env.LIGHTHOUSE_SCREENSHOTS)
      await page.screenshot({
        animations: "disabled",
        path: process.env.LIGHTHOUSE_SCREENSHOTS + "/" + name + ".png",
      });
  };
  return { page, commands, shot };
}

test("bootstrap distinguishes offline, service failure and a valid login return path", async (t) => {
  const options = { offline: true };
  const { page } = await consolePage(t, options);
  await page.goto(root + "inspect/jobs?inspect=capture-2");
  await page.getByText("Retry connection").waitFor();
  options.offline = false;
  options.status = 503;
  await page.reload();
  await page.getByText("Retry connection").waitFor();
  options.status = 401;
  await page.reload();
  await page.getByLabel("Username").fill("demo");
  await page.getByLabel("Password", { exact: true }).fill("test");
  await page.getByRole("button", { name: "Log in" }).click();
  await page.waitForURL("**/inspect/jobs?inspect=capture-2");
});

test("zero agents show missing telemetry even when local editor detection fails", async (t) => {
  const { page } = await consolePage(t, { agents: [], localError: true });
  await page.goto(root);
  await page.getByText("Waiting for a queue agent.").waitFor();
  assert.equal(await page.locator(".dashboard-queues").count(), 0);
});

test("health, slow SQL and related jobs use distinct capture links", async (t) => {
  const { page, shot } = await consolePage(t);
  await page.goto(root);
  await page.getByText("3 workers", { exact: false }).waitFor();
  await shot("dashboard");
  await page.getByText("GET /orders").first().click();
  await page.getByLabel("Filter timeline").waitFor();
  assert.equal(await page.getByLabel("Filter timeline").inputValue(), "slow");
  await page.getByText("Captured SQL").click();
  await page.getByText("SELECT 1", { exact: true }).waitFor();
  await shot("workflow");
  await page.getByLabel("Related executions").getByText("SendReceipt").click();
  await page.waitForURL("**/inspect/jobs?inspect=capture-2");
  await page.getByText("n1", { exact: true }).waitFor();
  await page.getByLabel("Filter by queue connection").selectOption("outbox · redis");
  await page.waitForURL((url) => url.searchParams.get("connection") === "outbox · redis");
});

test("same queue name on two drivers, paged jobs, failures and lost selections", async (t) => {
  const options = {};
  const { page, commands, shot } = await consolePage(t, options);
  await page.goto(root + "queues");
  await page.getByText(/This driver reports/).waitFor();
  assert.ok(!commands.some((c) => c.op === "queue:jobs"));
  await page.getByLabel("Connection", { exact: true }).selectOption("outbox");
  await page.getByRole("button", { name: "job-1" }).click();
  await page.getByText("Inspect this job type", { exact: false }).waitFor();
  await page.getByText("Transport payload · bus:job").waitFor();
  assert.equal(
    new URL(
      await page.getByText("Inspect this job type", { exact: false }).evaluate((a) => a.href),
    ).searchParams.get("execution"),
    "SendReceipt",
  );
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await page.getByRole("button", { name: "job-2" }).waitFor();
  await shot("queues");
  await page.getByRole("button", { name: "Pause mail" }).click();
  await page
    .getByText(/Driver unavailable/)
    .first()
    .waitFor();
  const action = commands.find((c) => c.op === "queue:pause");
  assert.deepEqual(
    [action.destination, action.name, action.resource, action.driver, action.queue],
    ["jobs", "queue:resource", "outbox", "redis", "mail"],
  );
  options.socket.send(
    JSON.stringify({ type: "event", payload: { agents: [{ source: "other", capabilities: ["queue"] }] } }),
  );
  await page.getByText(/Selected agent unavailable/).waitFor();
  assert.equal(await page.getByRole("button", { name: "Pause mail" }).count(), 0);
});

test("scheduler sends the selected agent a one-off run and fits narrow screens", async (t) => {
  const { page, commands, shot } = await consolePage(t);
  await page.goto(root + "schedules");
  await page.getByRole("button", { name: "Run once" }).click();
  await page.getByText("Manual run requested").first().waitFor();
  assert.ok(
    commands.some((c) => c.op === "schedule:restart" && c.destination === "scheduler" && c.id === "daily"),
  );
  await shot("schedules");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Run once" }).scrollIntoViewIfNeeded();
  await shot("schedules-mobile");
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390);
});

test("slow job results cannot overwrite a newer connection", { timeout: 20000 }, async (t) => {
  const options = { delay: true };
  const ready = new Promise((resolve) => (options.ready = resolve));
  const { page } = await consolePage(t, options);
  await page.goto(root + "queues?agent=jobs&resource=outbox&queue=mail");
  await page.getByText("Loading jobs…").waitFor();
  await ready;
  await page.getByLabel("Connection", { exact: true }).selectOption("default");
  await page.getByText(/This driver reports/).waitFor();
  options.release();
  await page.getByLabel("Connection", { exact: true }).selectOption("outbox");
  await page.getByText("Loading jobs…").waitFor();
  assert.equal(await page.getByText("stale", { exact: true }).count(), 0);
});

test("a dropped socket freezes navigation and recovers", async (t) => {
  const options = {};
  const { page } = await consolePage(t, options);
  await page.goto(root + "schedules");
  await page.getByRole("button", { name: "Run once" }).waitFor();
  options.socket.close();
  await page.getByText("Reconnecting to Lighthouse").waitFor();
  await page.getByText("Live", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Run once" }).waitFor();
});

test("mobile controls stay in the viewport in both themes", async (t) => {
  const { page, shot } = await consolePage(t);
  await page.setViewportSize({ width: 390, height: 844 });
  for (const [path, control] of [
    ["queues", "Pause mail"],
    ["schedules", "Run once"],
    ["inspect/requests", "Refresh"],
  ]) {
    await page.goto(root + path);
    const button = page.getByRole("button", { name: control, exact: true }).first();
    await button.waitFor();
    for (const theme of ["dark", "light"]) {
      if (theme === "light") await page.getByRole("switch", { name: "Switch to light mode" }).click();
      await button.scrollIntoViewIfNeeded();
      await shot(path.replace("/", "-") + "-" + theme);
      const box = await button.boundingBox();
      assert.ok(box.x >= 0 && box.x + box.width <= 391, path);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390);
      if (theme === "light") await page.getByRole("switch", { name: "Switch to dark mode" }).click();
    }
  }
});

test("job and schedule links keep the selected agent, physical queue and exact name", async (t) => {
  const job = records[0];
  const schedule = { ...job, source: "scheduler", agent_key: "scheduler", trace_id: "daily" };
  const { page } = await consolePage(t, {
    records: [
      job,
      { ...job, trace_id: "other-job", agent_key: "other/jobs" },
      { ...job, trace_id: "other-queue", labels: { ...job.labels, queue: "mail-archive" } },
      schedule,
      { ...schedule, trace_id: "other-run", agent_key: "other/scheduler" },
      { ...schedule, trace_id: "other-task", name: "SendReceiptCopy" },
    ],
  });
  await page.goto(root + "queues?agent=jobs&resource=outbox&queue=mail");
  await page.getByText("Inspect job executions", { exact: false }).click();
  await page.getByText("1 job", { exact: true }).waitFor();
  await page.getByText("Queue · mail", { exact: true }).waitFor();
  await page.getByText("Clear filters").click();
  await page.getByText("3 jobs", { exact: true }).waitFor();
  await page.goto(root + "schedules?agent=scheduler");
  await page.getByText("Run history").click();
  await page.getByText("1 schedule", { exact: true }).waitFor();
  await page.getByText("Agent · scheduler", { exact: true }).waitFor();
});

test(
  "a replacement scheduler must supply its own inventory before controls are enabled",
  { timeout: 15000 },
  async (t) => {
    const options = {};
    const requested = new Promise((resolve) => (options.scheduleRequested = resolve));
    const { page } = await consolePage(t, options);
    await page.goto(root + "schedules");
    const action = page.getByRole("button", { name: "Run once" });
    await action.waitFor();
    options.deferSchedules = true;
    const replacement = agents.map((agent) => ({ ...agent, connected_at: new Date().toISOString() }));
    options.socket.send(JSON.stringify({ type: "event", payload: { agents: replacement } }));
    await action.waitFor({ state: "detached" });
    assert.equal(await page.getByRole("button", { name: "Pause all" }).count(), 0);
    const finish = await requested;
    finish();
    await page.getByRole("button", { name: "Pause all" }).waitFor();
    assert.equal(await action.count(), 0);
  },
);
