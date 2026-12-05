import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("browses scoped collections and bounded document pages", async ({ page }) => {
  const server = await launchStudio();
  try {
    const path = "/api/v1/databases/showcase/collections";
    await server.request("POST", path, { name: "empty" });
    await server.request("POST", path, { name: "products" });
    for (let index = 0; index < 26; index++) {
      await server.request("POST", path + "/products/documents", {
        _id: "item-" + String(index).padStart(2, "0"),
        details: { amount: index, available: true },
      });
    }
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(server.reader);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await page.getByRole("button", { name: "showcase", exact: true }).click();
    await expect(page.getByRole("rowheader", { name: "private", exact: true })).toHaveCount(0);
    const collections = page.getByRole("region", { name: "Collection explorer" });
    await collections.getByRole("button", { name: "Browse collections" }).click();
    await collections.getByRole("button", { name: "empty", exact: true }).click();
    await expect(collections.getByText("No documents in this collection.")).toBeVisible();
    await collections.getByRole("button", { name: "Back to collections" }).click();
    await collections.getByRole("button", { name: "products", exact: true }).click();

    await expect(collections.getByRole("rowheader", { name: "item-00", exact: true })).toBeVisible();
    await expect(collections.getByRole("rowheader", { name: "item-24", exact: true })).toBeVisible();
    await expect(collections.getByRole("rowheader", { name: "item-25", exact: true })).toHaveCount(0);
    await collections.getByRole("button", { name: "Next page" }).click();
    const last = collections.getByRole("rowheader", { name: "item-25", exact: true });
    await expect(last).toBeVisible();
    await expect(collections.getByRole("row").filter({ has: page.getByRole("rowheader", { name: "item-25", exact: true }) })
      .getByRole("cell").first()).toHaveText(/^[1-9][0-9]*$/);
    await expect(collections.getByRole("rowheader", { name: "item-24", exact: true })).toHaveCount(0);
    await expect(collections.getByRole("button", { name: "Next page" })).toBeDisabled();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);

    await page.getByRole("button", { name: "Disconnect" }).click();
    await expect(collections).toHaveCount(0);
  } finally {
    await server.stop();
  }
});
