import assert from "node:assert/strict";
import { test } from "node:test";
import { createHash } from "node:crypto";
import { createApi, StudioApiError } from "../src/api.ts";
import * as binary from "../src/binary.ts";

test("discovers databases with a bearer key on the same origin", async () => {
  const controller = new AbortController();
  const registration = {
    id: "11".repeat(16), name: "archive", mode: "lsm", state: "ready", operation_metrics: false,
  };
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases");
    assert.equal(options?.method, "GET");
    assert.equal(options?.credentials, "omit");
    assert.equal(options?.redirect, "error");
    assert.equal(options?.signal, controller.signal);
    assert.equal(new Headers(options?.headers).get("Authorization"), "Bearer test-only-key");
    return Response.json({ databases: [registration] });
  });
  assert.deepEqual(await api.listDatabases("test-only-key", controller.signal), [registration]);
});

test("keeps bearer credentials out of the public readiness request", async () => {
  const api = createApi(async (path, options) => {
    assert.equal(path, "/ready");
    assert.equal(new Headers(options?.headers).has("Authorization"), false);
    return Response.json({ status: "ok" });
  });
  await api.checkReadiness();
});

test("supports loopback mode without attaching an empty bearer header", async () => {
  const api = createApi(async (_, options) => {
    assert.equal(new Headers(options?.headers).has("Authorization"), false);
    return Response.json({ databases: [] });
  });
  assert.deepEqual(await api.listDatabases(""), []);
});

test("reports a structured server error", async () => {
  const api = createApi(async () =>
    Response.json({ error: { code: "unauthorized", message: "A valid bearer key is required." } }, { status: 401 }));
  await assert.rejects(api.listDatabases("wrong"), (error: unknown) =>
    error instanceof StudioApiError && error.status === 401 && error.code === "unauthorized");
});

test("rejects malformed API data on successful HTTP responses", async () => {
  const api = createApi(async () => Response.json({ databases: [{ name: "made-up" }] }));
  await assert.rejects(api.listDatabases(""), (error: unknown) =>
    error instanceof StudioApiError && error.code === "invalid_response");
  await assert.rejects(api.checkReadiness(), (error: unknown) =>
    error instanceof StudioApiError && error.code === "invalid_response");
});

const counters = {
  revision: "18446744073709551615", record_count: "9", memory_bytes: "9007199254740993",
  iterator_bytes: "0", open_iterators: "0",
};

test("reads exact native counters with the current scoped credential", async () => {
  const controller = new AbortController();
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases/archive/stats");
    assert.equal(options?.method, "GET");
    assert.equal(options?.signal, controller.signal);
    assert.equal(new Headers(options?.headers).get("Authorization"), "Bearer test-only-key");
    return Response.json(counters);
  });
  assert.deepEqual(await api.getDatabaseStats("archive", "test-only-key", controller.signal), counters);
});

test("rejects missing, numeric and out-of-range native counters", async () => {
  for (const invalid of [undefined, 1, "-1", "01", "18446744073709551616", "1\n"]) {
    const api = createApi(async () => Response.json({ ...counters, revision: invalid }));
    await assert.rejects(api.getDatabaseStats("archive", ""), (error: unknown) =>
      error instanceof StudioApiError && error.code === "invalid_response");
  }
});

test("rejects an invalid database name before requesting stats", async () => {
  const api = createApi(async () => assert.fail("invalid database name reached fetch"));
  await assert.rejects(api.getDatabaseStats("unknown name", ""), TypeError);
});

test("scans bounded raw KV pages using the current bearer and exact cursor", async () => {
  const signal = new AbortController().signal;
  const response = { records: [{ key: "YQAB", value: "AP8K", revision: "18446744073709551615" }], more: true, next_after: "YQAB" };
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases/archive/kv/scan");
    assert.equal(options?.method, "POST");
    assert.equal(options?.signal, signal);
    assert.equal(new Headers(options?.headers).get("Authorization"), "Bearer test-only-key");
    assert.deepEqual(JSON.parse(String(options?.body)), { prefix: "YQA", after: "YQAA", limit: 1 });
    return Response.json(response);
  });
  assert.deepEqual(await api.scanKeys("archive", { prefix: "YQA", after: "YQAA", limit: 1 }, "test-only-key", signal), response);
});

