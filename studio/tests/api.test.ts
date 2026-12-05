import assert from "node:assert/strict";
import { test } from "node:test";
import { createApi, StudioApiError } from "../src/api.ts";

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
