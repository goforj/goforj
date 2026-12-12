import { reactive } from "vue";
import { lighthousePath, lighthouseWSURL } from "../lib/base-path";

type AgentInfo = {
  id: string;
  key?: string;
  group_key?: string;
  instance_key?: string;
  source: string;
  runtime_source?: string;
  app?: string;
  project?: string;
  env: string;
  capabilities: string[];
  last_seen?: string;
  started_at?: string;
  connected_at?: string;
  host?: string;
  instance_id?: string;
  instance_kind?: string;
  version?: string;
};

type RouteEntry = {
  path: string;
  handler: string;
  methods: string[];
  middlewares: string[];
  source?: string;
};

type ScheduleInfo = {
  id: string;
  name: string;
  type: string;
  schedule: string;
  handler: string;
  handler_raw?: string;
  next: string;
  next_run: string;
  tags: string[];
  paused?: boolean;
  source?: string;
};

type LogEntry = {
  level: string;
  message: string;
  source: string;
  time: string;
  fields: Record<string, any>;
  _fieldsText?: string;
  _levelLower?: string;
  _messageLower?: string;
  _sourceLower?: string;
  _timeLabel?: string;
};

export type DevwatchLine = {
  line: string;
  stream: string;
  timestamp: string;
  id?: number;
  watcher?: string;
};

export type EditorTarget = "vscode" | "goland";
type EditorRequest = {
  path?: string;
  line?: number;
  target: EditorTarget;
  symbol?: string;
};

export type DevwatchSnapshot = {
  lines: DevwatchLine[];
  watchers?: Record<string, DevwatchLine[]>;
  watcherOrder?: string[];
};

type LighthouseState = {
  agents: AgentInfo[];
  agentError: boolean;
  scheduleErrors: Record<string, string>;
  selectedAgent: string;
  routes: RouteEntry[];
  routesByAgent: Record<string, RouteEntry[]>;
  editorSymbolAvailability: Record<string, boolean>;
  schedules: ScheduleInfo[];
  schedulesByAgent: Record<string, ScheduleInfo[]>;
  schedulesPausedAllByAgent: Record<string, boolean>;
  logs: LogEntry[];
  devwatch: DevwatchLine[];
  authenticated: boolean;
  bootstrapped: boolean;
  localClient: boolean;
  socketConnected: boolean;
  reconnecting: boolean;
  socketEverConnected: boolean;
  devwatchConnected: boolean;
  logLimit: number;
  devwatchLimit: number;
  devwatchWatchers: string[];
};

const state = reactive<LighthouseState>({
  agents: [],
  agentError: false,
  scheduleErrors: {},
  selectedAgent: "",
  routes: [],
  routesByAgent: {},
  editorSymbolAvailability: {},
  schedules: [],
  schedulesByAgent: {},
  schedulesPausedAllByAgent: {},
  logs: [],
  devwatch: [],
  authenticated: false,
  bootstrapped: false,
  localClient: false,
  socketConnected: false,
  reconnecting: false,
  socketEverConnected: false,
  devwatchConnected: false,
  logLimit: 5000,
  devwatchLimit: 400,
  devwatchWatchers: [],
});

let socket: WebSocket | null = null;
let devwatchSocket: WebSocket | null = null;
const pending = new Map<string, { target: string; finish: (result: CommandResult) => void }>();
let socketReady: Promise<void> | null = null;
let reconnectTimer: number | null = null;
let reconnectAttempts = 0;
let devwatchReady: Promise<void> | null = null;
let devwatchReconnectTimer: number | null = null;
let devwatchReconnectAttempts = 0;
let agentsPollTimer: number | null = null;
const commandPrefix = Array.from(crypto.getRandomValues(new Uint32Array(3))).join("-");
let commandSeq = 0;
const reconnectDelayMs = 1000;
const devwatchQueue: DevwatchLine[] = [];
let devwatchFlushHandle: number | null = null;
export type DevwatchUpdate =
  | { kind: "snapshot"; snapshot: DevwatchSnapshot }
  | { kind: "append"; line: DevwatchLine };
const devwatchSubscribers = new Set<(update: DevwatchUpdate) => void>();

const emitDevwatchUpdate = (update: DevwatchUpdate) => {
  devwatchSubscribers.forEach((subscriber) => subscriber(update));
};

