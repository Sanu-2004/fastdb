import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("shows live scoped database stats through refresh, close and reopen", async ({ page }) => {
  const fastdb = await launchStudio();
  const database = "/api/v1/databases/showcase";
  const value = new Uint8Array([0, 255]);
  try {
    await fastdb.request("PUT", database + "/kv/YQ", value, "application/octet-stream");
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(fastdb.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(fastdb.reader);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    await expect(page.getByRole("rowheader", { name: "private", exact: true })).toHaveCount(0);

    const dashboard = page.getByRole("region", { name: "showcase overview" });
    const stat = (label) => dashboard.locator("dl > div").filter({ has: page.getByText(label, { exact: true }) }).locator("dd");
    await expect(stat("Revision")).toHaveText("1");
    await expect(stat("Memtable records")).toHaveText("1");
    await expect(stat("Engine memory")).toHaveText(/^[1-9].* B$/);
    await expect(stat("Open iterators")).toHaveText("0");
    await expect(stat("Iterator memory")).toHaveText("0 B");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);

    await fastdb.request("PUT", database + "/kv/Yg", value, "application/octet-stream");
    const refresh = dashboard.getByRole("button", { name: "Refresh stats" });
    await refresh.click();
    await expect(stat("Revision")).toHaveText("2");
    await expect(stat("Memtable records")).toHaveText("2");

    await fastdb.request("POST", database + "/close");
    await refresh.click();
    await expect(dashboard.getByText("This database is closed.")).toBeVisible();
    await expect(stat("Revision")).toHaveCount(0);

    await fastdb.request("POST", database + "/open");
    await refresh.click();
    await expect(stat("Memtable records")).toHaveText("2");

    await page.getByRole("button", { name: "Disconnect" }).click();
    await expect(dashboard).toHaveCount(0);
  } finally {
    await fastdb.stop();
  }
});
