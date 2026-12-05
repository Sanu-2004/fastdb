import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("browses scoped binary keys with prefix filtering and a real continuation", async ({ page }) => {
  const fastdb = await launchStudio();
  const raw = "/api/v1/databases/showcase/kv/";
  try {
    for (let index = 0; index < 11; index += 1) {
      const key = Buffer.from([0x61, 0, index]).toString("base64url");
      await fastdb.request("PUT", raw + key, new Uint8Array([0, 255, 10]), "application/octet-stream");
    }
    await fastdb.request("PUT", raw + "Yg", new Uint8Array([]), "application/octet-stream");
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(fastdb.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(fastdb.reader);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    await expect(page.getByRole("rowheader", { name: "private", exact: true })).toHaveCount(0);

    const explorer = page.getByRole("region", { name: "Key-value explorer" });
    await explorer.getByRole("button", { name: "Browse keys" }).click();
    await explorer.getByLabel("Prefix encoding").selectOption("hex");
    const prefix = explorer.getByLabel("Key prefix");
    await prefix.fill("6");
    await explorer.getByRole("button", { name: "Search keys" }).click();
    await expect(explorer.getByRole("alert")).toHaveText("Enter complete hexadecimal byte pairs.");
    await prefix.fill("61 00");
    await explorer.getByLabel("Page size").selectOption("10");
    await explorer.getByRole("button", { name: "Search keys" }).click();

    await expect(explorer.getByRole("rowheader", { name: "61 00 00", exact: true })).toBeVisible();
    await expect(explorer.getByRole("row").filter({ has: page.getByRole("rowheader", { name: "61 00 09", exact: true }) })).toContainText("00 ff 0a");
    await expect(explorer.getByRole("rowheader", { name: "61 00 0a", exact: true })).toHaveCount(0);
    await expect(explorer.getByRole("rowheader", { name: "62", exact: true })).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);

    await explorer.getByRole("button", { name: "Next page" }).click();
    await expect(explorer.getByRole("rowheader", { name: "61 00 0a", exact: true })).toBeVisible();
    await expect(explorer.getByRole("rowheader", { name: "61 00 09", exact: true })).toHaveCount(0);
    await expect(explorer.getByRole("button", { name: "Next page" })).toBeDisabled();
    await explorer.getByRole("button", { name: "First page" }).click();
    await expect(explorer.getByRole("rowheader", { name: "61 00 00", exact: true })).toBeVisible();

    await explorer.getByLabel("Prefix encoding").selectOption("text");
    await prefix.fill("b");
    await explorer.getByRole("button", { name: "Search keys" }).click();
    await expect(explorer.getByRole("row").filter({ has: page.getByRole("rowheader", { name: "62", exact: true }) })).toContainText("Empty");
    await expect(explorer.getByRole("rowheader", { name: "61 00 00", exact: true })).toHaveCount(0);
    await page.getByRole("button", { name: "Disconnect" }).click();
    await expect(explorer).toHaveCount(0);
  } finally {
    await fastdb.stop();
  }
});