test("rejects malformed binary records and inconsistent pagination metadata", async () => {
  const row = { key: "YQA", value: "", revision: "1" };
  for (const response of [
    { records: [{ ...row, key: "YQ==" }], more: false },
    { records: [{ ...row, value: "YR" }], more: false },
    { records: [{ ...row, revision: 1 }], more: false },
    { records: [row, row], more: false },
    { records: [row], more: true },
    { records: [row], more: true, next_after: "YQ" },
  ]) {
    const api = createApi(async () => Response.json(response));
    await assert.rejects(api.scanKeys("archive", { prefix: "", limit: 1 }, ""), (error: unknown) =>
      error instanceof StudioApiError && error.code === "invalid_response");
  }
});

test("round-trips all bytes and lossless UTF-8 JSON source", () => {
  const bytes = Uint8Array.from({ length: 256 }, (_, index) => index);
  for (const format of ["hex", "base64", "bytes"] as const) {
    assert.deepEqual(binary.parseValue(binary.formatValue(bytes, format)!, format), bytes);
  }
  assert.equal(binary.formatValue(bytes, "text"), undefined);
  const json = " { \"n\" : 9007199254740993, \"s\":\"🙂\" }\n";
  const source = new TextEncoder().encode(json);
  assert.equal(binary.formatValue(source, "json"), json);
  assert.deepEqual(binary.parseValue(json, "json"), source);
  assert.deepEqual(binary.parseValue(binary.formatValue(new Uint8Array([239, 187, 191, 0]), "text")!, "text"), new Uint8Array([239, 187, 191, 0]));
  assert.equal(binary.parseValue("{", "json"), undefined);
  assert.equal(binary.parseValue("\uD800", "text"), undefined);
  assert.equal(binary.parseValue("256", "bytes"), undefined);
  assert.equal(binary.parseValue("YR", "base64"), undefined);
});

test("reads full binary bytes and exact expiry and revision metadata", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const data = new Uint8Array([0, 255, 128]);
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases/archive/kv/YQ");
    assert.equal(new Headers(options?.headers).get("FastDB-Database-ID"), db.id);
    assert.equal(new Headers(options?.headers).get("Accept"), "application/octet-stream");
    return new Response(data, { headers: {
      "Content-Type": "application/octet-stream", ETag: '"9007199254740993"',
      "FastDB-Expires-At-Ms": "1820000000000", "FastDB-Database-Incarnation": "22".repeat(16),
    } });
  });
  assert.deepEqual(await api.getKey(db, "YQ", ""), {
    bytes: data, revision: "9007199254740993", expiresAt: "1820000000000", incarnation: "22".repeat(16),
  });
});

test("commits writes as one expectation and mutation with exact TTL", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const incarnation = "22".repeat(16);
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases/archive/kv/batch");
    assert.equal(new Headers(options?.headers).get("FastDB-Database-ID"), db.id);
    assert.equal(new Headers(options?.headers).get("FastDB-Database-Incarnation"), incarnation);
    assert.deepEqual(JSON.parse(String(options?.body)), { operations: [
      { op: "expect", key: "YQ", revision: "9007199254740993" },
      { op: "put", key: "YQ", value: "AP8", ttl_ms: "3000" },
    ] });
    return Response.json({ revision: "9007199254740994" });
  });
  assert.equal(await api.writeKey(db, "YQ", "9007199254740993", incarnation, { bytes: new Uint8Array([0, 255]), ttl: "3000" }, ""), "9007199254740994");
});

