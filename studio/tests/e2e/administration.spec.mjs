import { expect, test } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { launchStudio } from "./server.mjs";

async function select(page, server, name, key = server.admin) {
  await page.goto(server.origin + "/studio/");
  await page.getByLabel("Bearer key").fill(key);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await page.getByRole("button", { name, exact: true }).click();
  await expect(page.getByText("Native handle", { exact: true })).toBeVisible();
}

function scoped(server, path, method = "GET", value, key = server.admin) {
  return fetch(server.origin + path, {
    method, headers: { Authorization: "Bearer " + key, "Content-Type": "application/octet-stream" }, body: value,
  });
}

test("backs up through Studio and restores into a new registration", async ({ page }) => {
  const server = await launchStudio();
  const database = "/api/v1/databases/private";
  try {
    expect((await scoped(server, database + "/kv/AA", "PUT", new Uint8Array([0, 255]))).status).toBe(204);
    await select(page, server, "private");
    await page.getByRole("button", { name: "Browse backups" }).click();
    await expect(page.getByText("No backups for this database.")).toBeVisible();
    await page.getByRole("button", { name: "Create backup", exact: true }).click();
    await page.getByRole("dialog", { name: "Create backup private" }).getByRole("button", { name: "Confirm backup" }).click();
    const job = page.getByRole("region", { name: "Maintenance job" });
    await expect(job.getByText("Succeeded", { exact: true })).toBeVisible();
    const catalog = await server.request("GET", database + "/backups");
    expect(catalog.backups).toHaveLength(1);
    const backup = catalog.backups[0];
    expect((await scoped(server, database + "/kv/AA", "PUT", new Uint8Array([5]))).status).toBe(204);
    const row = page.getByRole("row").filter({ hasText: backup.id });
    await row.getByRole("button", { name: "Restore", exact: true }).click();
    const restore = page.getByRole("dialog", { name: "Restore backup", exact: true });
    await restore.getByLabel("New database name").fill("private");
    await restore.getByRole("button", { name: "Confirm restore" }).click();
    await expect(restore).toBeHidden();
    await expect(job.getByText("conflict", { exact: true })).toBeVisible();
    await row.getByRole("button", { name: "Restore", exact: true }).click();
    await restore.getByLabel("New database name").fill("restored");
    await restore.getByRole("button", { name: "Confirm restore" }).click();
    await expect(restore).toBeHidden();
    await expect(job.getByText("Succeeded", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "restored", exact: true })).toBeVisible();
    const saved = await scoped(server, "/api/v1/databases/restored/kv/AA");
    expect([...new Uint8Array(await saved.arrayBuffer())]).toEqual([0, 255]);
    const original = await scoped(server, database + "/kv/AA");
    expect([...new Uint8Array(await original.arrayBuffer())]).toEqual([5]);
  } finally {
    await server.stop();
  }
});

test("streams bounded binary transfers and leaves no partial import on invalid input", async ({ page }) => {
  const server = await launchStudio();
  const database = "/api/v1/databases/private";
  try {
    expect((await scoped(server, database + "/kv/AA", "PUT", new Uint8Array([0, 255]))).status).toBe(204);
    expect((await scoped(server, database + "/kv/Yg", "PUT", new Uint8Array([5]))).status).toBe(204);
    await select(page, server, "private");
    const panel = page.getByRole("region", { name: "Raw data transfer" });
    await panel.getByRole("button", { name: "Export raw data" }).click();
    const exporter = page.getByRole("dialog", { name: "Export raw data" });
    await exporter.getByLabel("Key prefix (base64url)").fill("AA");
    const downloading = page.waitForEvent("download");
    await exporter.getByRole("button", { name: "Download export" }).click();
    const download = await downloading;
    const exportFile = await readFile(await download.path());
    const frames = exportFile.toString().trimEnd().split("\n").map((line) => JSON.parse(line));
    expect(frames[1]).toMatchObject({ type: "record", key: "AA", value: "AP8" });
    expect(frames[2]).toMatchObject({ type: "end", count: 1 });
    await expect(exporter).toBeHidden();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    const importer = page.getByRole("dialog", { name: "Import raw data" });
    async function upload(buffer) {
      await panel.getByRole("button", { name: "Import raw data" }).click();
      await importer.getByLabel("FastDB export file").setInputFiles({ name: "test.jsonl", mimeType: "application/x-ndjson", buffer });
      await importer.getByRole("button", { name: "Confirm import" }).click();
    }
    await upload(exportFile.subarray(0, exportFile.lastIndexOf(10, exportFile.length - 2) + 1));
    await expect(importer.getByRole("alert")).toBeVisible();
    expect((await scoped(server, "/api/v1/databases/showcase/kv/AA")).status).toBe(404);
    await importer.getByRole("button", { name: "Cancel" }).click();
    await upload(exportFile);
    await expect(panel.getByText("Imported 1 record.", { exact: true })).toBeVisible();
    const record = await scoped(server, "/api/v1/databases/showcase/kv/AA");
    expect([...new Uint8Array(await record.arrayBuffer())]).toEqual([0, 255]);
    expect((await scoped(server, "/api/v1/databases/showcase/kv/Yg")).status).toBe(404);
  } finally {
    await server.stop();
  }
});

