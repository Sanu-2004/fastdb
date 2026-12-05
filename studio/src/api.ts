export type StorageMode = "memory" | "memory_persistent" | "lsm";

export interface Database {
  id: string;
  name: string;
  mode: StorageMode;
  state: string;
  operation_metrics: boolean;
}

export class StudioApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "StudioApiError";
    this.status = status;
    this.code = code;
  }
}

type Fetch = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

function object(data: unknown): data is Record<string, unknown> {
  return typeof data === "object" && data !== null && !Array.isArray(data);
}

function database(data: unknown): data is Database {
  return object(data) && typeof data.id === "string" && /^[a-f0-9]{32}$/.test(data.id) &&
    typeof data.name === "string" && typeof data.state === "string" &&
    typeof data.operation_metrics === "boolean" &&
    (data.mode === "memory" || data.mode === "memory_persistent" || data.mode === "lsm");
}

export function createApi(fetcher: Fetch = fetch) {
  async function get(path: "/api/v1/databases" | "/ready", signal?: AbortSignal, key = ""): Promise<unknown> {
    const headers = new Headers({ Accept: "application/json" });
    if (key) headers.set("Authorization", "Bearer " + key);
    const result = await fetcher(path, { method: "GET", headers, signal, credentials: "omit", redirect: "error", cache: "no-store" });
    const data: unknown = await result.json().catch(() => null);
    if (!result.ok) {
      const failure = object(data) && object(data.error) ? data.error : {};
      throw new StudioApiError(result.status, typeof failure.code === "string" ? failure.code : "http_error",
        typeof failure.message === "string" ? failure.message : "FastDB returned HTTP " + result.status + ".");
    }
    return data;
  }

  return {
    async listDatabases(key: string, signal?: AbortSignal): Promise<Database[]> {
      const data = await get("/api/v1/databases", signal, key);
      if (!object(data) || !Array.isArray(data.databases) || !data.databases.every(database)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid database list.");
      }
      return data.databases;
    },
    async checkReadiness(signal?: AbortSignal): Promise<void> {
      const data = await get("/ready", signal);
      if (!object(data) || data.status !== "ok") {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid readiness response.");
      }
    },
  };
}
