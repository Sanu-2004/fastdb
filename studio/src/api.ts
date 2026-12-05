import { canonicalBase64URL, encodeBase64URL } from "./binary.ts";
import { jsonMembers } from "./jsonSource.ts";
import { maxRawTransferBytes, rawTransferMedia, readRawExport } from "./rawTransfer.ts";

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

export interface StorageFile {
  id: string;
  kind: "wal" | "sstable" | "checkpoint";
  bytes: string;
  sequence_begin: string;
  sequence_end: string;
  level: number;
  active: boolean;
}

export interface StoragePage {
  generation: string;
  files: StorageFile[];
  next_offset?: string;
  stats?: StorageMetrics;
  last_compaction?: StorageCompaction;
}

const storageCounters = [
  "generation", "active_memtable_bytes", "frozen_memtable_bytes", "wal_files", "wal_bytes",
  "active_wal_bytes", "wal_frame_bytes_appended", "compaction_workspace_bytes",
  "compaction_jobs_published", "compaction_job_errors",
] as const;

export type StorageMetrics = Record<typeof storageCounters[number], string> & {
  levels: { files: string; bytes: string }[];
};

export interface StorageCompaction {
  generation: string;
  input_ids: string[];
  output_ids: string[];
  input_bytes: string;
  output_bytes: string;
}

export interface SSTableDetails {
  min_key: string;
  max_key: string;
  records: string;
  tombstones: string;
}

interface StorageScan {
  limit: number;
  generation?: string;
  offset?: string;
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
  can_write: boolean;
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
  incarnation?: string;
}

export interface KeyValue {
  bytes: Uint8Array;
  revision: string;
  expiresAt: string;
  incarnation: string;
}

export interface CollectionSummary {
  name: string;
  id: string;
  revision: string;
}

export interface CollectionPage {
  collections: CollectionSummary[];
  more: boolean;
  next_after?: string;
}

interface DocumentSummary {
  id: string;
  revision: string;
  etag: string;
  document: { _id: string };
}

export interface DocumentPage {
  documents: DocumentSummary[];
  more: boolean;
  next_cursor?: string;
}

export interface QueryStats {
  plan: string;
  index?: string;
  snapshot_revision: string;
  pages: number;
  examined: number;
  scanned_bytes: number;
  returned_bytes: number;
}

export interface QueryResult {
  rows: { id: string; revision: string; source: string }[];
  stats: QueryStats;
  more: boolean;
  nextCursor?: string;
}

export interface QueryPlan {
  strategy: string;
  index?: string;
  order: { field: string; direction: "asc" | "desc" }[];
  limit: number;
  max_scanned: number;
  max_scan_bytes: number;
  max_result_bytes: number;
  max_sort_bytes: number;
}

export interface IndexDefinition {
  name: string;
  fields: QueryPlan["order"];
  unique: boolean;
}

export interface CollectionIndex extends IndexDefinition {
  id: string;
}

export interface MaintenanceJob {
  id: string;
  database: string;
  collection?: string;
  operation: "create_index" | "rebuild_index" | "flush" | "compact" | "checkpoint" | "backup" | "restore";
  state: "queued" | "running" | "succeeded" | "failed" | "canceled";
  created_at: string;
  started_at?: string;
  finished_at?: string;
  error_code?: string;
  resource_id?: string;
}

export type StorageMaintenance = "flush" | "compact" | "checkpoint";
export interface Backup {
  id: string;
  source_id: string;
  bytes: string;
  revision: string;
}

export interface NamedKey {
  id: string;
  name: string;
}

export type Permission = "read" | "write" | "admin";
export type Grants = Record<string, Permission>;

export interface SchemaViolation {
  instance_path: string;
  keyword_path: string;
}

export interface CollectionSchema {
  mode: "schemaless" | "strict" | "warn";
  version: string;
  source?: string;
  incarnation?: string;
}

export interface SchemaSampleResult {
  valid: boolean;
  violations: SchemaViolation[];
  truncated: boolean;
}

export interface SchemaProposal {
  mode: CollectionSchema["mode"];
  source: string;
}

export interface SchemaCompatibility {
  snapshot_revision: string;
  checked: number;
  invalid: number;
  examples: { id: string; validation: { valid: boolean; violations: SchemaViolation[]; truncated?: boolean } }[];
}

interface SchemaPublication {
  proposal: SchemaProposal;
  version: string;
  snapshot: string;
  allowIncompatible: boolean;
  incarnation?: string;
}

export interface FullDocument {
  id: string;
  source: string;
  revision: string;
  etag: string;
  warnings: SchemaViolation[];
  warningsTruncated: boolean;
}

export type DocumentChange =
  | { kind: "insert"; source: string }
  | { kind: "replace" | "patch" | "operators"; id: string; etag: string; source: string }
  | { kind: "delete"; id: string; etag: string };

export class StudioApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly violations: SchemaViolation[];
  readonly truncated: boolean;

  constructor(status: number, code: string, message: string,
    violations: SchemaViolation[] = [], truncated = false) {
    super(message);
    this.name = "StudioApiError";
    this.status = status;
    this.code = code;
    this.violations = violations;
    this.truncated = truncated;
  }
}

