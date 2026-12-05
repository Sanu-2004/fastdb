import { expect, test } from "@playwright/test";
import { launchStudio } from "./server.mjs";

test("confirms maintenance and follows real flush, compact and checkpoint jobs", async ({ page }) => {
  const server = await launchStudio();
  const privateDB = "/api/v1/databases/private";
  const persistent = "/api/v1/databases/showcase";
  const put = (db, key) => server.request("PUT", db + "/kv/" + key, new Uint8Array([1]), "application/octet-stream");
  try {
    await put(privateDB, "YQ");
    await server.request("POST", privateDB + "/flush");
    await put(privateDB, "Yg");
    await put(persistent, "Yw");
    const panel = page.getByRole("region", { name: "Maintenance" });
    async function open(bearer, name) {
      await page.goto(server.origin + "/studio/");
      await page.getByLabel("Bearer key").fill(bearer);
      await page.getByRole("button", { name: "Connect", exact: true }).click();
      await page.getByRole("button", { name, exact: true }).click();
      await expect(page.getByText("Native handle", { exact: true })).toBeVisible();
    }
    await open(server.reader, "showcase");
    await expect(panel).toHaveCount(0);
    await open(server.admin, "private");
    await panel.getByRole("button", { name: "Flush", exact: true }).click();
    const confirm = page.getByRole("dialog", { name: "Flush private" });
    await confirm.getByRole("button", { name: "Cancel", exact: true }).click();
    const before = await server.request("GET", privateDB + "/storage");
    expect(before.files.filter((file) => file.kind === "sstable")).toHaveLength(1);

    async function submit(action, name, operation) {
      await panel.getByRole("button", { name: action, exact: true }).click();
      const confirmation = page.getByRole("dialog", { name: `${action} ${name}` });
      await confirmation.getByRole("button", { name: `Confirm ${action.toLowerCase()}` }).click();
      await expect(confirmation).toBeHidden();
      const job = panel.getByRole("region", { name: "Maintenance job" });
      await expect(job.getByText(operation, { exact: true })).toBeVisible();
      await expect(job.getByText("Succeeded", { exact: true })).toBeVisible();
      const id = await job.getByLabel("Job ID").textContent();
      expect(await server.request("GET", "/api/v1/jobs/" + id)).toMatchObject({ operation, state: "succeeded", database: name });
    }
    await submit("Flush", "private", "flush");
    const flushed = await server.request("GET", privateDB + "/storage");
    expect(flushed.files.filter((file) => file.kind === "sstable")).toHaveLength(2);
    await submit("Compact", "private", "compact");
    const compacted = await server.request("GET", privateDB + "/storage");
    expect(compacted.last_compaction.output_ids.length).toBeGreaterThan(0);

    await page.getByRole("button", { name: "showcase", exact: true }).click();
    await expect(panel.getByRole("button", { name: "Compact", exact: true })).toHaveCount(0);
    await submit("Checkpoint", "showcase", "checkpoint");
    expect((await server.request("GET", persistent + "/storage")).files.some((file) => file.kind === "checkpoint")).toBe(true);
  } finally {
    await server.stop();
  }
});
