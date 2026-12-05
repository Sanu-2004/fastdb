import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";

const WebSocketClient = globalThis.WebSocket ?? createRequire(import.meta.url)("ws");
const dir = await mkdtemp(join(tmpdir(), "fastdb-docs-"));
const profile = join(dir, "chrome");
const secret = randomBytes(32);
const token = secret.toString("base64url");
const server = spawn("fastdb-server", ["-data-root", dir, "-listen", "127.0.0.1:0"], {
  env: { ...process.env, FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256: createHash("sha256").update(secret).digest("hex") },
  stdio: ["ignore", "ignore", "pipe"],
});
let browser;
let socket;

function start(child) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("FastDB did not start")), 10_000);
    const lines = createInterface({ input: child.stderr });
    lines.once("line", (line) => {
      clearTimeout(timer);
      try {
        const record = JSON.parse(line);
        if (!record.address) throw new Error("FastDB startup failed");
        resolve("http://" + record.address);
      } catch (error) {
        reject(error);
      }
    });
    child.once("error", reject);
  });
}

async function waitFor(work, label) {
  const limit = Date.now() + 10_000;
  while (Date.now() < limit) {
    const result = await work();
    if (result) return result;
    await delay(35);
  }
  throw new Error("Timed out waiting for " + label);
}

async function stop(child) {
  if (!child || child.exitCode != null || child.signalCode != null) return;
  const exited = new Promise((resolve) => child.once("exit", resolve));
  child.kill();
  await Promise.race([exited, delay(5000)]);
  if (child.exitCode == null && child.signalCode == null) child.kill("SIGKILL");
}

try {
  const base = await start(server);
  browser = spawn(process.env.CHROME_BIN ?? "chromium", [
    "--headless", "--no-sandbox", "--disable-dev-shm-usage", "--disable-gpu", "--disable-background-networking",
    "--remote-debugging-port=0", "--user-data-dir=" + profile, "about:blank",
  ], { stdio: "ignore" });
  const port = await waitFor(async () => {
    if (browser.exitCode != null) throw new Error("Chromium could not start");
    try {
      return (await readFile(join(profile, "DevToolsActivePort"), "utf8")).split("\n")[0];
    } catch (error) {
      if (error.code === "ENOENT") return null;
      throw error;
    }
  }, "Chromium debugging port");
  const pages = await fetch("http://127.0.0.1:" + port + "/json/list").then((response) => response.json());
  socket = new WebSocketClient(pages.find((page) => page.type === "page").webSocketDebuggerUrl);
  await Promise.race([
    new Promise((resolve, reject) => {
      socket.addEventListener("open", resolve, { once: true });
      socket.addEventListener("error", reject, { once: true });
    }),
    delay(10_000).then(() => { throw new Error("Could not connect to Chromium"); }),
  ]);
  let sequence = 0;
  const pending = new Map();
  socket.addEventListener("message", ({ data }) => {
    const message = JSON.parse(data);
    pending.get(message.id)?.(message);
  });
  function call(method, params) {
    return new Promise((resolve, reject) => {
      const id = ++sequence;
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error("Chromium command timed out: " + method));
      }, 10_000);
      pending.set(id, (message) => {
        clearTimeout(timer);
        pending.delete(id);
        if (message.error) reject(new Error("Chromium rejected " + method));
        else resolve(message.result);
      });
      socket.send(JSON.stringify({ id, method, params }));
    });
  }
  async function js(expression) {
    const result = await call("Runtime.evaluate", { expression, returnByValue: true });
    if (result.exceptionDetails) throw new Error("Documentation browser script failed");
    return result.result.value;
  }
  await call("Page.navigate", { url: base + "/docs" });
  await waitFor(() => js("document.querySelector('#status')?.textContent.includes('HTTP 401')"), "unauthorized contract response");
  await js("document.querySelector('#bearer').value = " + JSON.stringify(token) +
    "; document.querySelector('#access-form button').click(); true");
  await waitFor(() => js("document.querySelector('#explorer')?.hidden === false"), "authenticated contract");
  assert.equal(await js("localStorage.length + sessionStorage.length"), 0);

  async function send(operation, inputs, status, file = false) {
    const script = [
      "const picker = document.querySelector('#operations');",
      "picker.value = " + JSON.stringify(operation) + ";",
      "picker.dispatchEvent(new Event('change'));",
      ...Object.entries(inputs).map(([id, value]) =>
        "document.getElementById(" + JSON.stringify(id) + ").value = " + JSON.stringify(value) + ";"),
    ];
    if (file) script.push(
      "const transfer = new DataTransfer();",
      "transfer.items.add(new File([new Uint8Array([0, 255, 10])], 'sample.bin'));",
      "document.querySelector('#request-file').files = transfer.files;",
    );
    script.push("document.querySelector('#send').click();");
    await js("(() => {" + script.join("\n") + " return true; })()");
    await waitFor(() => js("!document.querySelector('#send').disabled && document.querySelector('#response-status').textContent === " +
      JSON.stringify("HTTP " + status)), "response for " + operation);
    return js("document.querySelector('#response').textContent");
  }

  await send("createDatabase", { "request-body": '{"name":"browser","mode":"lsm"}' }, 201);
  const key = { "param-path-db": "browser", "param-path-key": "AA" };
  await send("putRawValue", key, 204, true);
  const output = await send("getRawValue", key, 200);
  assert.match(output, /ETag: "[1-9][0-9]*"/);
  assert.match(output, /00 ff 0a/);
  await js("const filter = document.querySelector('#filter'); filter.value = 'restore a backup'; filter.dispatchEvent(new Event('input'));");
  assert.equal(await js("document.querySelector('#operations').options.length"), 1);
  await call("Page.reload", {});
  await waitFor(() => js("document.querySelector('#status')?.textContent.includes('HTTP 401')"), "cleared credential after reload");
  console.log("PASS authenticated Chromium explorer loads, creates a database, uploads and reads binary data, and clears the key on reload");
} finally {
  socket?.close();
  await stop(browser);
  await stop(server);
  await rm(dir, { recursive: true, force: true });
}