test("reads bounded collections and projected documents with scoped cursors", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const collection = { name: "products", id: "33".repeat(16), revision: "2" };
  const revision = "18446744073709551615";
  const document = { id: "item-25", revision, etag: `"${db.id}.${revision}"`, document: { _id: "item-25" } };
  let calls = 0;
  const api = createApi(async (path, options) => {
    assert.equal(new Headers(options?.headers).get("FastDB-Database-ID"), db.id);
    assert.equal(new Headers(options?.headers).get("Authorization"), "Bearer test-only-key");
    if (++calls === 1) {
      assert.equal(path, "/api/v1/databases/archive/collections?limit=25&after=parts");
      assert.equal(options?.method, "GET");
      return Response.json({ collections: [collection], more: false });
    }
    assert.equal(path, "/api/v1/databases/archive/collections/products/query");
    assert.equal(options?.method, "POST");
    assert.deepEqual(JSON.parse(String(options?.body)), { limit: 25, projection: ["/_id"], cursor: "YWJj" });
    return Response.json({ documents: [document], more: false });
  });
  assert.deepEqual(await api.listCollections(db, "parts", "test-only-key"), { collections: [collection], more: false });
  assert.deepEqual(await api.listDocuments(db, "products", "YWJj", "test-only-key"), { documents: [document], more: false });
});

test("rejects inconsistent collection pagination and document revisions", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const api = createApi(async (path) => String(path).endsWith("/query")
    ? Response.json({ documents: [{ id: "item", revision: "3", etag: `"${db.id}.2"`, document: { _id: "item" } }], more: false })
    : Response.json({ collections: [{ name: "products", id: "33".repeat(16), revision: "2" }], more: true, next_after: "other" }));
  const invalid = (error: unknown) => error instanceof StudioApiError && error.code === "invalid_response";
  await assert.rejects(api.listCollections(db, undefined, ""), invalid);
  await assert.rejects(api.listDocuments(db, "products", undefined, ""), invalid);
});

test("loads raw document JSON and sends scoped edits without rounding numbers", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const tag = `"${db.id}.9007199254740993"`;
  const document = '{"_id":"a/😀","details":{"amount":9007199254740993001,"text":"} , ["}}';
  const patch = '[{"op":"replace","path":"/details/amount","value":9007199254740993001}]';
  const signal = new AbortController().signal;
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases/archive/collections/orders/documents/YS_wn5iA");
    const headers = new Headers(options?.headers);
    assert.equal(headers.get("FastDB-Database-ID"), db.id);
    assert.equal(headers.get("Authorization"), "Bearer scoped");
    assert.equal(options?.signal, signal);
    if (options?.method === "PATCH") {
      assert.equal(headers.get("If-Match"), tag);
      assert.equal(headers.get("Content-Type"), "application/json-patch+json");
      assert.equal(options.body, patch);
    }
    return new Response(`{"revision":"9007199254740993","document":${document}}`, {
      headers: { ETag: tag, "Content-Type": "application/json" },
    });
  });
  const current = await api.getDocument(db, "orders", "a/😀", "scoped", signal);
  assert.equal(current.source, document);
  assert.equal(current.etag, tag);
  const changed = await api.writeDocument(db, "orders", { kind: "patch", id: "a/😀", etag: tag, source: patch }, "scoped", signal);
  assert.equal(changed?.source, document);
});

test("exposes schema paths and requires a valid scoped validator for document edits", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const violation = { instance_path: "/details/quantity", keyword_path: "/properties/details/properties/quantity/type" };
  const api = createApi(async (_path, options) => {
    assert.equal(new Headers(options?.headers).get("If-Match"), `"${db.id}.1"`);
    return Response.json({ error: { code: "schema_violation", message: "Invalid document", violations: [violation] } }, { status: 422 });
  });
  await assert.rejects(api.writeDocument(db, "orders", { kind: "replace", id: "a", etag: `"${db.id}.1"`, source: "{}" }, ""),
    (error: unknown) => error instanceof StudioApiError && error.status === 422 && error.violations[0]?.instance_path === violation.instance_path);
  await assert.rejects(api.writeDocument(db, "orders", { kind: "delete", id: "a", etag: "*" }, ""), TypeError);
});