const subscribeDevwatch = (subscriber: (update: DevwatchUpdate) => void) => {
  devwatchSubscribers.add(subscriber);
  return () => devwatchSubscribers.delete(subscriber);
};

const devwatchWatcherSet = new Set<string>();

const formatLogTime = (value: string) => {
  if (!value) return "--";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  return date.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
};

const formatLogFieldValue = (value: any) => {
  if (value === null || value === undefined) return "";
  if (typeof value === "object") {
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }
  return String(value);
};

const formatLogFields = (fields: Record<string, any>) => {
  if (!fields) return "";
  return Object.entries(fields)
    .map(([key, value]) => `${key}=${formatLogFieldValue(value)}`)
    .join(" · ");
};

const normalizeLog = (log: LogEntry): LogEntry => {
  const level = log.level || "";
  const message = log.message || "";
  const source = log.source || "";
  const fieldsText = formatLogFields(log.fields || {});
  return {
    ...log,
    _fieldsText: fieldsText,
    _levelLower: level.toLowerCase(),
    _messageLower: message.toLowerCase(),
    _sourceLower: source.toLowerCase(),
    _timeLabel: formatLogTime(log.time),
  };
};

const flushDevwatchQueue = () => {
  devwatchFlushHandle = null;
  if (devwatchQueue.length === 0) {
    return;
  }
  const linesToAppend = devwatchQueue.splice(0, devwatchQueue.length);
  state.devwatch = [...state.devwatch, ...linesToAppend].slice(-state.devwatchLimit);
  linesToAppend.forEach((line) => emitDevwatchUpdate({ kind: "append", line }));
};

const scheduleDevwatchFlush = () => {
  if (devwatchFlushHandle !== null) {
    return;
  }
  devwatchFlushHandle = window.requestAnimationFrame(flushDevwatchQueue);
};

let inventoryVersion = 0;
const fetchAgents = async () => {
  const version = ++inventoryVersion;
  const res = await fetch(lighthousePath("/api/agents"), { signal: AbortSignal.timeout(10000) });
  if (version !== inventoryVersion) return;
  if (res.status === 401) {
    state.authenticated = false;
    stopAgentsPoll();
    disconnectSocket();
    return;
  }
  if (!res.ok) throw new Error("Agent inventory unavailable");
  const agents = (await res.json()) as AgentInfo[];
  if (version !== inventoryVersion) return;
  syncAgents(agents);
  state.authenticated = true;
};

const fetchLocal = async () => {
  const res = await fetch(lighthousePath("/api/local"), { signal: AbortSignal.timeout(5000) }).catch(() => null);
  state.localClient = false;
  if (res?.status === 401) {
    state.authenticated = false;
    disconnectSocket();
    return;
  }
  if (!res?.ok) return;
  const payload = await res.json().catch(() => null);
  state.localClient = payload?.local === true;
};

const stopAgentsPoll = () => {
  if (agentsPollTimer === null) return;
  window.clearInterval(agentsPollTimer);
  agentsPollTimer = null;
};

const requestRoutes = (target = "http") => sendCommand(target, "routes:list", {});

const requestSchedules = async (target = "scheduler") => {
  const started = state.agents.find(agent => agent.source === target)?.connected_at;
  const result = await sendCommand(target, "schedule:list", {});
  if (state.agents.some(agent => agent.source === target && agent.connected_at === started)) {
    state.scheduleErrors[target] = result.ok ? "" : result.error || "Unable to read schedules";
  }
};

const handleResponse = (payload: any, source?: string) => {
  if (!payload.ok || !payload.data) return;
  if (source && source !== "control" && !state.agents.some(agent => agent.source === source)) return;
  const data = typeof payload.data === "string" ? JSON.parse(payload.data) : payload.data;
  if (data.routes) {
    const routes = data.routes.map((route: RouteEntry) => ({
      ...route,
      source,
      methods: route.methods || [],
      middlewares: route.middlewares || [],
    }));
    if (source) {
      state.routesByAgent[source] = routes;
      state.routes = Object.values(state.routesByAgent).flat();
    } else {
      state.routes = routes;
    }
  }
  if (data.schedules) {
    const schedules = data.schedules.map((schedule: ScheduleInfo) => ({
      ...schedule,
      source,
      tags: schedule.tags || [],
    }));
    if (source) {
      state.schedulesByAgent[source] = schedules;
      state.schedules = Object.values(state.schedulesByAgent).flat();
    } else {
      state.schedules = schedules;
    }
  }
  if (Object.prototype.hasOwnProperty.call(data, "paused_all")) {
    const key = source || "scheduler";
    state.schedulesPausedAllByAgent[key] = Boolean(data.paused_all);
  }
  if (data.logs) {
    state.logs = data.logs.map((log: LogEntry) => normalizeLog(log));
  }
};

