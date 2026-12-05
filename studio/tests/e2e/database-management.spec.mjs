import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

async function connect(page, fastdb, bearer) {
  await page.goto(fastdb.origin + "/studio/");
  await page.getByLabel("Bearer key").fill(bearer);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByRole("rowheader", { name: "showcase", exact: true })).toBeVisible();
}

test("creates each storage profile using the wizard and applies explicit limits", async ({ page }) => {
  const fastdb = await launchStudio();
  try {
    await page.setViewportSize({ width: 360, height: 800 });
    await connect(page, fastdb, fastdb.admin);
    for (const [mode, profile, bytes] of [
      ["memory", "cache", "67108864"],
      ["memory_persistent", "balanced", "67108864"],
      ["lsm", "read_optimized", "100663296"],
      ["memory_persistent", "write_optimized", "134217728"],
      ["lsm", "durable", "67108864"],
      ["lsm", "low_memory", "16777216"],
    ]) {
      await page.getByRole("button", { name: "New database" }).click();
      const wizard = page.getByRole("dialog", { name: "Create database" });
      const name = profile.replaceAll("_", "-");
      await wizard.getByLabel("Database name").fill(name);
      await wizard.getByLabel("Storage mode").selectOption(mode);
      await wizard.getByLabel("Storage profile").selectOption(profile);
      if (mode === "memory") {
        await expect(wizard.getByLabel("Storage profile").locator("option")).toHaveCount(1);
      }
      await wizard.getByRole("button", { name: "Next: settings" }).click();
      if (profile === "read_optimized") {
        await wizard.getByLabel("Memory budget (bytes)").fill(bytes);
        await wizard.getByLabel("Block cache (bytes)").fill("2097152");
        await wizard.getByLabel("WAL durability").selectOption("sync");
        await wizard.getByLabel("Automatic compaction").selectOption("disabled");
      }
      if (mode === "memory") {
        await expect(wizard.getByLabel("WAL durability")).toHaveCount(0);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      await wizard.getByRole("button", { name: "Create database" }).click();
      await expect(wizard).toHaveCount(0);
      await expect(page.getByRole("rowheader", { name, exact: true })).toBeVisible();
      const stored = await fastdb.request("GET", "/api/v1/databases/" + name);
      expect(stored.mode).toBe(mode);
      expect(stored.settings.max_memory_bytes).toBe(bytes);
      if (profile === "read_optimized") {
        expect(stored.settings.block_cache_bytes).toBe("2097152");
        expect(stored.settings.automatic_compaction).toBe(false);
        expect(stored.settings.durability).toBe("sync");
      }
    }

    await page.getByRole("button", { name: "New database" }).click();
    const wizard = page.getByRole("dialog", { name: "Create database" });
    await wizard.getByLabel("Database name").fill("showcase");
    await wizard.getByRole("button", { name: "Next: settings" }).click();
    await wizard.getByRole("button", { name: "Create database" }).click();
    await expect(wizard.getByRole("alert")).toHaveText("A database with this name already exists.");
    await wizard.getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("button", { name: "New database" })).toBeFocused();
  } finally {
    await fastdb.stop();
  }
});

test("manages configuration and lifecycle with confirmations and scoped access", async ({ page }) => {
  const fastdb = await launchStudio();
  const path = "/api/v1/databases/showcase";
  try {
    await connect(page, fastdb, fastdb.reader);
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    const config = page.getByRole("region", { name: "Configuration" });
    await expect(config.getByText("Memory budget", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Close database" })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "New database" })).toHaveCount(0);

    await connect(page, fastdb, fastdb.admin);
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    await expect(config.getByLabel("Operation metrics")).toBeDisabled();
    await fastdb.request("PUT", path + "/kv/YQ", new Uint8Array([128, 0]), "application/octet-stream");
    await page.getByRole("button", { name: "Close database" }).click();
    const close = page.getByRole("dialog", { name: "Close showcase" });
    await close.getByRole("button", { name: "Cancel" }).click();
    expect((await fastdb.request("GET", path)).open).toBe(true);
    await page.getByRole("button", { name: "Close database" }).click();
    await close.getByRole("button", { name: "Confirm close" }).click();
    await expect(page.getByRole("button", { name: "Open database" })).toBeVisible();
    await config.getByLabel("Operation metrics").check();
    await config.getByRole("button", { name: "Save configuration" }).click();
    await expect(config.getByText("Configuration saved.")).toBeVisible();
    const saved = await fastdb.request("GET", path);
    expect(saved.open).toBe(false);
    expect(saved.operation_metrics).toBe(true);

    await page.getByRole("button", { name: "Open database" }).click();
    await page.getByRole("dialog", { name: "Open showcase" }).getByRole("button", { name: "Confirm open" }).click();
    await expect(page.getByRole("button", { name: "Close database" })).toBeVisible();
    await expect(page.getByRole("region", { name: "showcase overview" }).getByText("Memtable records")).toBeVisible();
    expect((await fastdb.request("GET", path + "/stats")).record_count).toBe("1");

    await page.getByRole("button", { name: "Delete database" }).click();
    const deletion = page.getByRole("dialog", { name: "Delete showcase" });
    const confirm = deletion.getByRole("button", { name: "Permanently delete" });
    await deletion.getByLabel("Type showcase to confirm").fill("private");
    await expect(confirm).toBeDisabled();
    await deletion.getByLabel("Type showcase to confirm").fill("showcase");
    await confirm.click();
    await expect(page.getByRole("rowheader", { name: "showcase", exact: true })).toHaveCount(0);
    await expect(page.getByRole("rowheader", { name: "private", exact: true })).toBeVisible();
    await expect(fastdb.request("GET", path)).rejects.toThrow("HTTP 404");
  } finally {
    await fastdb.stop();
  }
});
