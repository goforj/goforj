export type Connection = {
  name: string;
  driver: string;
  default: boolean;
  queue: string;
  workers?: number;
  admin: boolean;
  pause: boolean;
  legacy?: boolean;
};
type Agent = { source: string; runtime_source?: string; capabilities: string[] };
type Send = (
  target: string,
  operation: string,
  params: Record<string, unknown>,
) => Promise<{ ok: boolean; error?: string; data?: any }>;

export const isQueueAgent = (agent: Agent) =>
  agent.capabilities.includes("queue") ||
  agent.capabilities.includes("jobs") ||
  (agent.runtime_source || agent.source) === "jobs";

async function request(send: Send, target: string, command: string, params: Record<string, unknown>) {
  const result = await send(target, command, params);
  if (!result.ok) throw new Error(result.error || "Queue operation failed");
  return typeof result.data === "string" ? JSON.parse(result.data) : result.data;
}

export async function connections(send: Send, agent: Agent): Promise<Connection[]> {
  if (!agent.capabilities.includes("queue:resources")) {
    return [
      { name: "default", queue: "", driver: "legacy", default: true, legacy: true, admin: true, pause: true },
    ];
  }
  const data = await request(send, agent.source, "queue:resources", {});
  if (!Array.isArray(data?.resources)) throw new Error("Invalid queue inventory");
  return data.resources;
}

export function queueCommand(send: Send, target: string, connection: Connection, operation: string, params = {}) {
  if (connection.legacy) return request(send, target, operation, params);
  return request(send, target, "queue:resource", {
    ...params,
    resource: connection.name,
    driver: connection.driver,
    operation,
  });
}