test("reads the active schema source and submits a dry-run sample losslessly", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const schema = '{"type":"object","properties":{"n":{"minimum":9007199254740993001}}}';
  const sample = '{"n":9007199254740993000}';
  const violation = { instance_path: "/n", keyword_path: "/properties/n/minimum" };
  const api = createApi(async (path, options) => {
    const headers = new Headers(options?.headers);
    assert.equal(headers.get("FastDB-Database-ID"), db.id);
    assert.equal(headers.get("Authorization"), "Bearer reader");
    if (options?.method === "GET") {
      assert.equal(path, "/api/v1/databases/archive/collections/orders/schema");
      return new Response(`{"mode":"strict","version":"8","schema":${schema}}`);
    }
    assert.equal(path, "/api/v1/databases/archive/collections/orders/schema/validate");
    assert.equal(options?.method, "POST");
    assert.equal(options?.body, sample);
    return Response.json({ valid: false, violations: [violation], truncated: true });
  });
  assert.deepEqual(await api.getCollectionSchema(db, "orders", "reader"), { mode: "strict", version: "8", source: schema });
  assert.deepEqual(await api.validateSchemaSample(db, "orders", sample, "reader"), {
    valid: false, violations: [violation], truncated: true,
  });
});

test("loads schema history and pins policy publication to the reviewed snapshot", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const entry = { name: "orders", id: "22".repeat(16) };
  const source = '{"minimum":9007199254740993001}';
  const proposal = { mode: "strict" as const, source };
  const report = { snapshot_revision: "9007199254740995", checked: 1, invalid: 1,
    examples: [{ id: "legacy", validation: { valid: false, violations: [], truncated: true } }] };
  const endpoint = "/api/v1/databases/archive/collections/orders/schema";
  const api = createApi(async (path, options) => {
    assert.equal(new Headers(options?.headers).get("FastDB-Database-ID"), db.id);
    if (options?.method === "GET") {
      assert.equal(path, endpoint + "?version=9007199254740993");
      return new Response('{"mode":"warn","version":"9007199254740993","schema":false}');
    }
    const body = String(options?.body);
    assert.ok(body.includes(source), body);
    if (options?.method === "POST") {
      assert.equal(path, endpoint + "/compatibility");
      assert.equal(JSON.parse(body).mode, "strict");
      return Response.json(report);
    }
    assert.equal(path, endpoint);
    assert.equal(options?.method, "PUT");
    const input = JSON.parse(body);
    assert.equal(input.expected_version, "9007199254740993");
    assert.equal(input.expected_snapshot_revision, report.snapshot_revision);
    assert.equal(input.expected_collection_id, entry.id);
    assert.equal(input.allow_incompatible, true);
    assert.equal(new Headers(options?.headers).get("FastDB-Database-Incarnation"), "ff".repeat(16));
    return new Response(`{"mode":"strict","version":"9007199254740994","schema":${source},"compatibility":${JSON.stringify(report)}}`);
  });
  assert.deepEqual(await api.getCollectionSchema(db, "orders", "", undefined, "9007199254740993"),
    { mode: "warn", version: "9007199254740993", source: "false" });
  assert.deepEqual(await api.previewSchema(db, "orders", proposal, "scope"), report);
  assert.deepEqual(await api.publishSchema(db, entry, { proposal, version: "9007199254740993",
    snapshot: report.snapshot_revision, allowIncompatible: true, incarnation: "ff".repeat(16) }, "scope"),
  { mode: "strict", version: "9007199254740994", source });
});

