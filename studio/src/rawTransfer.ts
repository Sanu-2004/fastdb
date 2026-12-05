import { canonicalBase64URL } from "./binary.ts";

export const maxRawTransferBytes = 4 * 1024 * 1024;
export const rawTransferMedia = "application/x-ndjson";

// Stage a bounded response while reading it incrementally. A partial stream
// must never be offered as a usable import file.
export async function readRawExport(body: ReadableStream<Uint8Array>, progress: (bytes: number) => void) {
  const bytes = new Uint8Array(maxRawTransferBytes);
  const reader = body.getReader();
  let size = 0;
  let done = false;
  try {
    for (;;) {
      const next = await reader.read();
      if (next.done) { done = true; break; }
      if (next.value.length > bytes.length - size) throw new Error("The export exceeds the 4 MiB transfer limit.");
      bytes.set(next.value, size);
      size += next.value.length;
      progress(size);
    }
  } finally {
    if (!done) await reader.cancel().catch(() => {});
    reader.releaseLock();
  }

  const contents = bytes.subarray(0, size);
  const decoder = new TextDecoder("utf-8", { fatal: true });
  let count = 0;
  let recordsFrom = 0;
  let digestFrom = 0;
  let digest = "";
  for (let start = 0; start < size;) {
    const end = contents.indexOf(10, start);
    if (end < 0) break;
    const frame = JSON.parse(decoder.decode(contents.subarray(start, end)));
    if (start === 0) {
      if (frame?.type !== "header" || frame.format !== "fastdb-raw-jsonl-v1" ||
          typeof frame.revision !== "string" || !/^(0|[1-9][0-9]{0,19})$/.test(frame.revision)) {
        throw new Error("FastDB returned an invalid export header.");
      }
      recordsFrom = end + 1;
    } else if (frame?.type === "record") {
      if (++count > 4096 || !frame.key || !canonicalBase64URL(frame.key) || !canonicalBase64URL(frame.value)) {
        throw new Error("FastDB returned invalid export records.");
      }
    } else if (frame?.type === "end" && end + 1 === size && frame.count === count &&
        typeof frame.sha256 === "string" && /^[a-f0-9]{64}$/.test(frame.sha256)) {
      digest = frame.sha256;
      digestFrom = start;
    } else if (frame?.type === "error") {
      const code = typeof frame.code === "string" && /^[a-z0-9_]+$/.test(frame.code) ? frame.code : "server_error";
      throw new Error(`FastDB ended the export with ${code}.`);
    } else {
      throw new Error("FastDB returned an invalid export frame.");
    }
    start = end + 1;
  }
  if (!digest) throw new Error("The export ended without a complete terminal frame.");
  if (!globalThis.crypto?.subtle) throw new Error("Open Studio over HTTPS or loopback to verify export files.");
  const hashed = await crypto.subtle.digest("SHA-256", bytes.subarray(recordsFrom, digestFrom));
  const actual = Array.from(new Uint8Array(hashed), (value) => value.toString(16).padStart(2, "0")).join("");
  if (actual !== digest) throw new Error("The export checksum does not match.");
  return { file: new Blob([contents], { type: rawTransferMedia }), count };
}
