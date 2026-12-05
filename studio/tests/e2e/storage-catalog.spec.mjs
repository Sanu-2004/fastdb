import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("shows real LSM files, persistent memory checkpoints and volatile mode", async ({ page }) => {
  const server = await launchStudio();
  const path = (name) => `/api/v1/databases/${name}`;
  const exact = new Intl.NumberFormat("en-US");
  const number = (value) => exact.format(BigInt(value));
  try {
    await server.request("PUT", path("private") + "/kv/YQ", new Uint8Array([0, 255]), "application/octet-stream");
    await server.request("POST", path("private") + "/flush");
    await server.request("PUT", path("private") + "/kv/Yw", new Uint8Array([2]), "application/octet-stream");
    await server.request("PUT", path("showcase") + "/kv/Yg", new Uint8Array([1]), "application/octet-stream");
    await server.request("POST", path("showcase") + "/checkpoints");
    await server.request("POST", "/api/v1/databases", { name: "volatile", mode: "memory" });

    const lsm = await server.request("GET", path("private") + "/storage");
    const table = lsm.files.find((file) => file.kind === "sstable");
    const active = lsm.files.find((file) => file.kind === "wal" && file.active);
    expect(table).toBeDefined();
    expect(active).toBeDefined();
    const persistent = await server.request("GET", path("showcase") + "/storage");
    const checkpoint = persistent.files.find((file) => file.kind === "checkpoint");
    expect(checkpoint).toBeDefined();

    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(server.admin);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    const catalog = page.getByRole("region", { name: "Storage catalog" });
    async function open(name) {
      await page.getByRole("button", { name, exact: true }).click();
      await catalog.getByRole("button", { name: "Browse storage files" }).click();
    }

    await open("private");
    const findRow = (file) => catalog.getByRole("row").filter({ has: page.getByRole("rowheader", {
      name: number(file.id), exact: true,
    }) });
    await expect(catalog.getByText(`Manifest generation ${number(lsm.generation)}`)).toBeVisible();
    await expect(findRow(table).getByRole("cell", { name: "SSTable", exact: true })).toBeVisible();
    await expect(findRow(table).getByRole("cell", { name: `L${table.level}`, exact: true })).toBeVisible();
    await expect(findRow(table).getByRole("cell", { name: number(table.bytes), exact: true })).toBeVisible();
    await expect(findRow(active).getByRole("cell", { name: "Active WAL", exact: true })).toBeVisible();

    await open("showcase");
    await expect(findRow(checkpoint).getByRole("cell", { name: "Checkpoint", exact: true })).toBeVisible();
    await page.getByRole("button", { name: "volatile", exact: true }).click();
    await expect(catalog.getByText("Disk storage is disabled for memory databases.")).toBeVisible();
    await expect(catalog.getByRole("button", { name: "Browse storage files" })).toHaveCount(0);
    await expect(catalog.getByRole("table")).toHaveCount(0);
  } finally {
    await server.stop();
  }
});

test("shows manifest keys, live counters, and actual compaction publications", async ({ page }) => {
  const server = await launchStudio();
  const db = "/api/v1/databases/inspect";
  const storage = db + "/storage";
  const put = (key) => server.request("PUT", db + "/kv/" + key, new Uint8Array([1]), "application/octet-stream");
  try {
    await server.request("POST", "/api/v1/databases", { name: "inspect", mode: "lsm",
      settings: { compaction_strategy: "size_tiered" } });
    await put("AA");
    await put("_w");
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(server.admin);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "inspect", exact: true }).click();
    const catalog = page.getByRole("region", { name: "Storage catalog" });
    await catalog.getByRole("button", { name: "Browse storage files" }).click();
    await expect(catalog.getByRole("region", { name: "Storage metrics" }).getByText("Active memtable bytes")).toBeVisible();
    await expect(catalog.getByText("Active WAL bytes", { exact: true })).toBeVisible();
    await catalog.getByRole("button", { name: "Live updates" }).click();

    await server.request("POST", db + "/flush");
    await server.request("DELETE", db + "/kv/_w");
    await server.request("POST", db + "/flush");
    const inputs = (await server.request("GET", storage)).files.map((file) => file.id);
    await server.request("POST", db + "/compact");
    const result = await server.request("GET", storage);
    const job = catalog.getByRole("region", { name: "Latest published compaction" });
    for (const id of inputs) await expect(job.getByRole("list", { name: "Input files" }).getByText(id, { exact: true })).toBeVisible();
    const output = result.files[0];
    await expect(job.getByRole("list", { name: "Output files" }).getByText(output.id, { exact: true })).toBeVisible();
    await catalog.getByRole("button", { name: `Inspect SSTable ${output.id}` }).click();
    const details = catalog.getByRole("region", { name: `SSTable ${output.id} details` });
    await expect(details.getByText("Minimum key", { exact: true })).toBeVisible();
    const native = await server.request("GET", `${storage}/${output.id}?generation=${result.generation}`);
    await expect(details.getByText(native.min_key, { exact: true })).toBeVisible();
    await expect(details.getByText(native.max_key, { exact: true })).toBeVisible();
    await expect(details.getByText("Tombstones", { exact: true })).toBeVisible();
  } finally {
    await server.stop();
  }
});
