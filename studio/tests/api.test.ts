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