const handleEvent = (payload: any) => {
  if (payload.agents) {
    syncAgents(payload.agents as AgentInfo[]);
    return;
  }
  if (!payload.log) return;
  const normalized = normalizeLog(payload.log as LogEntry);
  state.logs = [normalized, ...state.logs].slice(0, state.logLimit);
};

const connectSocket = () => {
  if (!state.authenticated) {
    return null;
  }
  if (socket && socket.readyState === WebSocket.OPEN) {
    return socket;
  }
  if (socket && socket.readyState === WebSocket.CONNECTING) {
    return socket;
  }
  const url = lighthouseWSURL("/ws/console");
  const current = new WebSocket(url);
  socket = current;
  socketReady = new Promise((resolve) => {
    socket?.addEventListener("open", () => {
      if (current !== socket) return;
      socketReady = null;
      resolve();
    });
  });
  socket.addEventListener("open", () => {
    if (current !== socket) return;
    reconnectAttempts = 0;
    state.socketConnected = true;
    state.socketEverConnected = true;
    state.reconnecting = false;
    void fetchAgents().catch(() => { state.agentError = true; });
    requestRoutesAll();
    requestSchedulesAll();
    requestLogHistory();
  });
  const lost = () => {
    if (current !== socket) return;
    socketReady = null;
    socket = null;
    state.socketConnected = false;
    state.reconnecting = state.authenticated && state.socketEverConnected;
    failPending();
    scheduleReconnect();
  };
  current.addEventListener("close", lost);
  current.addEventListener("error", lost);
  current.addEventListener("message", (event) => {
    if (current !== socket) return;
    try {
      const msg = JSON.parse(event.data);
      if (msg.type === "response") {
        const payload =
          typeof msg.payload === "string" ? JSON.parse(msg.payload || "{}") : msg.payload || {};
        const command = pending.get(msg.reply_to);
        if (command) command.finish(payload);
        else if (!msg.reply_to?.startsWith("logs-")) return;
        handleResponse(payload, msg.source);
        return;
      }
      if (msg.type === "event") {
        const payload =
          typeof msg.payload === "string" ? JSON.parse(msg.payload || "{}") : msg.payload || {};
        handleEvent(payload);
      }
    } catch {
      return;
    }
  });
  return socket;
};

const connectDevwatch = () => {
  if (!state.authenticated) {
    return null;
  }
  if (devwatchSocket && devwatchSocket.readyState === WebSocket.OPEN) {
    return devwatchSocket;
  }
  if (devwatchSocket && devwatchSocket.readyState === WebSocket.CONNECTING) {
    return devwatchSocket;
  }
  const url = lighthouseWSURL("/ws/devwatch");
  devwatchSocket = new WebSocket(url);
  devwatchReady = new Promise((resolve) => {
    devwatchSocket?.addEventListener("open", () => {
      devwatchReady = null;
      resolve();
    });
  });
  devwatchSocket.addEventListener("open", () => {
    state.devwatchConnected = true;
    devwatchReconnectAttempts = 0;
    if (!state.socketConnected) {
      connectSocket();
    }
    void fetchAgents().catch(() => { state.agentError = true; });
    requestRoutesAll();
    requestSchedulesAll();
    requestLogHistory();
  });
  devwatchSocket.addEventListener("close", () => {
    devwatchReady = null;
    devwatchSocket = null;
    state.devwatchConnected = false;
    scheduleDevwatchReconnect();
  });
  devwatchSocket.addEventListener("error", () => {
    devwatchReady = null;
    devwatchSocket = null;
    state.devwatchConnected = false;
    scheduleDevwatchReconnect();
  });
  devwatchSocket.addEventListener("message", (event) => {
    try {
      const msg = JSON.parse(event.data);
      if (msg.type !== "devwatch") return;
      const payload =
        typeof msg.payload === "string" ? JSON.parse(msg.payload || "{}") : msg.payload || {};
      if (payload.lines) {
        const watchers =
          payload.watchers && typeof payload.watchers === "object"
            ? (payload.watchers as Record<string, DevwatchLine[]>)
            : undefined;
        const watcherOrder = Array.isArray(payload.watcher_order)
          ? (payload.watcher_order as string[])
          : undefined;
        state.devwatch = payload.lines;
        const watchersList =
          (watcherOrder && watcherOrder.length > 0
            ? watcherOrder
            : watchers
            ? Object.keys(watchers)
            : []
          ).filter(Boolean);
        state.devwatchWatchers = watchersList;
        devwatchWatcherSet.clear();
        watchersList.forEach((name) => devwatchWatcherSet.add(name));
        emitDevwatchUpdate({
          kind: "snapshot",
          snapshot: {
            lines: payload.lines,
            watchers,
            watcherOrder,
          },
        });
        devwatchQueue.length = 0;
        if (devwatchFlushHandle !== null) {
          window.cancelAnimationFrame(devwatchFlushHandle);
          devwatchFlushHandle = null;
        }
        return;
      }
      if (payload.line) {
        devwatchQueue.push(payload.line);
        const watcherName = payload.line.watcher ?? "";
        if (watcherName && !devwatchWatcherSet.has(watcherName)) {
          devwatchWatcherSet.add(watcherName);
          state.devwatchWatchers = [...state.devwatchWatchers, watcherName];
        }
        if (devwatchQueue.length >= 64) {
          flushDevwatchQueue();
          return;
        }
        scheduleDevwatchFlush();
      }
    } catch {
      return;
    }
  });
  return devwatchSocket;
};

