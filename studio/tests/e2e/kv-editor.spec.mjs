import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

const raw = "/api/v1/databases/showcase/kv/";

async function browse(page, server, bearer) {
  await page.goto(server.origin + "/studio/");
  await page.getByLabel("Bearer key").fill(bearer);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await page.getByRole("button", { name: "showcase", exact: true }).click();
  const explorer = page.getByRole("region", { name: "Key-value explorer" });
  await explorer.getByRole("button", { name: "Browse keys" }).click();
  return explorer;
}

async function read(server, key) {
  const response = await fetch(server.origin + raw + key, { headers: { Authorization: "Bearer " + server.admin } });
  return { response, bytes: Buffer.from(await response.arrayBuffer()) };
}

test("inspects full binary values and makes reversible, revision-guarded edits", async ({ page }) => {
  const server = await launchStudio();
  try {
    const key = "YQ";
    const original = Uint8Array.from({ length: 80 }, (_, index) => index === 0 ? 255 : index);
    await server.request("PUT", raw + key, original, "application/octet-stream");
    const reader = await browse(page, server, server.reader);
    await reader.getByRole("button", { name: "Inspect value" }).click();
    const editor = page.getByRole("dialog", { name: "Key value" });
    await expect(editor.getByLabel("Value", { exact: true })).toHaveValue(Buffer.from(original).toString("hex").match(/../g).join(" "));
    await expect(editor.getByRole("button", { name: "Save value" })).toHaveCount(0);
    await editor.getByRole("button", { name: "Close" }).click();

    const writer = await browse(page, server, server.admin);
    await writer.getByRole("button", { name: "Inspect value" }).click();
    const format = editor.getByLabel("Value format");
    const value = editor.getByLabel("Value", { exact: true });
    await format.selectOption("base64");
    await expect(value).toHaveValue(Buffer.from(original).toString("base64url"));
    await format.selectOption("text");
    await expect(editor.getByRole("alert")).toContainText("cannot be represented");
    await expect(format).toHaveValue("base64");

    await value.fill(Buffer.from(' { "n": 9007199254740993 }\r\n').toString("base64url"));
    await format.selectOption("json");
    await expect(value).toHaveValue(' { "n": 9007199254740993 }\n');
    await editor.getByRole("button", { name: "Save value" }).click();
    await expect(editor).toHaveCount(0);
    expect((await read(server, key)).bytes.toString()).toBe(' { "n": 9007199254740993 }\r\n');

    await writer.getByRole("button", { name: "Inspect value" }).click();
    await expect(value).not.toHaveValue("");
    await value.fill("01");
    await server.request("PUT", raw + key, new Uint8Array([7]), "application/octet-stream");
    await editor.getByRole("button", { name: "Save value" }).click();
    await expect(editor.getByRole("alert")).toContainText("changed since you opened it");
    await expect(value).toHaveValue("01");
    expect((await read(server, key)).bytes).toEqual(Buffer.from([7]));
    await editor.getByRole("button", { name: "Reload value" }).click();
    await expect(value).toHaveValue("07");
    await editor.getByRole("button", { name: "Delete key" }).click();
    await server.request("PUT", raw + key, new Uint8Array([8]), "application/octet-stream");
    await editor.getByRole("button", { name: "Confirm delete" }).click();
    await expect(editor.getByRole("alert")).toContainText("changed since you opened it");
    expect((await read(server, key)).bytes).toEqual(Buffer.from([8]));
    await editor.getByRole("button", { name: "Reload value" }).click();
    await expect(value).toHaveValue("08");
    await editor.getByRole("button", { name: "Delete key" }).click();
    await editor.getByRole("button", { name: "Confirm delete" }).click();
    await expect(writer.getByText("No keys match this prefix.")).toBeVisible();
    expect((await read(server, key)).response.status).toBe(404);
  } finally {
    await server.stop();
  }
});

test("creates only absent keys, exposes expiration, and expires a guarded replacement", async ({ page }) => {
  const server = await launchStudio();
  try {
    const explorer = await browse(page, server, server.admin);
    const create = explorer.getByRole("button", { name: "New key" });
    const form = page.getByRole("dialog", { name: "New key" });
    await create.click();
    await form.getByLabel("Key (hex)").fill("00 ff");
    await form.getByLabel("Value", { exact: true }).fill("ab 00");
    await form.getByLabel("TTL (milliseconds)").fill("60000");
    await form.getByRole("button", { name: "Create key" }).click();
    await expect(form).toHaveCount(0);
    const current = await read(server, "AP8");
    expect(current.bytes).toEqual(Buffer.from([171, 0]));
    expect(Number(current.response.headers.get("FastDB-Expires-At-Ms"))).toBeGreaterThan(Date.now());

    await create.click();
    await form.getByLabel("Key (hex)").fill("00 ff");
    await form.getByRole("button", { name: "Create key" }).click();
    await expect(form.getByRole("alert")).toContainText("already exists");
    await form.getByRole("button", { name: "Close" }).click();
    await explorer.getByRole("button", { name: "Inspect value" }).click();
    const editor = page.getByRole("dialog", { name: "Key value" });
    await expect(editor.getByText("Expires at", { exact: true })).toBeVisible();
    await expect(editor.getByRole("button", { name: "Save value" })).toBeDisabled();
    await editor.getByLabel("Expiration").selectOption("duration");
    await editor.getByLabel("TTL (milliseconds)").fill("1200");
    await editor.getByRole("button", { name: "Save value" }).click();
    await expect(editor).toHaveCount(0);
    await expect.poll(async () => (await read(server, "AP8")).response.status).toBe(404);
  } finally {
    await server.stop();
  }
});