test("edits registered named key permissions and rejects a stale draft", async ({ page }) => {
  const server = await launchStudio();
  const path = "/api/v1/databases/showcase";
  try {
    const reader = (await server.request("GET", "/api/v1/auth/keys")).keys.find((key) => key.name === "studio-reader");
    await select(page, server, "showcase", server.reader);
    await expect(page.getByRole("button", { name: "Edit permissions" })).toHaveCount(0);
    await select(page, server, "showcase");
    await page.getByRole("button", { name: "Edit permissions" }).click();
    const dialog = page.getByRole("dialog", { name: "Permissions for showcase" });
    const role = dialog.getByLabel("Permission for studio-reader");
    await expect(role).toHaveValue("read");
    await role.selectOption("write");
    const save = dialog.getByRole("button", { name: "Save grants" });
    await expect(save).toBeDisabled();
    await dialog.getByLabel("Confirm grant changes").check();
    await server.request("PUT", path + "/permissions", { grants: { [reader.id]: "admin" } });
    await save.click();
    await expect(dialog.getByRole("alert")).toContainText("changed");
    await expect(role).toHaveValue("write");
    await dialog.getByRole("button", { name: "Reload grants" }).click();
    await expect(role).toHaveValue("admin");
    await role.selectOption("write");
    await dialog.getByLabel("Confirm grant changes").check();
    await save.click();
    await expect(dialog.getByText("Permissions saved.")).toBeVisible();
    expect((await scoped(server, path + "/kv/AA", "PUT", new Uint8Array([1]), server.reader)).status).toBe(204);
    await role.selectOption("");
    await dialog.getByLabel("Confirm grant changes").check();
    await save.click();
    await expect(role).toHaveValue("");
    await expect(dialog.getByText("Permissions saved.")).toBeVisible();
    expect((await scoped(server, path + "/kv/AA", "GET", undefined, server.reader)).status).toBe(403);
  } finally {
    await server.stop();
  }
});

test("keeps administration usable at a 360-pixel viewport", async ({ page }) => {
  const server = await launchStudio();
  const path = "/api/v1/databases/showcase";
  const expectPageFits = () => expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  const expectDialogFits = (dialog) => expect.poll(() => dialog.evaluate((element) =>
    element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(1);
  try {
    await page.setViewportSize({ width: 360, height: 780 });
    const service = await server.request("POST", "/api/v1/auth/keys", { name: "w".repeat(63) });
    await server.request("PUT", path + "/permissions", { grants: { [service.id]: "read" } });
    const payload = new Uint8Array(1536 * 1024);
    for (const key of ["AA", "YQ"]) {
      expect((await scoped(server, path + "/kv/" + key, "PUT", payload)).status).toBe(204);
    }
    await select(page, server, "showcase");
    await expectPageFits();
    const create = page.getByRole("button", { name: "Create backup" });
    await create.click();
    const backup = page.getByRole("dialog", { name: "Create backup showcase" });
    await expectDialogFits(backup);
    await page.keyboard.press("Escape");
    await expect(create).toBeFocused();
    expect((await server.request("GET", path + "/backups")).backups).toHaveLength(0);
    await create.click();
    await backup.getByRole("button", { name: "Confirm backup" }).click();
    await expect(page.getByRole("region", { name: "Maintenance job" }).getByText("Succeeded")).toBeVisible();
    await page.getByRole("button", { name: "Restore", exact: true }).click();
    const restore = page.getByRole("dialog", { name: "Restore backup", exact: true });
    await expectDialogFits(restore);
    await restore.getByRole("button", { name: "Cancel" }).click();
    await expectPageFits();

    const exportButton = page.getByRole("button", { name: "Export raw data" });
    await exportButton.click();
    const exporter = page.getByRole("dialog", { name: "Export raw data" });
    const downloads = [];
    page.on("download", (download) => downloads.push(download));
    await exporter.getByRole("button", { name: "Download export" }).click();
    await expect(exporter.getByRole("alert")).toContainText("limit_exceeded");
    expect(downloads).toHaveLength(0);
    await expectDialogFits(exporter);
    await page.keyboard.press("Escape");
    await expect(exportButton).toBeFocused();

    await page.getByRole("button", { name: "Edit permissions" }).click();
    const permissions = page.getByRole("dialog", { name: "Permissions for showcase" });
    await expect(permissions.getByRole("region", { name: "Named key grants" })).toBeVisible();
    await expectDialogFits(permissions);
    await permissions.getByLabel(`Permission for ${service.name}`).selectOption("admin");
    await permissions.getByLabel("Confirm grant changes").check();
    await server.request("PUT", path + "/permissions", { grants: { [service.id]: "write" } });
    await permissions.getByRole("button", { name: "Save grants" }).click();
    await expect(permissions.getByRole("alert")).toContainText("changed");
    await expectDialogFits(permissions);
    await permissions.getByRole("button", { name: "Close", exact: true }).click();
    await expectPageFits();
  } finally {
    await server.stop();
  }
});