const scheduleDevwatchReconnect = () => {
  if (!state.authenticated) {
    return;
  }
  if (devwatchReconnectTimer) {
    return;
  }
  devwatchReconnectTimer = window.setTimeout(() => {
    devwatchReconnectTimer = null;
    devwatchReconnectAttempts += 1;
    connectDevwatch();
  }, reconnectDelayMs);
};

const waitForDevwatch = async () => {
  connectDevwatch();
  if (devwatchSocket && devwatchSocket.readyState === WebSocket.OPEN) {
    return;
  }
  if (devwatchReady) {
    await Promise.race([
      devwatchReady,
      new Promise((_, reject) => setTimeout(() => reject(new Error("devwatch not connected")), 2000)),
    ]);
  }
};

const sendDevwatchControl = (action: string) => {
  if (!devwatchSocket || devwatchSocket.readyState !== WebSocket.OPEN) {
    return waitForDevwatch().then(() => sendDevwatchControl(action));
  }
  devwatchSocket.send(
    JSON.stringify({
      type: "devwatch-control",
      payload: { action },
    })
  );
};

const openEditor = async (payload: EditorRequest) => {
  if (!payload.path && !payload.symbol) {
    throw new Error("missing file path or symbol");
  }
  const res = await fetch(lighthousePath("/api/editor"), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      path: payload.path,
      line: payload.line ?? 1,
      target: payload.target,
      symbol: payload.symbol,
    }),
  });
  if (!res.ok) {
    let reason = "failed to open editor";
    try {
      const text = await res.text();
      if (text) {
        reason = text;
      }
    } catch {
      //
    }
    throw new Error(reason);
  }
};

const validateEditorSymbols = async (symbols: string[]) => {
  const unique = Array.from(
    new Set(
      symbols
        .map((symbol) => String(symbol || "").trim().replace(/^#/, ""))
        .filter(Boolean)
    )
  );
  const unresolved = unique.filter((symbol) => state.editorSymbolAvailability[symbol] === undefined);
  if (unresolved.length === 0) {
    return state.editorSymbolAvailability;
  }

  const res = await fetch(lighthousePath("/api/editor/symbols"), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ symbols: unresolved }),
  });
  if (!res.ok) {
    throw new Error("failed to validate editor symbols");
  }

  const payload = (await res.json()) as {
    symbols?: Array<{ symbol: string; exists: boolean }>;
  };
  for (const entry of payload.symbols || []) {
    const symbol = String(entry.symbol || "").trim();
    if (!symbol) continue;
    state.editorSymbolAvailability[symbol] = Boolean(entry.exists);
  }

  return state.editorSymbolAvailability;
};

