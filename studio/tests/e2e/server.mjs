import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";

const dist = fileURLToPath(new URL("../../dist", import.meta.url));

async function startProcess(root, digest) {
  const child = spawn(process.env.FASTDB_SERVER || "fastdb-server", [
    "-data-root", root, "-listen", "127.0.0.1:0", "-studio-dir", dist,
  ], {
    env: { ...process.env, FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256: digest },
    stdio: ["ignore", "ignore", "pipe"],
    windowsHide: true,
  });
  const closed = new Promise((resolve) => child.once("close", (code, signal) => resolve({ code, signal })));
  const lines = createInterface({ input: child.stderr });
  let diagnostics = "";
  lines.on("line", (line) => { diagnostics = (diagnostics + line + "\n").slice(-3000); });
  async function stop(graceful = false) {
    if (child.pid && child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    const timer = setTimeout(() => child.kill("SIGKILL"), 5000);
    try {
      const exit = await closed;
      if (graceful && (exit.code !== 0 || exit.signal)) {
        throw new Error("FastDB did not shut down cleanly: " + diagnostics);
      }
    } finally {
      clearTimeout(timer);
    }
  }

  try {
    const origin = await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error("FastDB did not report its address")), 10000);
      lines.once("line", (line) => {
        clearTimeout(timer);
        try {
          const address = JSON.parse(line).address;
          if (!address) throw new Error("FastDB did not start: " + diagnostics);
          resolve("http://" + address);
        } catch (error) {
          reject(error);
        }
      });
      child.once("error", (error) => { clearTimeout(timer); reject(error); });
      child.once("exit", () => { clearTimeout(timer); reject(new Error("FastDB exited: " + diagnostics)); });
    });

    return { origin, stop };
  } catch (error) {
    await stop();
    throw error;
  }
}

export async function launchStudio() {
  const root = await mkdtemp(join(tmpdir(), "fastdb-studio-"));
  const secret = randomBytes(32);
  const admin = secret.toString("base64url");
  const digest = createHash("sha256").update(secret).digest("hex");
  let running;

  async function stop() {
    try {
      await running?.stop();
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  }

  async function request(method, path, value, media = "application/json") {
    const headers = new Headers({ Authorization: "Bearer " + admin });
    if (value !== undefined) headers.set("Content-Type", media);
    const body = media === "application/json" && value !== undefined ? JSON.stringify(value) : value;
    const response = await fetch(running.origin + path, { method, headers, body, signal: AbortSignal.timeout(5000) });
    if (!response.ok) throw new Error(method + " " + path + " returned HTTP " + response.status);
    return response.status === 204 ? undefined : response.json();
  }

  try {
    running = await startProcess(root, digest);
    await request("POST", "/api/v1/databases", { name: "showcase", mode: "memory_persistent" });
    await request("POST", "/api/v1/databases", { name: "private", mode: "lsm" });
    const reader = await request("POST", "/api/v1/auth/keys", { name: "studio-reader" });
    await request("PUT", "/api/v1/databases/showcase/permissions", { grants: { [reader.id]: "read" } });
    return {
      get origin() { return running.origin; },
      admin, reader: reader.key, request, stop,
      async restart() {
        await running.stop(true);
        running = await startProcess(root, digest);
      },
    };
  } catch (error) {
    await stop();
    throw error;
  }
}
