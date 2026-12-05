import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";

const image = process.argv[2];
if (!image) throw new Error("Usage: node tests/server_container_smoke.mjs IMAGE");

const suffix = randomBytes(6).toString("hex");
const volume = "fastdb-smoke-" + suffix;
const testContainers = new Set();
const secret = randomBytes(32);
const bearer = secret.toString("base64url");
const digest = createHash("sha256").update(secret).digest("hex");
const mount = `type=volume,source=${volume},target=/data`;

function docker(args, input, wanted = 0) {
  const result = spawnSync("docker", args, {
    input, timeout: 30000, maxBuffer: 2 * 1024 * 1024, windowsHide: true,
  });
  if (result.error) throw new Error(`Could not execute docker ${args[0]}: ${result.error.code}`);
  assert.equal(result.status, wanted, `docker ${args[0]} returned ${result.status}: ${result.stderr}`);
  return args[0] === "logs" ? Buffer.concat([result.stdout, result.stderr]) : result.stdout;
}

function inspect(kind, name) {
  return JSON.parse(docker([kind, "inspect", name]).toString())[0];
}

async function launch(label) {
  const name = `${volume}-${label}`;
  docker(["create", "--name", name, "--network", "none", "--read-only", "--cap-drop", "ALL",
    "--security-opt", "no-new-privileges", "--mount", mount, "--health-interval", "1s",
    "--env", `FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256=${digest}`, image]);
  testContainers.add(name);
  docker(["start", name]);
  for (let attempt = 0; attempt < 35; attempt++) {
    const { State } = inspect("container", name);
    if (State.Health?.Status === "healthy") return name;
    if (!State.Running || State.Health?.Status === "unhealthy") break;
    await delay(1000);
  }
  throw new Error(`FastDB did not become healthy: ${docker(["logs", name]).toString()}`);
}

function request(container, method, path, { input, media, status = 200, authenticated = true } = {}) {
  const args = ["exec", "-i", container, "curl", "--silent", "--show-error", "--max-time", "10",
    "--request", method, "--write-out", "\n%{http_code}", "http://127.0.0.1:8080" + path];
  if (authenticated) args.push("--header", "Authorization: Bearer " + bearer);
  if (input !== undefined) args.push("--header", "Content-Type: " + media, "--data-binary", "@-");
  const output = docker(args, input);
  const split = output.lastIndexOf(10);
  assert.ok(split >= 0, "curl should report the HTTP status");
  assert.equal(Number(output.subarray(split + 1).toString()), status, `${method} ${path}`);
  return output.subarray(0, split);
}

function stop(container) {
  docker(["stop", "--time", "20", container]);
  assert.equal(inspect("container", container).State.ExitCode, 0, "FastDB should drain on SIGTERM");
  docker(["rm", container]);
  testContainers.delete(container);
}

const metadata = inspect("image", image).Config;
assert.equal(metadata.User, "10001:10001");
assert.equal(metadata.Entrypoint?.[0], "/usr/local/bin/fastdb-server");
assert.ok(metadata.Healthcheck?.Test);
assert.ok(Object.hasOwn(metadata.Volumes ?? {}, "/data"));

docker(["volume", "create", volume]);
try {
  const missingAuth = volume + "-noauth";
  docker(["create", "--name", missingAuth, "--network", "none", "--mount", mount, image]);
  testContainers.add(missingAuth);
  docker(["start", "--attach", missingAuth], undefined, 1);
  assert.match(docker(["logs", missingAuth]).toString(), /invalid argument/i);
  docker(["rm", missingAuth]);
  testContainers.delete(missingAuth);

  const first = await launch("first");
  assert.equal(docker(["exec", first, "id", "-u"]).toString().trim(), "10001");
  request(first, "GET", "/ready", { authenticated: false });
  request(first, "GET", "/api/v1/databases", { authenticated: false, status: 401 });
  const studio = request(first, "GET", "/studio/", { authenticated: false }).toString();
  const asset = studio.match(/src="(\/studio\/assets\/[^"]+\.js)"/)?.[1];
  assert.ok(asset, "Studio should link to its same-origin production bundle");
  assert.ok(request(first, "GET", asset, { authenticated: false }).length > 0);

  const records = [
    ["lsm-store", "lsm", Buffer.from([0, 255, 5])],
    ["persistent-store", "memory_persistent", Buffer.from([0, 128, 7])],
  ];
  for (const [name, mode, bytes] of records) {
    request(first, "POST", "/api/v1/databases", { input: JSON.stringify({ name, mode }),
      media: "application/json", status: 201 });
    request(first, "PUT", `/api/v1/databases/${name}/kv/AA`, { input: bytes,
      media: "application/octet-stream", status: 204 });
    request(first, "POST", `/api/v1/databases/${name}/${mode === "lsm" ? "flush" : "checkpoints"}`, { status: 204 });
  }
  stop(first);

  const second = await launch("second");
  for (const [name, , bytes] of records) {
    request(second, "POST", `/api/v1/databases/${name}/open`, { status: 204 });
    assert.deepEqual(request(second, "GET", `/api/v1/databases/${name}/kv/AA`), bytes);
  }
  stop(second);
  console.log("PASS non-root FastDB server, readiness, same-origin Studio, authenticated access and two persistent modes across containers");
} finally {
  try {
    for (const container of testContainers) docker(["rm", "--force", container]);
  } finally {
    docker(["volume", "rm", volume]);
  }
}