const canOpenEditorSymbol = (symbol?: string) => {
  const trimmed = String(symbol || "").trim().replace(/^#/, "");
  if (!trimmed) {
    return false;
  }
  return state.editorSymbolAvailability[trimmed] === true;
};

const scheduleReconnect = () => {
  if (!state.authenticated) {
    return;
  }
  if (reconnectTimer) {
    return;
  }
  reconnectTimer = window.setTimeout(() => {
    reconnectTimer = null;
    reconnectAttempts += 1;
    connectSocket();
  }, reconnectDelayMs);
};

const syncAgents = (agents: AgentInfo[]) => {
  inventoryVersion++;
  const next = agents.map(normalizeAgent).sort(compareAgents);
  const current = new Map(next.map(agent => [agent.source, agent]));
  const previous = new Map<string, AgentInfo>();
  for (const old of state.agents) {
    const agent = current.get(old.source);
    const sameSession = agent && agent.connected_at === old.connected_at;
    if (sameSession) previous.set(old.source, old);
    else failPending(old.source);
    if (!sameSession || !agent.capabilities.includes("routes")) {
      delete state.routesByAgent[old.source];
    }
    if (!sameSession || !agent.capabilities.includes("schedule")) {
      delete state.schedulesByAgent[old.source];
      delete state.schedulesPausedAllByAgent[old.source];
      delete state.scheduleErrors[old.source];
    }
  }
  state.agents = next;
  state.agentError = false;
  state.routes = Object.values(state.routesByAgent).flat();
  state.schedules = Object.values(state.schedulesByAgent).flat();
  if (state.socketConnected) {
    for (const agent of state.agents) {
      const old = previous.get(agent.source);
      if (agent.capabilities.includes("routes") && !old?.capabilities.includes("routes")) void requestRoutes(agent.source);
      if (agent.capabilities.includes("schedule") && !old?.capabilities.includes("schedule")) void requestSchedules(agent.source);
    }
  }
  if (state.agents.length > 0) {
    const hasSelected = state.agents.some((agent) => agent.source === state.selectedAgent);
    if (!hasSelected) {
      state.selectedAgent = state.agents[0].source;
    }
  } else {
    state.selectedAgent = "";
  }
};

const normalizeAgent = (agent: AgentInfo): AgentInfo => {
  const runtimeSource = (agent.runtime_source || agent.source || "app").trim();
  const appName = (agent.app || "app").trim();
  const groupKey = (agent.group_key || agentGroupKey(appName, runtimeSource)).trim();
  const instanceKey = (agent.instance_key || agent.instance_id || agent.host || "").trim();
  const key = (agent.key || agentKey(groupKey, instanceKey)).trim();
  return {
    ...agent,
    key,
    source: key,
    group_key: groupKey,
    instance_key: instanceKey,
    runtime_source: runtimeSource,
    app: appName,
  };
};

const agentGroupKey = (appName: string, source: string) => {
  if (!appName || appName === "app") return source || "app";
  return `${appName}/${source || "app"}`;
};

const agentKey = (groupKey: string, instanceKey: string) => {
  if (!instanceKey) return groupKey || "app";
  return `${groupKey || "app"}/${instanceKey.replaceAll("/", "_")}`;
};

const compareAgents = (a: AgentInfo, b: AgentInfo) => {
  const appCompare = (a.app || "app").localeCompare(b.app || "app");
  if (appCompare !== 0) return appCompare;
  const sourceCompare = (a.runtime_source || a.source).localeCompare(b.runtime_source || b.source);
  if (sourceCompare !== 0) return sourceCompare;
  return (a.instance_key || "").localeCompare(b.instance_key || "");
};

const waitForSocket = async () => {
  connectSocket();
  if (socket && socket.readyState === WebSocket.OPEN) {
    return;
  }
  if (socketReady) {
    await Promise.race([
      socketReady,
      new Promise((_, reject) => setTimeout(() => reject(new Error("socket not connected")), 2000)),
    ]);
  }
};

const requestRoutesAll = () => {
  state.agents
    .filter((agent) => agent.capabilities.includes("routes"))
    .forEach((agent) => requestRoutes(agent.source));
};

const requestSchedulesAll = () => {
  state.agents
    .filter((agent) => agent.capabilities.includes("schedule"))
    .forEach((agent) => requestSchedules(agent.source));
};

const requestLogHistory = () => {
  if (!socket || socket.readyState !== WebSocket.OPEN) return;
  const id = `logs-${commandPrefix}-${++commandSeq}`;
  socket.send(
    JSON.stringify({
      type: "command",
      id,
      destination: "control",
      payload: { name: "logs:history", params: { limit: state.logLimit } },
    })
  );
};

const setLogLimit = (limit: number) => {
  if (!Number.isFinite(limit) || limit <= 0) return;
  state.logLimit = Math.min(limit, 10000);
  requestLogHistory();
};

const selectAgent = (source: string) => {
  state.selectedAgent = source;
};

type CommandResult = { ok: boolean; message?: string; data?: any; error?: string };
const failPending = (target?: string) => {
  for (const command of pending.values()) {
    if (target && command.target !== target) continue;
    command.finish({ ok: false, error: "Connection lost. Check the current state before retrying." });
  }
};

const sendCommand = async (target: string, name: string, params: Record<string, any>): Promise<CommandResult> => {
  const connectedAt = state.agents.find(agent => agent.source === target)?.connected_at;
  if (!socket || socket.readyState !== WebSocket.OPEN) {
    try { await waitForSocket(); } catch { /* Report connection failure below. */ }
  }
  const channel = socket;
  if (!channel || channel.readyState !== WebSocket.OPEN) return { ok: false, error: "Console offline" };
  const id = commandPrefix + "-" + (++commandSeq);
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => pending.get(id)?.finish({ ok: false, error: "No response. Check the current state before retrying." }),
      name.startsWith("benchmark") || name === "cli:run" ? 600000 : 15000);
    const finish = (result: CommandResult) => {
      window.clearTimeout(timer);
      pending.delete(id);
      resolve(result);
    };
    try {
      pending.set(id, { target, finish });
      channel.send(JSON.stringify({ type: "command", id, destination: target, payload: { name, params, connected_at: connectedAt } }));
    } catch {
      finish({ ok: false, error: "Unable to send command" });
    }
  });
};

