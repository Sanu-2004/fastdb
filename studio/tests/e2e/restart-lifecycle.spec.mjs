import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("verifies persistence after a server restart and deletes with confirmation", async ({ page }) => {
  const server = await launchStudio();
  const registry = "/api/v1/databases";
  const explorer = page.getByRole("region", { name: "Key-value explorer" });
  async function connect(bearer) {
    await page.goto(server.origin + "/studio/");
    await page.getByLabel("Bearer key").fill(bearer);
    await page.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(page.getByRole("rowheader", { name: "showcase", exact: true })).toBeVisible();
  }
  async function inspect(name, value) {
    await page.getByRole("button", { name, exact: true }).click();
    await explorer.getByRole("button", { name: "Browse keys" }).click();
    await explorer.getByRole("button", { name: "Inspect value" }).click();
    const editor = page.getByRole("dialog", { name: "Key value" });
    await expect(editor.getByLabel("Value", { exact: true })).toHaveValue(value);
    await editor.getByRole("button", { name: "Close" }).click();
  }
  try {
    await connect(server.admin);
    await page.getByRole("button", { name: "New database" }).click();
    const wizard = page.getByRole("dialog", { name: "Create database" });
    await wizard.getByLabel("Database name").fill("volatile");
    await wizard.getByLabel("Storage mode").selectOption("memory");
    await wizard.getByRole("button", { name: "Next: settings" }).click();
    await wizard.getByRole("button", { name: "Create database" }).click();
    await expect(page.getByRole("rowheader", { name: "volatile", exact: true })).toBeVisible();
    const fixtures = [["private", 255], ["showcase", 128], ["volatile", 42]];
    const before = new Map();
    for (const [name, byte] of fixtures) {
      await server.request("PUT", `${registry}/${name}/kv/AA`, new Uint8Array([0, byte]), "application/octet-stream");
      before.set(name, (await server.request("GET", `${registry}/${name}`)).id);
    }
    await server.restart();

    await connect(server.admin);
    for (const [name] of fixtures) {
      const registration = await server.request("GET", `${registry}/${name}`);
      expect(registration.id).toBe(before.get(name));
      expect(registration.open).toBe(false);
      await page.getByRole("button", { name, exact: true }).click();
      await page.getByRole("button", { name: "Open database" }).click();
      const dialog = page.getByRole("dialog", { name: `Open ${name}` });
      await dialog.getByRole("button", { name: "Confirm open" }).click();
      await expect(page.getByRole("button", { name: "Close database" })).toBeVisible();
    }
    await connect(server.reader);
    await expect(page.getByRole("rowheader", { name: "private", exact: true })).toHaveCount(0);
    await expect(page.getByRole("rowheader", { name: "volatile", exact: true })).toHaveCount(0);
    await inspect("showcase", "00 80");
    await connect(server.admin);
    await inspect("private", "00 ff");
    await page.getByRole("button", { name: "volatile", exact: true }).click();
    await explorer.getByRole("button", { name: "Browse keys" }).click();
    await expect(explorer.getByText("No keys match this prefix.")).toBeVisible();
    await page.getByRole("button", { name: "Delete database" }).click();
    const deleteDialog = page.getByRole("dialog", { name: "Delete volatile" });
    const confirm = deleteDialog.getByRole("button", { name: "Permanently delete" });
    await deleteDialog.getByLabel("Type volatile to confirm").fill("private");
    await expect(confirm).toBeDisabled();
    await deleteDialog.getByLabel("Type volatile to confirm").fill("volatile");
    await confirm.click();
    await expect(page.getByRole("rowheader", { name: "volatile", exact: true })).toHaveCount(0);
    await expect(page.getByRole("rowheader", { name: "private", exact: true })).toBeVisible();
    await expect(server.request("GET", registry + "/volatile")).rejects.toThrow("HTTP 404");
  } finally {
    await server.stop();
  }
});