type Fetch = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;
type ApiPath = "/api/v1/databases" | `/api/v1/databases/${string}` | `/api/v1/jobs/${string}` |
  `/api/v1/backups/${string}/restore` | "/api/v1/auth/keys" | "/api/v1/system/info" | "/ready";
type Action = {
  method?: "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  source?: string;
  file?: Blob;
  media?: "application/json" | "application/json-patch+json" | typeof rawTransferMedia;
  ifMatch?: string;
  databaseID?: string;
  collectionID?: string;
  async?: boolean;
  incarnation?: string;
};

const databaseName = /^[a-z0-9][a-z0-9_-]{0,62}$/;
const databaseID = /^[a-f0-9]{32}$/;
const maxCounter = 18446744073709551615n;
const explorerPageSize = 25;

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
    typeof data.can_write === "boolean" && settings(data.settings) && database(data);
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

function storageFile(data: unknown): data is StorageFile {
  return object(data) && counter(data.id) && data.id !== "0" && counter(data.bytes) &&
    counter(data.sequence_begin) && counter(data.sequence_end) && BigInt(data.sequence_begin) <= BigInt(data.sequence_end) &&
    (data.kind === "wal" || data.kind === "sstable" || data.kind === "checkpoint") &&
    typeof data.level === "number" && Number.isInteger(data.level) && data.level >= 0 && data.level <= 0xffffffff &&
    typeof data.active === "boolean" && (!data.active || data.kind === "wal");
}

function storagePage(data: unknown, scan: StorageScan): data is StoragePage {
  if (!object(data) || !counter(data.generation) || !Array.isArray(data.files) || data.files.length > scan.limit ||
      !data.files.every(storageFile) || (data.stats !== undefined && !storageMetrics(data.stats)) ||
      (data.last_compaction !== undefined && !storageCompaction(data.last_compaction))) return false;
  if (scan.generation && scan.generation !== "0" && data.generation !== scan.generation) return false;
  if (data.generation === "0" && data.files.length !== 0) return false;
  return data.next_offset === undefined || (counter(data.next_offset) && data.generation !== "0" &&
    data.files.length === scan.limit && BigInt(data.next_offset) === BigInt(scan.offset ?? "0") + BigInt(data.files.length));
}

function storageMetrics(value: unknown): value is StorageMetrics {
  return object(value) && storageCounters.every((name) => counter(value[name])) &&
    Array.isArray(value.levels) && value.levels.length <= 32 &&
    value.levels.every((level) => object(level) && counter(level.files) && counter(level.bytes));
}

function fileIDs(value: unknown): value is string[] {
  return Array.isArray(value) && value.length > 0 && value.length <= 256 &&
    value.every((id) => counter(id) && id !== "0") && new Set(value).size === value.length;
}