const runScheduleAction = (target: string, action: string, id?: string) => {
  const params: Record<string, any> = {};
  if (id) {
    params.id = id;
  }
  return sendCommand(target, `schedule:${action}`, params);
};

const disconnectSocket = () => {
  inventoryVersion++;
  failPending();
  socket?.close();
  socket = null;
  socketReady = null;
  state.socketConnected = false;
  state.reconnecting = false;
  state.socketEverConnected = false;
  if (reconnectTimer) {
    window.clearTimeout(reconnectTimer);
    reconnectTimer = null;
  }
  reconnectAttempts = 0;
  disconnectDevwatch();
};

const disconnectDevwatch = () => {
  state.devwatch = [];
  state.devwatchWatchers = [];
  devwatchWatcherSet.clear();
  if (!devwatchSocket) return;
  devwatchSocket.close();
  devwatchSocket = null;
  devwatchReady = null;
  state.devwatchConnected = false;
  devwatchQueue.length = 0;
  if (devwatchFlushHandle !== null) {
    window.cancelAnimationFrame(devwatchFlushHandle);
    devwatchFlushHandle = null;
  }
  if (devwatchReconnectTimer) {
    window.clearTimeout(devwatchReconnectTimer);
    devwatchReconnectTimer = null;
  }
  devwatchReconnectAttempts = 0;
};

const bootstrap = async () => {
  if (state.bootstrapped) {
    return;
  }
  await fetchAgents();
  if (state.authenticated) {
    await fetchLocal();
  }
  state.bootstrapped = true;
};

const logout = async () => {
  await fetch(lighthousePath("/auth/logout"), { method: "POST" });
  state.authenticated = false;
  state.bootstrapped = false;
  disconnectSocket();
  state.agents = [];
  state.selectedAgent = "";
  state.routes = [];
  state.routesByAgent = {};
  state.editorSymbolAvailability = {};
  state.schedules = [];
  state.schedulesByAgent = {};
  state.schedulesPausedAllByAgent = {};
  state.scheduleErrors = {};
  state.logs = [];
  state.devwatch = [];
  state.localClient = false;
  state.reconnecting = false;
  state.socketEverConnected = false;
};

export const useLighthouseStore = () => ({
  state,
  fetchAgents,
  fetchLocal,
  connectSocket,
  connectDevwatch,
  requestRoutes,
  requestSchedules,
  requestRoutesAll,
  requestSchedulesAll,
  requestLogHistory,
  setLogLimit,
  selectAgent,
  sendCommand,
  runScheduleAction,
  sendDevwatchControl,
  openEditor,
  validateEditorSymbols,
  canOpenEditorSymbol,
  bootstrap,
  logout,
  disconnectSocket,
  disconnectDevwatch,
  subscribeDevwatch,
});
