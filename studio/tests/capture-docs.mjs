import { mkdir } from "node:fs/promises";
import { resolve, join } from "node:path";
import { chromium, expect } from "@playwright/test";
import { launchStudio } from "./e2e/server.mjs";

if (process.argv.length !== 3) {
  throw new Error("Usage: node studio/tests/capture-docs.mjs OUTPUT_DIRECTORY");
}

const output = resolve(process.argv[2]);
await mkdir(output, { recursive: true });
const fixture = await launchStudio();
let browser;
try {
  const database = "/api/v1/databases/showcase";
  await fixture.request("POST", database + "/collections", { name: "orders" });
  await fixture.request("POST", database + "/collections/orders/documents", {
    _id: "order-1042", status: "open", items: [{ sku: "A-42", quantity: 2 }], total: 48,
  });
  await fixture.request("PUT", database + "/kv/c3RhdHVz", new Uint8Array([0, 255, 7]), "application/octet-stream");

  browser = await chromium.launch({ executablePath: process.env.FASTDB_CHROMIUM || undefined });
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 }, colorScheme: "light" });
  await page.goto(fixture.origin + "/studio/");
  await page.getByLabel("Bearer key").fill(fixture.admin);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await page.getByRole("button", { name: "showcase", exact: true }).click();
  const overview = page.getByRole("region", { name: "showcase overview" });
  await expect(overview.getByText("Engine memory", { exact: true })).toBeVisible();
  await page.screenshot({ path: join(output, "studio-overview.png"), animations: "disabled" });

  const explorer = page.getByRole("region", { name: "Collection explorer" });
  await explorer.getByRole("button", { name: "Browse collections" }).click();
  await explorer.getByRole("button", { name: "orders", exact: true }).click();
  await explorer.getByRole("button", { name: "Inspect document" }).click();
  const editor = page.getByRole("dialog", { name: "Document order-1042" });
  await expect(editor.getByLabel("Edit JSON")).toHaveValue(/"order-1042"/);
  await editor.screenshot({ path: join(output, "studio-document.png"), animations: "disabled" });
} finally {
  try {
    await browser?.close();
  } finally {
    await fixture.stop();
  }
}
