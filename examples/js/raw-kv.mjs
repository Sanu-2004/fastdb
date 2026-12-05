import { randomBytes } from "node:crypto";

async function roundTrip() {
  let origin;
  try {
    origin = new URL(process.env.FASTDB_URL ?? "");
  } catch {
    throw new Error("FASTDB_URL is not a valid origin");
  }
  const loopback = ["127.0.0.1", "[::1]", "localhost"].includes(origin.hostname);
  if (!(origin.protocol === "https:" || (origin.protocol === "http:" && loopback)) ||
      origin.username || origin.password || origin.pathname !== "/" || origin.search || origin.hash) {
    throw new Error("FASTDB_URL must be an HTTPS origin or a loopback HTTP origin");
  }
  const database = process.env.FASTDB_DATABASE ?? "";
  if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(database)) {
    throw new Error("set FASTDB_DATABASE to an open database name");
  }
  const key = Buffer.from("js-" + randomBytes(12).toString("hex")).toString("base64url");
  const url = new URL("/api/v1/databases/" + database + "/kv/" + key, origin);
  const headers = new Headers();
  if (process.env.FASTDB_TOKEN) headers.set("Authorization", "Bearer " + process.env.FASTDB_TOKEN);
  const options = () => ({ headers: new Headers(headers), redirect: "error", signal: AbortSignal.timeout(10_000) });
  const value = Buffer.from([0, 255, 10]);
  const write = options();
  write.headers.set("Content-Type", "application/octet-stream");
  const put = await fetch(url, { ...write, method: "PUT", body: value });
  if (put.status !== 204) {
    await put.body?.cancel();
    throw new Error("PUT returned HTTP " + put.status);
  }
  const get = await fetch(url, options());
  if (get.status !== 200) {
    await get.body?.cancel();
    throw new Error("GET returned HTTP " + get.status);
  }
  const size = Number(get.headers.get("Content-Length"));
  if (size !== value.length) {
    await get.body?.cancel();
    throw new Error("GET returned an unexpected value length");
  }
  if (!Buffer.from(await get.arrayBuffer()).equals(value)) throw new Error("GET returned unexpected bytes");
}

try {
  await roundTrip();
  console.log("Verified binary round trip");
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
