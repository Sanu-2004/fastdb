const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";

export function canonicalBase64URL(value: unknown): value is string {
  if (typeof value !== "string" || !/^[A-Za-z0-9_-]*$/.test(value)) return false;
  const tail = alphabet.indexOf(value.at(-1) ?? "");
  switch (value.length % 4) {
    case 0: return true;
    case 2: return (tail & 15) === 0;
    case 3: return (tail & 3) === 0;
    default: return false;
  }
}

export function encodeBase64URL(bytes: Uint8Array): string {
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 8192) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + 8192));
  }
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

export function decodeHex(input: string): Uint8Array | undefined {
  const hex = input.replace(/\s/g, "");
  if (hex.length % 2 !== 0 || !/^[0-9a-f]*$/i.test(hex)) return undefined;
  const bytes = new Uint8Array(hex.length / 2);
  for (let index = 0; index < bytes.length; index++) {
    bytes[index] = Number.parseInt(hex.slice(index * 2, index * 2 + 2), 16);
  }
  return bytes;
}

export function hexPreview(value: string): string {
  // Slice on a base64 quartet boundary so long records have a bounded preview.
  const encoded = value.slice(0, 32).replaceAll("-", "+").replaceAll("_", "/");
  const preview = Array.from(atob(encoded), (byte) => byte.charCodeAt(0).toString(16).padStart(2, "0")).join(" ");
  return value.length > 32 ? preview + " …" : preview;
}

export type ValueFormat = "hex" | "base64" | "bytes" | "text" | "json";

const utf8 = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
const encoder = new TextEncoder();

function base64Bytes(value: string): Uint8Array {
  return Uint8Array.from(atob(value.replaceAll("-", "+").replaceAll("_", "/")), (byte) => byte.charCodeAt(0));
}

function validJSON(source: string): boolean {
  try {
    JSON.parse(source);
    return true;
  } catch {
    return false;
  }
}

export function formatValue(bytes: Uint8Array, format: ValueFormat): string | undefined {
  if (format === "base64") return encodeBase64URL(bytes);
  if (format === "hex") {
    let hex = "";
    for (const byte of bytes) hex += (hex ? " " : "") + byte.toString(16).padStart(2, "0");
    return hex;
  }
  if (format === "bytes") return bytes.join(" ");
  try {
    const text = utf8.decode(bytes);
    return format === "json" && !validJSON(text) ? undefined : text;
  } catch {
    return undefined;
  }
}

export function parseValue(value: string, format: ValueFormat): Uint8Array | undefined {
  if (format === "hex") return decodeHex(value);
  if (format === "base64") return canonicalBase64URL(value) ? base64Bytes(value) : undefined;
  if (format === "bytes") {
    const trimmed = value.trim();
    if (trimmed === "") return new Uint8Array();
    const fields = trimmed.split(/\s+/);
    if (!fields.every((field) => /^(0|[1-9][0-9]{0,2})$/.test(field) && Number(field) <= 255)) return undefined;
    return Uint8Array.from(fields, Number);
  }
  if (format === "json" && !validJSON(value)) return undefined;
  const bytes = encoder.encode(value);
  return utf8.decode(bytes) === value ? bytes : undefined;
}
