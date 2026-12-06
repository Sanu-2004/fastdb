import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { chmod, mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { request as httpsRequest } from "node:https";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const image = process.argv[2];
const build = process.argv[3] === "--build";
if (!image || (process.argv.length > 3 && !build) || process.argv.length > 4) {
  throw new Error("Usage: node tests/compose_smoke.mjs SERVER_IMAGE [--build]");
}

const repo = fileURLToPath(new URL("../", import.meta.url));
const project = "fastdb-compose-" + randomBytes(6).toString("hex");
const credential = randomBytes(32);
const bearer = credential.toString("base64url");
const digest = createHash("sha256").update(credential).digest("hex");
const temporary = await mkdtemp(join(tmpdir(), "fastdb-compose-"));
const secrets = join(temporary, "mount");
const environment = { ...process.env, FASTDB_IMAGE: image, FASTDB_SECRETS_DIR: secrets, FASTDB_HTTPS_PORT: "0" };
let configured = false;

function docker(args, timeout = 30000) {
  const result = spawnSync("docker", args, {
    cwd: repo, env: environment, timeout, maxBuffer: 2 * 1024 * 1024, encoding: "utf8", windowsHide: true,
  });
  if (result.error) throw new Error(`Could not execute docker ${args[0]}: ${result.error.code}`);
  assert.equal(result.status, 0, `docker ${args[0]} failed: ${result.stderr}`);
  return result.stdout.trim();
}

function compose(args, timeout) {
  return docker(["compose", "--file", "compose.yaml", "--project-name", project, ...args], timeout);
}

// Generate isolated test credentials using the runtime's OpenSSL. The CA key
// exists only on the helper container's tmpfs.
function makeCertificates() {
  const script = [
    "set -eu; umask 077",
    "openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=FastDB Compose test CA' -addext 'basicConstraints=critical,CA:TRUE' -keyout ca.key -out ca.pem >/dev/null 2>&1",
    "openssl req -new -newkey rsa:2048 -nodes -subj '/CN=localhost' -keyout tls.key -out tls.csr >/dev/null 2>&1",
    "printf '%s\\n' 'subjectAltName=DNS:localhost,IP:127.0.0.1' 'extendedKeyUsage=serverAuth' > tls.ext",
    "openssl x509 -req -in tls.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 1 -extfile tls.ext -out tls.pem >/dev/null 2>&1",
    "for name in ca.pem tls.pem tls.key; do base64 -w0 \"$name\"; printf '\\n'; done",
  ].join("\n");
  const output = docker(["run", "--rm", "--network", "none", "--read-only", "--tmpfs",
    "/tmp:rw,noexec,nosuid,nodev,size=4m,mode=1777", "--workdir", "/tmp", "--entrypoint", "/bin/sh", image, "-c", script]);
  const files = output.split("\n").map((line) => Buffer.from(line, "base64"));
  assert.equal(files.length, 3, "expected only the CA certificate, leaf certificate and leaf key");
  return files;
}

function serviceAddress() {
  const address = compose(["port", "fastdb", "8080"]);
  assert.match(address, /^127\.0\.0\.1:[1-9][0-9]*$/, "Compose should publish onto host loopback");
  return `https://${address}`;
}

function call(origin, path, { ca, method = "GET", body, authenticated = true, originHeader, servername } = {}) {
  return new Promise((resolve, reject) => {
    const headers = {};
    if (authenticated) headers.Authorization = "Bearer " + bearer;
    if (originHeader) headers.Origin = originHeader;
    let bytes = body;
    if (body !== undefined) {
      headers["Content-Type"] = Buffer.isBuffer(body) ? "application/octet-stream" : "application/json";
      if (!Buffer.isBuffer(body)) bytes = Buffer.from(JSON.stringify(body));
      headers["Content-Length"] = bytes.length;
    }
    const req = httpsRequest(origin + path, { ca, method, headers, servername, rejectUnauthorized: true, timeout: 5000 }, (res) => {
      const chunks = [];
      res.on("data", (chunk) => chunks.push(chunk));
      res.on("error", reject);
      res.on("end", () => resolve({ status: res.statusCode, body: Buffer.concat(chunks) }));
    });
    req.on("timeout", () => req.destroy(new Error("FastDB HTTPS request timed out")));
    req.on("error", reject);
    req.end(bytes);
  });
}

try {
  await mkdir(secrets);
  await chmod(secrets, 0o755);
  compose(["config", "--quiet"]);
  if (build) compose(["build", "fastdb"], 300000);
  const [ca, certificate, key] = makeCertificates();
  // The private parent is local to the test. Its bind-mounted child must be
  // readable by UID 10001 regardless of the UID running this harness.
  for (const [name, value] of [["ca.pem", ca], ["tls.pem", certificate], ["tls.key", key],
    ["fastdb.yaml", `bootstrap_admin_key_sha256: "${digest}"\n`]]) {
    const path = join(secrets, name);
    await writeFile(path, value, { mode: 0o400, flag: "wx" });
    await chmod(path, 0o444);
  }

  configured = true;
  const waitHealthy = () => compose(["up", "--detach", "--no-build", "--wait", "--wait-timeout", "45"], 65000);
  waitHealthy();
  let origin = serviceAddress();
  async function check(path, options = {}, status = 200) {
    const result = await call(origin, path, { ca, ...options });
    assert.equal(result.status, status, `${options.method ?? "GET"} ${path}`);
    return result.body;
  }
  const id = compose(["ps", "--quiet", "fastdb"]);
  const [container] = JSON.parse(docker(["inspect", id]));
  assert.equal(container.Config.User, "10001:10001");
  assert.equal(container.HostConfig.ReadonlyRootfs, true);
  assert.equal(container.HostConfig.Privileged, false);
  assert.notEqual(container.HostConfig.NetworkMode, "host");
  assert.deepEqual(container.HostConfig.CapDrop, ["ALL"]);
  assert.ok(container.HostConfig.SecurityOpt.includes("no-new-privileges:true"));
  assert.ok(container.Config.Healthcheck.Test.includes("--cacert"));
  assert.ok(container.Config.Healthcheck.Test.includes("/run/fastdb/ca.pem"));
  assert.ok(container.Mounts.some((mount) => mount.Destination === "/run/fastdb" && !mount.RW));
  assert.deepEqual(container.Mounts.filter((mount) => mount.RW).map((mount) => mount.Destination), ["/data"]);
  assert.equal(container.Config.Env.some((entry) => entry.includes(bearer) || entry.includes(digest)), false,
    "bootstrap material must stay out of the container environment");
  compose(["exec", "-T", "fastdb", "sh", "-ec", [
    'test "$(id -u):$(id -g)" = 10001:10001',
    'test -w /data && test -r /run/fastdb/tls.key && test ! -w /run/fastdb && test ! -w /run/fastdb/tls.key',
    'test ! -e /var/run/docker.sock',
    'grep -Eq "^CapEff:[[:space:]]+0+$" /proc/self/status',
    'grep -Eq "^NoNewPrivs:[[:space:]]+1$" /proc/self/status',
  ].join("\n")]);
  const volume = container.Mounts.find((mount) => mount.Destination === "/data" && mount.Type === "volume")?.Name;
  assert.ok(volume, "expected a dedicated named data volume");

  await assert.rejects(call(origin, "/ready", { authenticated: false }),
    (error) => ["UNABLE_TO_VERIFY_LEAF_SIGNATURE", "SELF_SIGNED_CERT_IN_CHAIN", "UNABLE_TO_GET_ISSUER_CERT_LOCALLY"].includes(error.code));
  await assert.rejects(call(origin, "/ready", { ca, servername: "wrong-name.invalid", authenticated: false }),
    { code: "ERR_TLS_CERT_ALTNAME_INVALID" });
  await check("/ready", { authenticated: false });
  await check("/api/v1/databases", { authenticated: false }, 401);
  await check("/api/v1/databases", { originHeader: "https://wrong-origin.invalid" }, 403);
  await check("/api/v1/databases", { originHeader: origin });
  const queryMarker = "fastdb-private-compose-query";
  await check(`/api/v1/databases?trace=${queryMarker}`, { authenticated: false }, 401);
  const serviceLogs = compose(["logs", "--no-color", "fastdb"]);
  assert.ok(serviceLogs.includes("HTTP request completed"), "expected request logging in Compose");
  for (const marker of [bearer, digest, queryMarker]) {
    assert.equal(serviceLogs.includes(marker), false, "Compose logs exposed a fixture secret");
  }
  const studio = (await check("/studio/", { authenticated: false })).toString();
  const asset = studio.match(/src="(\/studio\/assets\/[^"]+\.js)"/)?.[1];
  assert.ok(asset, "expected an asset served from the trusted Studio origin");
  assert.ok((await check(asset, { authenticated: false })).length > 0);

  const fixtures = [
    ["lsm-store", "lsm", "flush", Buffer.from([0, 255, 1])],
    ["persistent-store", "memory_persistent", "checkpoints", Buffer.from([0, 128, 2])],
  ];
  const registrations = new Map();
  for (const [name, mode, publish, value] of fixtures) {
    const database = "/api/v1/databases/" + name;
    const created = JSON.parse(await check("/api/v1/databases", { method: "POST", body: { name, mode } }, 201));
    registrations.set(name, created.id);
    await check(database + "/kv/AA", { method: "PUT", body: value }, 204);
    await check(database + "/" + publish, { method: "POST" }, 204);
    await check(database + "/kv/AQ", { method: "PUT", body: Buffer.from(value).reverse() }, 204);
  }

  async function verifyReopen() {
    for (const [name, , , value] of fixtures) {
      const database = "/api/v1/databases/" + name;
      const registration = JSON.parse(await check(database));
      assert.equal(registration.id, registrations.get(name));
      assert.equal(registration.open, false);
      await check(database + "/open", { method: "POST" }, 204);
      assert.deepEqual(await check(database + "/kv/AA"), value);
      assert.deepEqual(await check(database + "/kv/AQ"), Buffer.from(value).reverse());
    }
  }
  compose(["restart", "fastdb"], 55000);
  waitHealthy();
  origin = serviceAddress();
  await verifyReopen();

  compose(["stop", "fastdb"], 55000);
  const [stopped] = JSON.parse(docker(["inspect", id]));
  assert.equal(stopped.State.ExitCode, 0, "the server must drain on SIGTERM");
  compose(["down"]);
  waitHealthy();
  origin = serviceAddress();
  const replacementID = compose(["ps", "--quiet", "fastdb"]);
  assert.notEqual(replacementID, id);
  const [replacement] = JSON.parse(docker(["inspect", replacementID]));
  assert.ok(replacement.Mounts.some((mount) => mount.Destination === "/data" && mount.Name === volume));
  await verifyReopen();
  console.log("PASS Compose trusted HTTPS, host-loopback Studio, authentication, readiness, graceful restart and volume reattachment");
} finally {
  try {
    if (configured) compose(["down", "--volumes", "--remove-orphans"], 55000);
  } finally {
    await rm(temporary, { recursive: true, force: true });
  }
}