test("runs and explains an exact structured query for the selected database", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const source = '{"filter":{"/n":{"$gte":9007199254740993000}},"limit":1}';
  const plan = { strategy: "collection_scan", order: [{ field: "/_id", direction: "asc" }],
    limit: 1, max_scanned: 10000, max_scan_bytes: 65536, max_result_bytes: 32768, max_sort_bytes: 0 };
  const stats = { plan: "collection_scan", snapshot_revision: "9", pages: 1, examined: 2, scanned_bytes: 90, returned_bytes: 37 };
  const result = '{"_id":"a","n":9007199254740993001}';
  const route = "/api/v1/databases/archive/collections/orders/query";
  const api = createApi(async (path, options) => {
    assert.equal(options?.method, "POST");
    assert.equal(options?.body, source);
    assert.equal(new Headers(options?.headers).get("FastDB-Database-ID"), db.id);
    assert.equal(new Headers(options?.headers).get("Authorization"), "Bearer scoped");
    if (path === route + "/explain") return Response.json(plan);
    assert.equal(path, route);
    const etag = JSON.stringify('"' + db.id + '.9"');
    return new Response(`{"documents":[{"document":${result},"revision":"9","id":"a","etag":${etag}}],"more":true,"next_cursor":"YWJj","stats":${JSON.stringify(stats)}}`);
  });
  assert.deepEqual(await api.explainCollectionQuery(db, "orders", source, "scoped"), plan);
  assert.deepEqual(await api.queryCollection(db, "orders", source, "scoped"), {
    rows: [{ id: "a", revision: "9", source: result }], stats, more: true, nextCursor: "YWJj",
  });
});

test("adds and clears a query cursor without rounding the query numbers", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const source = '{"filter":{"/n":{"$gte":9007199254740993000}},"limit":1}';
  const api = createApi(async (_path, options) => {
    const sent = String(options?.body);
    assert.match(sent, /9007199254740993000/);
    assert.equal(JSON.parse(sent).cursor, sent.includes("discard") ? undefined : "YWJj");
    return Response.json({ documents: [], more: false, stats: {
      plan: "collection_scan", snapshot_revision: "9", pages: 1, examined: 0, scanned_bytes: 0, returned_bytes: 0,
    } });
  });
  await api.queryCollection(db, "orders", source, "scoped", undefined, "YWJj");
  await api.queryCollection(db, "orders", source.slice(0, -1) + ',"cursor":"ZWZnaA","index":"discard"}', "scoped", undefined, null);
});

test("queues an index build and validates actual job status", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const collection = { id: "22".repeat(16), name: "orders" };
  const id = "33".repeat(16);
  const definition = { name: "n_up", unique: true, fields: [{ field: "/n", direction: "asc" as const }] };
  const pending = { id, database: db.name, collection: collection.name, operation: "create_index",
    state: "queued", created_at: "2026-12-05T12:00:00Z" };
  const api = createApi(async (path, options) => {
    const headers = new Headers(options?.headers);
    assert.equal(headers.get("Authorization"), "Bearer scoped");
    if (options?.method === "POST") {
      assert.equal(path, "/api/v1/databases/archive/collections/orders/indexes");
      assert.equal(headers.get("FastDB-Database-ID"), db.id);
      assert.equal(headers.get("FastDB-Collection-ID"), collection.id);
      assert.equal(headers.get("FastDB-Database-Incarnation"), "ff".repeat(16));
      assert.equal(headers.get("Prefer"), "respond-async");
      assert.deepEqual(JSON.parse(String(options.body)), definition);
      return Response.json(pending, { status: 202, headers: { Location: "/api/v1/jobs/" + id } });
    }
    assert.equal(path, "/api/v1/jobs/" + id);
    return Response.json({ ...pending, state: "failed", error_code: "conflict", finished_at: "2026-12-05T12:00:01Z" });
  });
  assert.deepEqual(await api.createIndexJob(db, collection, definition, "scoped", undefined, "ff".repeat(16)), pending);
  const job = await api.getJob(id, "scoped");
  assert.equal(job.state, "failed");
  assert.equal(job.error_code, "conflict");
});

