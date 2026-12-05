"use strict";

const byId = (id) => document.getElementById(id);
const operations = byId("operations");
const media = byId("media");
const verbs = new Set(["get", "head", "post", "put", "patch", "delete"]);
const specURL = "/api/v1/openapi.json";
const previewLimit = 64 * 1024;
let bearer = "";
let spec;
let catalog = [];
let fields = [];
let active;
let selection = 0;

function resolve(part) {
  if (!part?.$ref) return part;
  return part.$ref.slice(2).split("/").reduce(
    (value, segment) => value[segment.replaceAll("~1", "/").replaceAll("~0", "~")], spec);
}

function requestOptions(method, secured = true) {
  const headers = new Headers();
  if (secured && bearer) headers.set("Authorization", "Bearer " + bearer);
  return { method, headers, credentials: "omit", redirect: "error", cache: "no-store",
    signal: AbortSignal.timeout(35_000) };
}

function populateOperations() {
  const filter = byId("filter").value.trim().toLowerCase();
  const selected = operations.value;
  const visible = catalog.filter(({ path, method, operation }) =>
    (method + " " + path + " " + operation.summary).toLowerCase().includes(filter));
  operations.replaceChildren(...visible.map(({ path, method, operation }) =>
    new Option(method.toUpperCase() + " " + path, operation.operationId)));
  if (visible.some(({ operation }) => operation.operationId === selected)) operations.value = selected;
  selectOperation();
}

function selectOperation() {
  selection++;
  active = catalog.find(({ operation }) => operation.operationId === operations.value);
  byId("request-form").hidden = !active;
  byId("summary").textContent = active?.operation.summary ?? "No matching operations";
  byId("description").textContent = active?.operation.description ?? "";
  byId("endpoint").textContent = active ? active.method.toUpperCase() + " " + active.path : "";
  byId("contract").textContent = active ? JSON.stringify(active.operation, null, 2) : "";
  byId("response-status").textContent = "";
  byId("response").textContent = "";
  const panel = byId("parameters");
  panel.replaceChildren();
  fields = [];
  if (!active) return;
  for (const parameter of active.parameters) {
    const wrapper = document.createElement("div");
    const label = document.createElement("label");
    const input = document.createElement("input");
    input.id = "param-" + parameter.in + "-" + parameter.name;
    input.required = parameter.required ?? false;
    input.autocomplete = "off";
    input.spellcheck = false;
    const details = resolve(parameter.schema);
    input.placeholder = details?.const ?? details?.default ?? "";
    label.htmlFor = input.id;
    label.textContent = parameter.name + " (" + parameter.in + ")";
    wrapper.append(label, input);
    panel.append(wrapper);
    fields.push({ parameter, input });
  }
  const content = active.operation.requestBody?.content ?? {};
  media.replaceChildren(...Object.keys(content).map((name) => new Option(name, name)));
  byId("payload").hidden = media.options.length === 0;
  byId("request-file").value = "";
  setBodyType();
}

function setBodyType() {
  const binary = media.value === "application/octet-stream";
  for (const id of ["file-label", "request-file"]) byId(id).hidden = !binary;
  for (const id of ["text-label", "request-body"]) byId(id).hidden = binary;
  const body = byId("request-body");
  const sample = active?.operation.requestBody?.content?.[media.value]?.example;
  body.value = sample === undefined ? "" : JSON.stringify(sample, null, 2);
  body.placeholder = media.value.includes("json") ? "Enter the request payload" : "";
  body.required = !binary && Boolean(active?.operation.requestBody?.required);
}

byId("access-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const status = byId("status");
  const load = event.submitter;
  load.disabled = true;
  selection++;
  bearer = byId("bearer").value.trim();
  byId("explorer").hidden = true;
  status.textContent = "Loading the API contract…";
  try {
    const response = await fetch(specURL, requestOptions("GET"));
    if (!response.ok) throw new Error("Contract request returned HTTP " + response.status + ".");
    spec = await response.json();
    catalog = Object.entries(spec.paths).flatMap(([path, item]) =>
      Object.entries(item).filter(([method]) => verbs.has(method)).map(([method, operation]) => ({
        path, method, operation, parameters: [...(item.parameters ?? []), ...(operation.parameters ?? [])].map(resolve),
      })));
    populateOperations();
    byId("explorer").hidden = false;
    status.textContent = catalog.length + " operations loaded.";
  } catch (error) {
    status.textContent = error.message;
  } finally {
    load.disabled = false;
  }
});

function buildRequest() {
  const query = new URLSearchParams();
  let path = active.path;
  const options = requestOptions(active.method.toUpperCase(), active.operation.security?.length !== 0);
  for (const { parameter, input } of fields) {
    const value = input.value;
    if (!value && !parameter.required) continue;
    if (parameter.in === "path") {
      if (value === "." || value === "..") throw new Error("Invalid path parameter.");
      path = path.replace("{" + parameter.name + "}", encodeURIComponent(value));
    } else if (parameter.in === "query") {
      query.set(parameter.name, value);
    } else if (parameter.in === "header") {
      options.headers.set(parameter.name, value);
    }
  }
  const url = new URL(path, location.origin);
  if (url.origin !== location.origin) throw new Error("The API explorer only sends same-origin requests.");
  url.search = query.toString();
  if (media.value) {
    options.headers.set("Content-Type", media.value);
    options.body = media.value === "application/octet-stream"
      ? byId("request-file").files[0] ?? new Uint8Array()
      : byId("request-body").value;
  }
  return [url, options];
}

async function preview(response) {
  if (!response.body) return "";
  const reader = response.body.getReader();
  const binary = response.headers.get("Content-Type")?.startsWith("application/octet-stream");
  const decoder = new TextDecoder();
  let output = "";
  let received = 0;
  while (true) {
    const { value, done } = await reader.read();
    if (done) return output + (binary ? "" : decoder.decode());
    const part = value.subarray(0, previewLimit - received);
    output += binary
      ? Array.from(part, (byte) => byte.toString(16).padStart(2, "0") + " ").join("")
      : decoder.decode(part, { stream: true });
    received += part.length;
    if (received === previewLimit) {
      await reader.cancel();
      return output + "\nPreview limited to 64 KiB.";
    }
  }
}

byId("request-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (!active) return;
  const status = byId("response-status");
  const output = byId("response");
  const send = byId("send");
  const selected = selection;
  send.disabled = true;
  status.textContent = "Sending request…";
  output.textContent = "";
  try {
    const response = await fetch(...buildRequest());
    const headers = ["ETag", "Location", "Content-Type", "Retry-After"].flatMap((name) => {
      const value = response.headers.get(name);
      return value ? [name + ": " + value] : [];
    });
    const body = await preview(response);
    if (selected === selection) {
      output.textContent = [...headers, body].filter(Boolean).join("\n");
      status.textContent = "HTTP " + response.status;
    }
  } catch (error) {
    if (selected === selection) status.textContent = error.message;
  } finally {
    send.disabled = false;
  }
});

byId("filter").addEventListener("input", populateOperations);
operations.addEventListener("change", selectOperation);
media.addEventListener("change", setBodyType);
byId("access-form").requestSubmit(byId("access-form").querySelector("button"));