function storageCompaction(value: unknown): value is StorageCompaction {
  return object(value) && counter(value.generation) && value.generation !== "0" &&
    fileIDs(value.input_ids) && fileIDs(value.output_ids) && counter(value.input_bytes) && counter(value.output_bytes);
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

function collectionSummary(data: unknown): data is CollectionSummary {
  return object(data) && typeof data.name === "string" && databaseName.test(data.name) &&
    typeof data.id === "string" && databaseID.test(data.id) && counter(data.revision) && data.revision !== "0";
}

function collectionPage(data: unknown): data is CollectionPage {
  if (!object(data) || !Array.isArray(data.collections) || data.collections.length > explorerPageSize ||
      !data.collections.every(collectionSummary) || typeof data.more !== "boolean") return false;
  const last = data.collections.at(-1);
  return data.more ? last !== undefined && data.next_after === last.name : data.next_after === undefined;
}

function documentSummary(data: unknown): data is DocumentSummary {
  if (!object(data) || typeof data.id !== "string" || data.id.length === 0 || data.id.length > 256 ||
      !counter(data.revision) || data.revision === "0" || typeof data.etag !== "string" ||
      !object(data.document) || data.document._id !== data.id) return false;
  return /^"[a-f0-9]{32}\.([0-9]+)"$/.exec(data.etag)?.[1] === data.revision;
}

function documentPage(data: unknown, limit = explorerPageSize): data is DocumentPage {
  if (!object(data) || !Array.isArray(data.documents) || data.documents.length > limit ||
      !data.documents.every(documentSummary) || typeof data.more !== "boolean") return false;
  return data.more ? data.documents.length > 0 && canonicalBase64URL(data.next_cursor) && data.next_cursor.length > 0
    : data.next_cursor === undefined;
}

function count(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function queryStats(data: unknown): data is QueryStats {
  return object(data) && typeof data.plan === "string" && (data.index === undefined || typeof data.index === "string") &&
    counter(data.snapshot_revision) && count(data.pages) && count(data.examined) &&
    count(data.scanned_bytes) && count(data.returned_bytes);
}

function queryPlan(data: unknown): data is QueryPlan {
  return object(data) && typeof data.strategy === "string" && (data.index === undefined || typeof data.index === "string") &&
    Array.isArray(data.order) && data.order.length <= 9 && data.order.every((item) =>
      object(item) && typeof item.field === "string" && (item.direction === "asc" || item.direction === "desc")) &&
    count(data.limit) && count(data.max_scanned) && count(data.max_scan_bytes) && count(data.max_result_bytes) && count(data.max_sort_bytes);
}

function queryCursorSource(source: string, cursor?: string | null): string {
  if (cursor === undefined) return source;
  if (!object(JSON.parse(source)) || (cursor !== null && (!cursor || !canonicalBase64URL(cursor)))) {
    throw new TypeError("Invalid FastDB query cursor.");
  }
  const fields = jsonMembers(source, Infinity).filter((member) => member.key !== "cursor")
    .map(({ key, source }) => JSON.stringify(key) + ":" + source);
  if (cursor !== null) fields.push('"cursor":' + JSON.stringify(cursor));
  return "{" + fields.join(",") + "}";
}

function indexID(value: unknown): value is string {
  return typeof value === "string" && counter(/^[a-f0-9]{32}\.([1-9][0-9]*)$/.exec(value)?.[1]);
}

function indexDefinition(value: unknown): value is IndexDefinition {
  return object(value) && typeof value.name === "string" && databaseName.test(value.name) && typeof value.unique === "boolean" &&
    Array.isArray(value.fields) && value.fields.length > 0 && value.fields.length <= 4 && value.fields.every((item) =>
      object(item) && typeof item.field === "string" && item.field.startsWith("/") &&
      (item.direction === "asc" || item.direction === "desc"));
}

function collectionIndex(value: unknown): value is CollectionIndex {
  return object(value) && indexID(value.id) && indexDefinition(value);
}

function maintenanceJob(value: unknown): value is MaintenanceJob {
  if (!object(value) || typeof value.id !== "string" || !databaseID.test(value.id) ||
      typeof value.database !== "string" || !databaseName.test(value.database) ||
      typeof value.created_at !== "string" || typeof value.state !== "string" ||
      !["queued", "running", "succeeded", "failed", "canceled"].includes(value.state)) return false;
  const index = value.operation === "create_index" || value.operation === "rebuild_index";
  if (!index && (typeof value.operation !== "string" || !["flush", "compact", "checkpoint", "backup", "restore"].includes(value.operation))) return false;
  if (index && (typeof value.collection !== "string" || !databaseName.test(value.collection) ||
      (value.state === "succeeded" && !indexID(value.resource_id)))) return false;
  if ((value.operation === "backup" || value.operation === "restore") && value.state === "succeeded" &&
      (typeof value.resource_id !== "string" || !databaseID.test(value.resource_id))) return false;
  return (value.started_at === undefined || typeof value.started_at === "string") &&
    (value.finished_at === undefined || typeof value.finished_at === "string") &&
    (value.error_code === undefined || typeof value.error_code === "string") &&
    (value.resource_id === undefined || (index ? indexID(value.resource_id) :
      typeof value.resource_id === "string" && databaseID.test(value.resource_id)));
}

function namedKey(value: unknown): value is NamedKey {
  return object(value) && typeof value.id === "string" && databaseID.test(value.id) &&
    typeof value.name === "string" && databaseName.test(value.name);
}

function grants(value: unknown): value is Grants {
  return object(value) && Object.keys(value).length <= 32 && Object.entries(value).every(([id, role]) =>
    databaseID.test(id) && (role === "read" || role === "write" || role === "admin"));
}

function backup(value: unknown, source: string): value is Backup {
  return object(value) && typeof value.id === "string" && databaseID.test(value.id) && value.source_id === source &&
    counter(value.bytes) && value.bytes !== "0" && counter(value.revision);
}

function jobsPath(id: string): ApiPath {
  if (!databaseID.test(id)) throw new TypeError("Invalid FastDB job ID.");
  return `/api/v1/jobs/${id}`;
}

function violations(data: unknown): SchemaViolation[] {
  return Array.isArray(data) ? data.filter((issue): issue is SchemaViolation =>
    object(issue) && typeof issue.instance_path === "string" && typeof issue.keyword_path === "string") : [];
}

export function validSchemaProposal(proposal: SchemaProposal): boolean {
  if (proposal.mode === "schemaless") return true;
  if (proposal.mode !== "strict" && proposal.mode !== "warn") return false;
  try {
    const value: unknown = JSON.parse(proposal.source);
    return object(value) || typeof value === "boolean";
  } catch {
    return false;
  }
}

function schemaProposalBody(proposal: SchemaProposal, guards?: Record<string, string | boolean>): string {
  if (!validSchemaProposal(proposal)) throw new TypeError("Invalid FastDB schema proposal.");
  const envelope = JSON.stringify({ ...guards, mode: proposal.mode });
  return proposal.mode === "schemaless" ? envelope : envelope.slice(0, -1) + ',"schema":' + proposal.source + "}";
}

function compatibilityReport(data: unknown): data is SchemaCompatibility {
  return object(data) && counter(data.snapshot_revision) && typeof data.checked === "number" && Number.isSafeInteger(data.checked) &&
    data.checked >= 0 && typeof data.invalid === "number" && Number.isSafeInteger(data.invalid) &&
    data.invalid >= 0 && data.invalid <= data.checked && Array.isArray(data.examples) && data.examples.length <= data.invalid &&
    data.examples.every((item) => object(item) && typeof item.id === "string" && object(item.validation) &&
      item.validation.valid === false && Array.isArray(item.validation.violations) &&
      violations(item.validation.violations).length === item.validation.violations.length &&
      (item.validation.truncated === undefined || typeof item.validation.truncated === "boolean"));
}

async function readCollectionSchema(response: Response): Promise<CollectionSchema> {
  const envelope = await response.text();
  let data: unknown;
  try {
    data = JSON.parse(envelope);
  } catch {
    // Treat malformed JSON like the other invalid schema responses.
  }
  const incarnation = response.headers.get("FastDB-Database-Incarnation");
  const identity = incarnation === null ? {} : { incarnation };
  if (object(data) && counter(data.version) && (incarnation === null || databaseID.test(incarnation))) {
    if (data.mode === "schemaless" && data.schema === undefined) {
      return { mode: data.mode, version: data.version, ...identity };
    }
    if ((data.mode === "strict" || data.mode === "warn") && data.version !== "0" &&
        (object(data.schema) || typeof data.schema === "boolean")) {
      const source = jsonMembers(envelope).find((member) => member.key === "schema")?.source;
      if (source !== undefined) return { mode: data.mode, version: data.version, source, ...identity };
    }
  }
  throw new StudioApiError(response.status, "invalid_response", "FastDB returned an invalid collection schema.");
}

const scopedRevision = /^"[a-f0-9]{32}\.([0-9]+)"$/;

function collectionPath(database: string, collection: string) {
  if (!databaseName.test(collection)) throw new TypeError("Invalid FastDB collection.");
  return `${databasePath(database)}/collections/${collection}` as const;
}

function documentsPath(database: string, collection: string, id?: string): ApiPath {
  const path = `${collectionPath(database, collection)}/documents` as const;
  if (id === undefined) return path;
  const bytes = new TextEncoder().encode(id);
  if (!bytes.length || bytes.length > 256) throw new TypeError("Invalid FastDB document ID.");
  return `${path}/${encodeBase64URL(bytes)}`;
}

async function readDocument(response: Response, expectedID?: string): Promise<FullDocument> {
  const envelope = await response.text();
  let data: unknown;
  try {
    data = JSON.parse(envelope);
  } catch {
    // Use the same invalid response error for malformed and incomplete envelopes.
  }
  const etag = response.headers.get("ETag") ?? "";
  if (!object(data) || !object(data.document) || typeof data.document._id !== "string" ||
      data.document._id === "" || (expectedID !== undefined && data.document._id !== expectedID) ||
      !counter(data.revision) || data.revision === "0" || scopedRevision.exec(etag)?.[1] !== data.revision) {
    throw new StudioApiError(response.status, "invalid_response", "FastDB returned invalid document metadata.");
  }
  const source = jsonMembers(envelope).find((member) => member.key === "document")?.source;
  if (!source) throw new StudioApiError(response.status, "invalid_response", "FastDB returned no document source.");
  return { id: data.document._id, source, revision: data.revision, etag, warnings: violations(data.warnings),
    warningsTruncated: data.warnings_truncated === true };
}

export function createApi(fetcher: Fetch = fetch) {
  async function fetchRequest(path: ApiPath, signal?: AbortSignal, key = "", action?: Action, accept = "application/json"): Promise<Response> {
    const headers = new Headers({ Accept: accept });
    if (key) headers.set("Authorization", "Bearer " + key);
    if (action?.databaseID !== undefined) {
      if (!databaseID.test(action.databaseID)) throw new TypeError("Invalid FastDB database ID.");
      headers.set("FastDB-Database-ID", action.databaseID);
    }
    if (action?.collectionID !== undefined) {
      if (!databaseID.test(action.collectionID)) throw new TypeError("Invalid FastDB collection ID.");
      headers.set("FastDB-Collection-ID", action.collectionID);
    }
    if (action?.async) headers.set("Prefer", "respond-async");
    if (action?.incarnation !== undefined) {
      if (!databaseID.test(action.incarnation)) throw new TypeError("Invalid FastDB database incarnation.");
      headers.set("FastDB-Database-Incarnation", action.incarnation);
    }
    if (action?.body !== undefined || action?.source !== undefined || action?.file !== undefined) {
      headers.set("Content-Type", action.media ?? "application/json");
    }
    if (action?.ifMatch !== undefined) headers.set("If-Match", action.ifMatch);
    const result = await fetcher(path, {
      method: action?.method ?? "GET", body: action?.file ?? action?.source ?? JSON.stringify(action?.body), headers, signal,
      credentials: "omit", redirect: "error", cache: "no-store",
    });
    if (!result.ok) {
      const data: unknown = await result.json().catch(() => null);
      const failure = object(data) && object(data.error) ? data.error : {};
      throw new StudioApiError(result.status, typeof failure.code === "string" ? failure.code : "http_error",
        typeof failure.message === "string" ? failure.message : "FastDB returned HTTP " + result.status + ".",
        violations(failure.violations), failure.truncated === true);
    }
    return result;
  }

  async function request(path: ApiPath, signal?: AbortSignal, key = "", action?: Action): Promise<unknown> {
    const result = await fetchRequest(path, signal, key, action);
    return result.status === 204 ? undefined : result.json().catch(() => null);
  }

  async function queueDatabaseJob(path: ApiPath, name: string, operation: StorageMaintenance | "backup" | "restore",
    bearer: string, signal: AbortSignal | undefined, action: Action): Promise<MaintenanceJob> {
    const response = await fetchRequest(path, signal, bearer, { ...action, method: "POST", async: true });
    const job: unknown = await response.json().catch(() => null);
    if (response.status !== 202 || response.headers.get("Preference-Applied") !== "respond-async" ||
        !maintenanceJob(job) || job.database !== name || job.operation !== operation ||
        response.headers.get("Location") !== jobsPath(job.id)) {
      throw new StudioApiError(response.status, "invalid_response", "FastDB returned an invalid maintenance job.");
    }
    return job;
  }

  async function queueIndexJob(database: Pick<Database, "id" | "name">, collection: { id: string; name: string },
    bearer: string, signal?: AbortSignal, target?: string, definition?: IndexDefinition, incarnation?: string): Promise<MaintenanceJob> {
    if (target !== undefined && !indexID(target)) throw new TypeError("Invalid FastDB index ID.");
    if (target === undefined && !indexDefinition(definition)) throw new TypeError("Invalid FastDB index definition.");
    const suffix = target === undefined ? "" : `/${target}/rebuild`;
    const response = await fetchRequest(`${collectionPath(database.name, collection.name)}/indexes${suffix}`, signal, bearer, {
      method: "POST", body: definition, databaseID: database.id, collectionID: collection.id, async: true, incarnation,
    });
    const data: unknown = await response.json().catch(() => null);
    if (response.status !== 202 || !maintenanceJob(data) || data.database !== database.name || data.collection !== collection.name ||
        data.operation !== (target === undefined ? "create_index" : "rebuild_index") ||
        response.headers.get("Location") !== jobsPath(data.id)) {
      throw new StudioApiError(response.status, "invalid_response", "FastDB returned an invalid index job.");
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
    async listStorage(database: Pick<Database, "id" | "name">, scan: StorageScan, key: string,
      signal?: AbortSignal): Promise<StoragePage> {
      const { generation, offset, limit } = scan;
      if (!Number.isInteger(limit) || limit < 1 || limit > 256 || (generation !== undefined && !counter(generation)) ||
          (offset !== undefined && (!counter(offset) || (offset !== "0" && (!generation || generation === "0"))))) {
        throw new TypeError("Invalid FastDB storage catalog request.");
      }
      const query = new URLSearchParams({ limit: String(limit) });
      if (generation !== undefined) query.set("generation", generation);
      if (offset !== undefined) query.set("offset", offset);
      const data = await request(`${databasePath(database.name)}/storage?${query}`, signal, key, { databaseID: database.id });
      if (!storagePage(data, scan)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid storage catalog page.");
      }
      return data;
    },
    async inspectSSTable(database: Pick<Database, "id" | "name">, generation: string, id: string,
      key: string, signal?: AbortSignal): Promise<SSTableDetails> {
      if (!counter(id) || id === "0" || !counter(generation) || generation === "0") {
        throw new TypeError("Invalid FastDB SSTable selection.");
      }
      const data = await request(`${databasePath(database.name)}/storage/${id}?generation=${generation}`,
        signal, key, { databaseID: database.id });
      if (!object(data) || !canonicalBase64URL(data.min_key) || !data.min_key ||
          !canonicalBase64URL(data.max_key) || !data.max_key || !counter(data.records) || !counter(data.tombstones) ||
          BigInt(data.tombstones) > BigInt(data.records)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid SSTable metadata.");
      }
      return { min_key: data.min_key, max_key: data.max_key, records: data.records, tombstones: data.tombstones };
    },
    async scanKeys(name: string, scan: KVScan, key: string, signal?: AbortSignal, id?: string): Promise<KVPage> {
      if (!Number.isInteger(scan.limit) || scan.limit < 1 || scan.limit > 256 || !canonicalBase64URL(scan.prefix) ||
          (scan.after !== undefined && (!canonicalBase64URL(scan.after) || scan.after.length === 0))) {
        throw new TypeError("Invalid FastDB key scan.");
      }
      const response = await fetchRequest(`${databasePath(name)}/kv/scan`, signal, key, { method: "POST", body: scan, databaseID: id });
      const data: unknown = await response.json().catch(() => null);
      const incarnation = response.headers.get("FastDB-Database-Incarnation");
      if (!kvPage(data, scan.limit) || (id !== undefined && (!incarnation || !databaseID.test(incarnation)))) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid key page.");
      }
      return incarnation === null ? data : { ...data, incarnation };
    },
    async getKey(database: Pick<Database, "id" | "name">, key: string, bearer: string, signal?: AbortSignal): Promise<KeyValue> {
      if (!key || !canonicalBase64URL(key)) throw new TypeError("Invalid FastDB key.");
      const response = await fetchRequest(`${databasePath(database.name)}/kv/${key}`, signal, bearer,
        { databaseID: database.id }, "application/octet-stream");
      const revision = /^"([0-9]+)"$/.exec(response.headers.get("ETag") ?? "")?.[1];
      const expiresAt = response.headers.get("FastDB-Expires-At-Ms");
      const incarnation = response.headers.get("FastDB-Database-Incarnation");
      if (response.headers.get("Content-Type") !== "application/octet-stream" || !counter(revision) || revision === "0" ||
          !counter(expiresAt) || !incarnation || !databaseID.test(incarnation)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid raw value metadata.");
      }
      return { bytes: new Uint8Array(await response.arrayBuffer()), revision, expiresAt, incarnation };
    },
    async writeKey(database: Pick<Database, "id" | "name">, key: string, revision: string, incarnation: string,
      value: { bytes: Uint8Array; ttl?: string } | null, bearer: string, signal?: AbortSignal): Promise<string> {
      if (!key || !canonicalBase64URL(key) || !counter(revision) || !databaseID.test(incarnation) ||
          (value?.ttl !== undefined && !counter(value.ttl))) throw new TypeError("Invalid FastDB key mutation.");
      const mutation = value === null ? { op: "delete", key } :
        { op: "put", key, value: encodeBase64URL(value.bytes), ttl_ms: value.ttl };
      const data = await request(`${databasePath(database.name)}/kv/batch`, signal, bearer, {
        method: "POST", databaseID: database.id, incarnation,
        body: { operations: [{ op: "expect", key, revision }, mutation] },
      });
      if (!object(data) || !counter(data.revision) || data.revision === "0") {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid revision. Reload the value before retrying.");
      }
      return data.revision;
    },
    async listCollections(database: Pick<Database, "id" | "name">, after: string | undefined, bearer: string,
      signal?: AbortSignal): Promise<CollectionPage> {
      const params = new URLSearchParams({ limit: String(explorerPageSize) });
      if (after !== undefined) {
        if (!databaseName.test(after)) throw new TypeError("Invalid FastDB collection cursor.");
        params.set("after", after);
      }
      const data = await request(`${databasePath(database.name)}/collections?${params}`, signal, bearer, { databaseID: database.id });
      if (!collectionPage(data)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid collection page.");
      }
      return data;
    },
    async listDocuments(database: Pick<Database, "id" | "name">, collection: string, cursor: string | undefined, bearer: string,
      signal?: AbortSignal): Promise<DocumentPage> {
      if (!databaseName.test(collection) || (cursor !== undefined && (!cursor || !canonicalBase64URL(cursor)))) {
        throw new TypeError("Invalid FastDB collection query.");
      }
      const data = await request(`${databasePath(database.name)}/collections/${collection}/query`, signal, bearer, {
        method: "POST", databaseID: database.id, body: { limit: explorerPageSize, projection: ["/_id"], cursor },
      });
      if (!documentPage(data)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid document page.");
      }
      return data;
    },
    async queryCollection(database: Pick<Database, "id" | "name">, collection: string, source: string, bearer: string,
      signal?: AbortSignal, cursor?: string | null): Promise<QueryResult> {
      const response = await fetchRequest(`${collectionPath(database.name, collection)}/query`, signal, bearer, {
        method: "POST", databaseID: database.id, source: queryCursorSource(source, cursor),
      });
      const invalid = () => new StudioApiError(response.status, "invalid_response", "FastDB returned invalid query results.");
      const envelope = await response.text();
      let data: unknown;
      try {
        data = JSON.parse(envelope);
      } catch {
        throw invalid();
      }
      if (!object(data) || !documentPage(data, 100) || !queryStats(data.stats)) throw invalid();
      const encoded = jsonMembers(envelope).find((member) => member.key === "documents")?.source;
      const documents = encoded === undefined ? [] : jsonMembers(encoded, 101);
      if (documents.length !== data.documents.length) throw invalid();
      const rows = data.documents.map((document, index) => {
        const body = jsonMembers(documents[index].source).find((member) => member.key === "document")?.source;
        if (!body) throw invalid();
        return { id: document.id, revision: document.revision, source: body };
      });
      return { rows, stats: data.stats, more: data.more, nextCursor: data.next_cursor };
    },
    async explainCollectionQuery(database: Pick<Database, "id" | "name">, collection: string, source: string, bearer: string,
      signal?: AbortSignal): Promise<QueryPlan> {
      const data = await request(`${collectionPath(database.name, collection)}/query/explain`, signal, bearer, {
        method: "POST", databaseID: database.id, source,
      });
      if (!queryPlan(data)) throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid query plan.");
      return data;
    },
    async listIndexes(database: Pick<Database, "id" | "name">, collection: string, bearer: string,
      signal?: AbortSignal): Promise<{ indexes: CollectionIndex[]; incarnation: string }> {
      const response = await fetchRequest(`${collectionPath(database.name, collection)}/indexes`, signal, bearer, { databaseID: database.id });
      const incarnation = response.headers.get("FastDB-Database-Incarnation");
      const data: unknown = await response.json().catch(() => null);
      if (!incarnation || !databaseID.test(incarnation) || !object(data) || !Array.isArray(data.indexes) ||
          data.indexes.length > 8 || !data.indexes.every(collectionIndex)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid index catalog.");
      }
      return { indexes: data.indexes, incarnation };
    },
    async createIndexJob(database: Pick<Database, "id" | "name">, collection: { id: string; name: string },
      definition: IndexDefinition, bearer: string, signal?: AbortSignal, incarnation?: string): Promise<MaintenanceJob> {
      return queueIndexJob(database, collection, bearer, signal, undefined, definition, incarnation);
    },
    async rebuildIndexJob(database: Pick<Database, "id" | "name">, collection: { id: string; name: string },
      id: string, bearer: string, signal?: AbortSignal): Promise<MaintenanceJob> {
      return queueIndexJob(database, collection, bearer, signal, id);
    },
    async dropIndex(database: Pick<Database, "id" | "name">, collection: string, id: string, bearer: string,
      signal?: AbortSignal): Promise<void> {
      if (!indexID(id)) throw new TypeError("Invalid FastDB index ID.");
      await fetchRequest(`${collectionPath(database.name, collection)}/indexes/${id}`, signal, bearer, {
        method: "DELETE", databaseID: database.id,
      });
    },
    async getJob(id: string, bearer: string, signal?: AbortSignal): Promise<MaintenanceJob> {
      const data = await request(jobsPath(id), signal, bearer);
      if (!maintenanceJob(data) || data.id !== id) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid job status.");
      }
      return data;
    },
    async queueStorageMaintenance(database: Pick<Database, "id" | "name">, operation: StorageMaintenance,
      bearer: string, signal?: AbortSignal): Promise<MaintenanceJob> {
      const route = operation === "checkpoint" ? "checkpoints" : operation;
      return queueDatabaseJob(`${databasePath(database.name)}/${route}`, database.name, operation, bearer, signal,
        { databaseID: database.id });
    },
    async listBackups(database: Pick<Database, "id" | "name">, bearer: string, signal?: AbortSignal): Promise<Backup[]> {
      const data = await request(`${databasePath(database.name)}/backups`, signal, bearer, { databaseID: database.id });
      if (!object(data) || !Array.isArray(data.backups) || data.backups.length > 16 ||
          !data.backups.every((entry) => backup(entry, database.id))) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid backup list.");
      }
      return data.backups;
    },
    async queueBackup(database: Pick<Database, "id" | "name">, bearer: string, signal?: AbortSignal): Promise<MaintenanceJob> {
      return queueDatabaseJob(`${databasePath(database.name)}/backups`, database.name, "backup", bearer, signal,
        { databaseID: database.id });
    },
    async queueRestore(id: string, name: string, bearer: string, signal?: AbortSignal): Promise<MaintenanceJob> {
      if (!databaseID.test(id) || !databaseName.test(name)) throw new TypeError("Invalid FastDB restore target.");
      return queueDatabaseJob(`/api/v1/backups/${id}/restore`, name, "restore", bearer, signal, { body: { name } });
    },
    async listNamedKeys(bearer: string, signal?: AbortSignal): Promise<NamedKey[]> {
      const data = await request("/api/v1/auth/keys", signal, bearer);
      if (!object(data) || !Array.isArray(data.keys) || data.keys.length > 128 || !data.keys.every(namedKey)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid key metadata.");
      }
      return data.keys;
    },
    async getGrants(database: Database, bearer: string, signal?: AbortSignal): Promise<Grants> {
      const data = await request(`${databasePath(database.name)}/permissions`, signal, bearer, { databaseID: database.id });
      if (!object(data) || !grants(data.grants)) throw new StudioApiError(200, "invalid_response", "FastDB returned invalid grants.");
      return data.grants;
    },
    async saveGrants(database: Database, proposed: Grants, expected: Grants, bearer: string, signal?: AbortSignal): Promise<Grants> {
      if (!grants(proposed) || !grants(expected)) throw new TypeError("Invalid FastDB grants.");
      const data = await request(`${databasePath(database.name)}/permissions`, signal, bearer,
        { databaseID: database.id, method: "PUT", body: { grants: proposed, expected_grants: expected } });
      if (!object(data) || !grants(data.grants)) throw new StudioApiError(200, "invalid_response", "FastDB returned invalid grants.");
      return data.grants;
    },
    async importRaw(database: Database, file: Blob, bearer: string, signal?: AbortSignal): Promise<{ imported: number; revision: string }> {
      if (file.size === 0 || file.size > maxRawTransferBytes) throw new TypeError("Select a FastDB export file up to 4 MiB.");
      const data = await request(`${databasePath(database.name)}/import`, signal, bearer,
        { databaseID: database.id, method: "POST", file, media: rawTransferMedia });
      if (!object(data) || typeof data.imported !== "number" || !Number.isInteger(data.imported) ||
          data.imported < 0 || data.imported > 4096 || !counter(data.revision)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned invalid import results.");
      }
      return { imported: data.imported, revision: data.revision };
    },
    async exportRaw(database: Database, prefix: string, bearer: string, progress: (bytes: number) => void,
      signal?: AbortSignal): Promise<{ file: Blob; count: number }> {
      if (!canonicalBase64URL(prefix)) throw new TypeError("Enter a valid base64url prefix.");
      const response = await fetchRequest(`${databasePath(database.name)}/export`, signal, bearer,
        { databaseID: database.id, method: "POST", body: { format: "raw_jsonl", prefix } }, rawTransferMedia);
      if (!response.body || response.headers.get("Content-Type") !== rawTransferMedia) {
        throw new StudioApiError(response.status, "invalid_response", "FastDB returned an invalid export response.");
      }
      try {
        return await readRawExport(response.body, progress);
      } catch (error) {
        throw new StudioApiError(response.status, "invalid_export", error instanceof SyntaxError ? "The export contains malformed JSON." :
          error instanceof Error ? error.message : "Could not verify the export.");
      }
    },
    async cancelJob(id: string, bearer: string, signal?: AbortSignal): Promise<void> {
      await fetchRequest(jobsPath(id), signal, bearer, { method: "DELETE" });
    },
    async getDocument(database: Pick<Database, "id" | "name">, collection: string, id: string, bearer: string,
      signal?: AbortSignal): Promise<FullDocument> {
      const response = await fetchRequest(documentsPath(database.name, collection, id), signal, bearer, { databaseID: database.id });
      return readDocument(response, id);
    },
    async writeDocument(database: Pick<Database, "id" | "name">, collection: string, change: DocumentChange, bearer: string,
      signal?: AbortSignal): Promise<FullDocument | undefined> {
      const target = documentsPath(database.name, collection, change.kind === "insert" ? undefined : change.id);
      const action: Action = { databaseID: database.id };
      if (change.kind !== "insert") {
        const revision = scopedRevision.exec(change.etag)?.[1];
        if (!counter(revision) || revision === "0") throw new TypeError("Invalid FastDB document ETag.");
        action.ifMatch = change.etag;
      }
      if (change.kind === "delete") {
        const response = await fetchRequest(target, signal, bearer, { ...action, method: "DELETE" });
        if (response.status !== 204) throw new StudioApiError(response.status, "invalid_response", "FastDB returned an unexpected deletion response.");
        return undefined;
      }
      const method = change.kind === "insert" ? "POST" : change.kind === "replace" ? "PUT" : "PATCH";
      const response = await fetchRequest(target, signal, bearer, { ...action, method, source: change.source,
        media: change.kind === "patch" ? "application/json-patch+json" : "application/json" });
      return readDocument(response, change.kind === "insert" ? undefined : change.id);
    },
    async getCollectionSchema(database: Pick<Database, "id" | "name">, collection: string, bearer: string,
      signal?: AbortSignal, version?: string): Promise<CollectionSchema> {
      if (version !== undefined && (!counter(version) || version === "0")) throw new TypeError("Invalid FastDB schema version.");
      const suffix = version === undefined ? "" : "?version=" + version;
      const response = await fetchRequest(`${collectionPath(database.name, collection)}/schema${suffix}`, signal, bearer,
        { databaseID: database.id });
      const schema = await readCollectionSchema(response);
      if (version !== undefined && schema.version !== version) {
        throw new StudioApiError(response.status, "invalid_response", "FastDB returned an unexpected schema version.");
      }
      return schema;
    },
    async previewSchema(database: Pick<Database, "id" | "name">, collection: string, proposal: SchemaProposal, bearer: string,
      signal?: AbortSignal): Promise<SchemaCompatibility> {
      const data = await request(`${collectionPath(database.name, collection)}/schema/compatibility`, signal, bearer, {
        method: "POST", databaseID: database.id, source: schemaProposalBody(proposal),
      });
      if (!compatibilityReport(data)) throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid compatibility report.");
      return data;
    },
    async publishSchema(database: Pick<Database, "id" | "name">, collection: { name: string; id: string }, change: SchemaPublication,
      bearer: string, signal?: AbortSignal): Promise<CollectionSchema> {
      if (!databaseID.test(collection.id) || !counter(change.version) || !counter(change.snapshot)) {
        throw new TypeError("Invalid FastDB schema publication guard.");
      }
      const source = schemaProposalBody(change.proposal, { expected_collection_id: collection.id, expected_version: change.version,
        expected_snapshot_revision: change.snapshot, allow_incompatible: change.allowIncompatible });
      const response = await fetchRequest(`${collectionPath(database.name, collection.name)}/schema`, signal, bearer, {
        method: "PUT", databaseID: database.id, source, incarnation: change.incarnation,
      });
      const schema = await readCollectionSchema(response);
      if (schema.mode !== change.proposal.mode || BigInt(schema.version) !== BigInt(change.version) + 1n) {
        throw new StudioApiError(response.status, "invalid_response", "FastDB returned an unexpected published schema.");
      }
      return schema;
    },
    async validateSchemaSample(database: Pick<Database, "id" | "name">, collection: string, source: string, bearer: string,
      signal?: AbortSignal): Promise<SchemaSampleResult> {
      const data = await request(`${collectionPath(database.name, collection)}/schema/validate`, signal, bearer, {
        method: "POST", databaseID: database.id, source,
      });
      if (!object(data) || typeof data.valid !== "boolean" || !Array.isArray(data.violations)) {
        throw new StudioApiError(200, "invalid_response", "FastDB returned an invalid validation report.");
      }
      return { valid: data.valid, violations: violations(data.violations), truncated: data.truncated === true };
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
