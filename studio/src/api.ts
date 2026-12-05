export type StorageMode = "memory" | "memory_persistent" | "lsm";

export interface Database {
  id: string;
  name: string;
  mode: StorageMode;
  state: string;
  operation_metrics: boolean;
}

export interface DatabaseStats {
  revision: string;
  record_count: string;
  memory_bytes: string;
  iterator_bytes: string;
  open_iterators: string;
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
type ApiPath = "/api/v1/databases" | `/api/v1/databases/${string}/stats` | "/ready";

const databaseName = /^[a-z0-9][a-z0-9_-]{0,62}$/;
const maxCounter = 18446744073709551615n;

function object(data: unknown): data is Record<string, unknown> {
  return typeof data === "object" && data !== null && !Array.isArray(data);
}

function database(data: unknown): data is Database {
  return object(data) && typeof data.id === "string" && /^[a-f0-9]{32}$/.test(data.id) &&
    typeof data.name === "string" && databaseName.test(data.name) && typeof data.state === "string" &&
    typeof data.operation_metrics === "boolean" &&
    (data.mode === "memory" || data.mode === "memory_persistent" || data.mode === "lsm");
}

function counter(value: unknown): value is string {
  return typeof value === "string" && /^(0|[1-9][0-9]{0,19})$/.test(value) && BigInt(value) <= maxCounter;
}

function databaseStats(data: unknown): data is DatabaseStats {
  return object(data) && counter(data.revision) && counter(data.record_count) &&
    counter(data.memory_bytes) && counter(data.iterator_bytes) && counter(data.open_iterators);
}

export function createApi(fetcher: Fetch = fetch) {
  async function get(path: ApiPath, signal?: AbortSignal, key = ""): Promise<unknown> {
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
    async getDatabaseStats(name: string, key: string, signal?: AbortSignal): Promise<DatabaseStats> {
      if (!databaseName.test(name)) throw new TypeError("Invalid FastDB database name.");
      const data = await get(`/api/v1/databases/${name}/stats`, signal, key);
      if (!databaseStats(data)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid database statistics.");
      }
      return data;
    },
    async checkReadiness(signal?: AbortSignal): Promise<void> {
      const data = await get("/ready", signal);
      if (!object(data) || data.status !== "ok") {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid readiness response.");
      }
    },
  };
}
