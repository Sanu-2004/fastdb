import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { request } from "node:https";
import { fileURLToPath } from "node:url";

const project = "fastdb-local-smoke-" + randomBytes(6).toString("hex");
const root = fileURLToPath(new URL("../", import.meta.url));
const composeFile = process.argv[3] ?? "compose.local.yaml";
const env = { ...process.env, FASTDB_HTTPS_PORT: "0" };
if (process.argv[2]) env.FASTDB_IMAGE = process.argv[2];

function docker(args, timeout = 30000) {
  const result = spawnSync("docker", args, { cwd: root, env, timeout, encoding: "utf8", windowsHide: true });
  if (result.error) throw result.error;
  assert.equal(result.status, 0, `docker ${args[0]} failed: ${result.stderr}`);
  return result.stdout.trim();
}

function compose(args, timeout) {
  return docker(["compose", "-f", composeFile, "-p", project, ...args], timeout);
}

function call(address, path, { ca, token, method = "GET", input } = {}) {
  const headers = {};
  const body = input === undefined ? undefined : JSON.stringify(input);
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (token) headers.Authorization = "Bearer " + token;
  return new Promise((resolve, reject) => {
    const req = request(address + path, { ca, headers, method, timeout: 5000 }, (res) => {
      res.setEncoding("utf8");
      let content = "";
      res.on("data", (chunk) => { content += chunk; });
      res.on("error", reject);
      res.on("end", () => resolve({ status: res.statusCode, content }));
    });
    req.on("error", reject);
    req.on("timeout", () => req.destroy(new Error("FastDB local HTTPS timeout")));
    req.end(body);
  });
}

const up = () => compose(["up", "--no-build", "--wait", "--wait-timeout", "45"], 60000);
const adminKey = () => compose(["run", "--rm", "--no-deps", "--entrypoint", "cat", "setup",
  "/var/lib/fastdb-local/credentials/current/admin.key"]);
const caCert = () => compose(["exec", "-T", "fastdb", "cat", "/run/fastdb/ca.pem"]);
function address() {
  const value = compose(["port", "fastdb", "8080"]);
  assert.match(value, /^127\.0\.0\.1:[1-9][0-9]*$/);
  return "https://" + value;
}

compose(["config", "--quiet"]);
try {
  up();
  const token = adminKey();
  const ca = caCert();
  assert.ok(/^[A-Za-z0-9_-]{43}$/.test(token), "expected a generated bootstrap key");
  assert.match(ca, /^-----BEGIN CERTIFICATE-----/);
  let origin = address();
  const db = "/api/v1/databases/demo";
  async function check(path, status, options = {}) {
    const result = await call(origin, path, { ca, token, ...options });
    assert.equal(result.status, status, `${options.method ?? "GET"} ${path}`);
    return result.content;
  }
  await assert.rejects(call(origin, "/ready"), { code: "UNABLE_TO_VERIFY_LEAF_SIGNATURE" });
  await check("/ready", 200, { token: undefined });
  await check("/api/v1/databases", 401, { token: undefined });
  const studio = await check("/studio/", 200, { token: undefined });
  const asset = studio.match(/src="(\/studio\/assets\/[^"]+\.js)"/)?.[1];
  assert.ok(asset, "expected the Studio application");
  await check(asset, 200, { token: undefined });
  await check("/docs", 200, { token: undefined });
  const [server] = JSON.parse(docker(["inspect", compose(["ps", "-q", "fastdb"])]));
  const [setup] = JSON.parse(docker(["inspect", compose(["ps", "-a", "-q", "setup"])]));
  assert.equal(setup.HostConfig.NetworkMode, "none");
  assert.equal(server.Config.User, "10001:10001");
  assert.equal(server.HostConfig.ReadonlyRootfs, true);
  assert.deepEqual(server.Mounts.filter((mount) => mount.RW).map((mount) => mount.Destination), ["/data"]);
  assert.ok(server.Mounts.some((mount) => mount.Destination === "/run/fastdb" && !mount.RW));
  assert.ok(!server.Mounts.some((mount) => mount.Name ===
    setup.Mounts.find((mounted) => mounted.Destination.endsWith("/credentials"))?.Name));
  assert.ok(!compose(["logs", "--no-color"]).includes(token), "bootstrap key appeared in logs");

  await check("/api/v1/databases", 201, { method: "POST", input: { name: "demo", mode: "lsm" } });
  await check(db + "/collections", 201, { method: "POST", input: { name: "orders" } });
  const orders = db + "/collections/orders";
  await check(orders + "/documents", 201, { method: "POST", input: { _id: "one", status: "open" } });
  async function verifyQuery() {
    const result = JSON.parse(await check(orders + "/query", 200, {
      method: "POST", input: { filter: { "/status": { "$eq": "open" } } },
    }));
    assert.deepEqual(result.documents.map((document) => document.id), ["one"]);
  }
  await verifyQuery();
  compose(["down"]);
  up();
  origin = address();
  assert.ok(adminKey() === token, "bootstrap key changed on recreation");
  assert.equal(caCert(), ca);
  await check(db + "/open", 204, { method: "POST" });
  await verifyQuery();
  console.log("PASS Local Compose creates private TLS and credentials, serves Studio and API docs, and preserves queryable data on recreation");
} finally {
  compose(["down", "--volumes", "--remove-orphans"], 55000);
}
