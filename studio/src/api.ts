import { canonicalBase64URL } from "./binary.ts";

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

export type StorageProfile = "cache" | "balanced" | "read_optimized" | "write_optimized" | "durable" | "low_memory";

export interface DatabaseSettings {
  max_memory_bytes: string;
  max_key_bytes: string;
  max_value_bytes: string;
  max_batch_operations: string;
  durability?: "sync" | "async" | "interval" | "group_commit";
  block_cache_bytes?: string;
  automatic_compaction?: boolean;
  compaction_strategy?: "leveled" | "size_tiered";
}

export interface DatabaseDetails extends Database {
  open: boolean;
  can_manage: boolean;
  settings: DatabaseSettings;
}

export interface CreateDatabase {
  name: string;
  mode: StorageMode;
  profile: StorageProfile;
  settings: Partial<DatabaseSettings>;
}

export interface KVScan {
  prefix: string;
  after?: string;
  limit: number;
}

interface KVRecord {
  key: string;
  value: string;
  revision: string;
}

export interface KVPage {
  records: KVRecord[];
  more: boolean;
  next_after?: string;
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
type ApiPath = "/api/v1/databases" | `/api/v1/databases/${string}` | "/api/v1/system/info" | "/ready";
type Action = { method: "POST" | "PATCH" | "DELETE"; body?: unknown; databaseID?: string };

const databaseName = /^[a-z0-9][a-z0-9_-]{0,62}$/;
const databaseID = /^[a-f0-9]{32}$/;
const maxCounter = 18446744073709551615n;

function databasePath(name: string): `/api/v1/databases/${string}` {
  if (!databaseName.test(name)) throw new TypeError("Invalid FastDB database name.");
  return `/api/v1/databases/${name}`;
}

function object(data: unknown): data is Record<string, unknown> {
  return typeof data === "object" && data !== null && !Array.isArray(data);
}

function database(data: unknown): data is Database {
  return object(data) && typeof data.id === "string" && databaseID.test(data.id) &&
    typeof data.name === "string" && databaseName.test(data.name) && typeof data.state === "string" &&
    typeof data.operation_metrics === "boolean" &&
    (data.mode === "memory" || data.mode === "memory_persistent" || data.mode === "lsm");
}

function settings(data: unknown): data is DatabaseSettings {
  return object(data) && counter(data.max_memory_bytes) && counter(data.max_key_bytes) &&
    counter(data.max_value_bytes) && counter(data.max_batch_operations) &&
    (data.durability === undefined || data.durability === "sync" || data.durability === "async" ||
      data.durability === "interval" || data.durability === "group_commit") &&
    (data.block_cache_bytes === undefined || counter(data.block_cache_bytes)) &&
    (data.automatic_compaction === undefined || typeof data.automatic_compaction === "boolean") &&
    (data.compaction_strategy === undefined || data.compaction_strategy === "leveled" || data.compaction_strategy === "size_tiered");
}

function databaseDetails(data: unknown): data is DatabaseDetails {
  return object(data) && typeof data.open === "boolean" && typeof data.can_manage === "boolean" &&
    settings(data.settings) && database(data);
}

export function apiMessage(error: unknown): string {
  return error instanceof StudioApiError ? error.message : "Could not reach the FastDB API.";
}

function counter(value: unknown): value is string {
  return typeof value === "string" && /^(0|[1-9][0-9]{0,19})$/.test(value) && BigInt(value) <= maxCounter;
}

function databaseStats(data: unknown): data is DatabaseStats {
  return object(data) && counter(data.revision) && counter(data.record_count) &&
    counter(data.memory_bytes) && counter(data.iterator_bytes) && counter(data.open_iterators);
}

function kvRecord(data: unknown): data is KVRecord {
  return object(data) && canonicalBase64URL(data.key) && data.key.length !== 0 &&
    canonicalBase64URL(data.value) && counter(data.revision);
}

function kvPage(data: unknown, limit: number): data is KVPage {
  if (!object(data) || !Array.isArray(data.records) || data.records.length > limit ||
      !data.records.every(kvRecord) || typeof data.more !== "boolean") return false;
  const last = data.records.at(-1);
  return data.more ? last !== undefined && data.next_after === last.key : data.next_after === undefined;
}

export function createApi(fetcher: Fetch = fetch) {
  async function request(path: ApiPath, signal?: AbortSignal, key = "", action?: Action): Promise<unknown> {
    const headers = new Headers({ Accept: "application/json" });
    if (key) headers.set("Authorization", "Bearer " + key);
    if (action?.databaseID !== undefined) {
      if (!databaseID.test(action.databaseID)) throw new TypeError("Invalid FastDB database ID.");
      headers.set("FastDB-Database-ID", action.databaseID);
    }
    if (action?.body !== undefined) headers.set("Content-Type", "application/json");
    const result = await fetcher(path, {
      method: action?.method ?? "GET", body: JSON.stringify(action?.body), headers, signal,
      credentials: "omit", redirect: "error", cache: "no-store",
    });
    if (result.status === 204) return undefined;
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
      const data = await request("/api/v1/databases", signal, key);
      if (!object(data) || !Array.isArray(data.databases) || !data.databases.every(database)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid database list.");
      }
      return data.databases;
    },
    async isServerAdmin(key: string, signal?: AbortSignal): Promise<boolean> {
      try {
        const data = await request("/api/v1/system/info", signal, key);
        if (!object(data) || data.api_version !== "v1") {
          throw new StudioApiError(200, "invalid_response", "FastDB returned invalid server information.");
        }
        return true;
      } catch (error) {
        if (error instanceof StudioApiError && error.status === 403) return false;
        throw error;
      }
    },
    async getDatabase(name: string, key: string, signal?: AbortSignal): Promise<DatabaseDetails> {
      const data = await request(databasePath(name), signal, key);
      if (!databaseDetails(data) || data.name !== name) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid database metadata.");
      }
      return data;
    },
    async createDatabase(input: CreateDatabase, key: string, signal?: AbortSignal): Promise<Database> {
      const data = await request("/api/v1/databases", signal, key, { method: "POST", body: input });
      if (!database(data) || data.name !== input.name || data.mode !== input.mode) {
        throw new StudioApiError(201, "invalid_response", "FastDB returned invalid database metadata. Refresh the registry before retrying.");
      }
      return data;
    },
    async setOperationMetrics(database: Database, enabled: boolean, key: string, signal?: AbortSignal): Promise<void> {
      await request(databasePath(database.name), signal, key, {
        method: "PATCH", databaseID: database.id, body: { operation_metrics: enabled },
      });
    },
    async changeDatabase(database: Database, action: "open" | "close" | "delete", key: string, signal?: AbortSignal): Promise<void> {
      const path = databasePath(database.name);
      if (action === "delete") {
        await request(path, signal, key, { method: "DELETE", body: { confirm_id: database.id } });
      } else {
        await request(`${path}/${action}`, signal, key, { method: "POST", databaseID: database.id });
      }
    },
    async getDatabaseStats(name: string, key: string, signal?: AbortSignal): Promise<DatabaseStats> {
      const data = await request(`${databasePath(name)}/stats`, signal, key);
      if (!databaseStats(data)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid database statistics.");
      }
      return data;
    },
    async scanKeys(name: string, scan: KVScan, key: string, signal?: AbortSignal): Promise<KVPage> {
      if (!Number.isInteger(scan.limit) || scan.limit < 1 || scan.limit > 256 || !canonicalBase64URL(scan.prefix) ||
          (scan.after !== undefined && (!canonicalBase64URL(scan.after) || scan.after.length === 0))) {
        throw new TypeError("Invalid FastDB key scan.");
      }
      const data = await request(`${databasePath(name)}/kv/scan`, signal, key, { method: "POST", body: scan });
      if (!kvPage(data, scan.limit)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid key page.");
      }
      return data;
    },
    async checkReadiness(signal?: AbortSignal): Promise<void> {
      const data = await request("/ready", signal);
      if (!object(data) || data.status !== "ok") {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid readiness response.");
      }
    },
  };
}

export const api = createApi();