test("reads a scoped storage page with exact generation, offset and file metadata", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const signal = new AbortController().signal;
  const page = { generation: "9007199254740993", next_offset: "9007199254740994", files: [{
    id: "18446744073709551615", kind: "sstable", bytes: "9007199254740995", level: 0,
    sequence_begin: "9007199254740996", sequence_end: "9007199254740997", active: false,
  }] };
  const query = { generation: page.generation, offset: "9007199254740993", limit: 1 };
  const api = createApi(async (path, options) => {
    const url = new URL(String(path), "https://example.invalid");
    assert.equal(url.pathname, "/api/v1/databases/archive/storage");
    assert.deepEqual(Object.fromEntries(url.searchParams), { ...query, limit: "1" });
    const headers = new Headers(options?.headers);
    assert.equal(headers.get("FastDB-Database-ID"), db.id);
    assert.equal(headers.get("Authorization"), "Bearer scoped");
    assert.equal(options?.signal, signal);
    return Response.json(page);
  });
  assert.deepEqual(await api.listStorage(db, query, "scoped", signal), page);
});

test("rejects invalid storage file data and inconsistent continuations", async () => {
  const db = { id: "11".repeat(16), name: "archive" };
  const file = { id: "2", kind: "wal", bytes: "32", level: 0, sequence_begin: "0", sequence_end: "7", active: true };
  const page = { generation: "3", files: [file], next_offset: "1" };
  let payload: unknown;
  const api = createApi(async () => Response.json(payload));
  for (const candidate of [
    { ...page, generation: 3 }, { ...page, generation: "0" }, { ...page, next_offset: "0" },
    { ...page, next_offset: "2" }, { ...page, files: [] },
    { ...page, files: [{ ...file, bytes: "18446744073709551616" }] },
    { ...page, files: [{ ...file, active: true, kind: "sstable" }] },
    { ...page, files: [{ ...file, sequence_begin: "8" }] },
  ]) {
    payload = candidate;
    await assert.rejects(api.listStorage(db, { limit: 1 }, ""), { code: "invalid_response" });
  }
  payload = page;
  await assert.rejects(api.listStorage(db, { limit: 1, offset: "1" }, ""), TypeError);
  await assert.rejects(api.listStorage(db, { limit: 1, generation: "4", offset: "1" }, ""), { code: "invalid_response" });
  payload = { generation: "0", files: [] };
  assert.deepEqual(await api.listStorage(db, { limit: 1 }, ""), payload);
});

test("verifies exact streamed export bytes and rejects damaged terminal frames", async () => {
  const db = { id: "11".repeat(16), name: "archive", mode: "lsm", state: "ready", operation_metrics: false } as const;
  const header = '{"type":"header","format":"fastdb-raw-jsonl-v1","revision":"1"}\n';
  const record = '{"type":"record","key":"AA","value":"AP8","revision":"1"}\n';
  const digest = createHash("sha256").update(record).digest("hex");
  const terminal = JSON.stringify({ type: "end", count: 1, sha256: digest }) + "\n";
  let source = header + record + terminal;
  const api = createApi(async (path, options) => {
    assert.equal(path, "/api/v1/databases/archive/export");
    assert.equal(new Headers(options?.headers).get("FastDB-Database-ID"), db.id);
    const encoded = new TextEncoder().encode(source);
    return new Response(new ReadableStream({
      start(controller) {
        for (let i = 0; i < encoded.length; i += 13) controller.enqueue(encoded.subarray(i, i + 13));
        controller.close();
      },
    }), { headers: { "Content-Type": "application/x-ndjson" } });
  });
  const progress: number[] = [];
  const downloaded = await api.exportRaw(db, "AA", "admin", (bytes) => progress.push(bytes));
  assert.equal(downloaded.count, 1);
  assert.equal(await downloaded.file.text(), source);
  assert.equal(progress.at(-1), source.length);
  assert.ok(progress.length > 1);

  for (const broken of [header + record, source.replace("AP8", "AAA"), source + "\n",
    header + record + '{"type":"error","code":"limit_exceeded"}\n']) {
    source = broken;
    await assert.rejects(api.exportRaw(db, "", "admin", () => {}), { code: "invalid_export" });
  }
});
