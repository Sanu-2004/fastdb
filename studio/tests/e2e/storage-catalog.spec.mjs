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
