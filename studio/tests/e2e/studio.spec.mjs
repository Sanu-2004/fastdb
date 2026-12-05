import { expect, test as base } from "@playwright/test";
import { launchStudio } from "./server.mjs";

const test = base.extend({
  fastdb: [async ({}, use) => {
    const server = await launchStudio();
    try {
      await use(server);
    } finally {
      await server.stop();
    }
  }, { scope: "worker" }],
});

test("same-origin assets, scoped sign-in, sign-out and reload", async ({ page, fastdb }) => {
  const pageResponse = await page.goto(fastdb.origin + "/studio");
  expect(pageResponse.headers()["content-security-policy"]).toContain("connect-src 'self'");
  await expect(page).toHaveURL(fastdb.origin + "/studio/");
  await expect(page.getByText("Enter a valid bearer key to view databases.")).toBeVisible();
  await expect(page.getByText("Server ready")).toBeVisible();
  await page.getByLabel("Bearer key").fill(fastdb.reader);
  await page.getByRole("button", { name: "Connect" }).click();
  await expect(page.getByRole("rowheader", { name: "showcase" })).toBeVisible();
  await expect(page.getByRole("rowheader", { name: "private" })).toHaveCount(0);
  await page.getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByText("Enter a valid bearer key to view databases.")).toBeVisible();
  await expect(page.getByRole("rowheader", { name: "showcase" })).toHaveCount(0);

  await page.getByLabel("Bearer key").fill(fastdb.reader);
  await page.getByRole("button", { name: "Connect" }).click();
  await expect(page.getByRole("rowheader", { name: "showcase" })).toBeVisible();
  await page.reload();
  await expect(page.getByText("Enter a valid bearer key to view databases.")).toBeVisible();
  await expect(page.getByLabel("Bearer key")).toHaveValue("");
  expect(await page.evaluate(() => Object.keys(sessionStorage))).toEqual([]);
});

test("shows loading and failure before recovering a real connection", async ({ page, fastdb }) => {
  let resume;
  const blocked = new Promise((resolve) => { resume = resolve; });
  const route = "**/api/v1/databases";
  await page.route(route, async (request) => {
    await blocked;
    await request.abort("failed");
  });
  await page.goto(fastdb.origin + "/studio/");
  try {
    await expect(page.getByText("Loading databases…")).toBeVisible();
    await expect(page.getByRole("button", { name: "Refresh" })).toBeDisabled();
  } finally {
    resume();
  }
  await expect(page.getByRole("alert")).toHaveText("Could not reach the FastDB API.");
  await page.unroute(route);
  await page.getByLabel("Bearer key").fill(fastdb.reader);
  await page.getByRole("button", { name: "Connect" }).click();
  await expect(page.getByRole("rowheader", { name: "showcase" })).toBeVisible();
});

test("mobile viewport, keyboard navigation and theme persistence", async ({ page, fastdb }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto(fastdb.origin + "/studio/");
  await expect(page.getByRole("heading", { name: "Databases", exact: true })).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("link", { name: "Skip to content" })).toBeFocused();
  await page.getByLabel("Theme").selectOption("dark");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.reload();
  await expect(page.getByLabel("Theme")).toHaveValue("dark");
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  expect(await page.evaluate(() => Object.keys(localStorage))).toEqual(["fastdb-studio-theme"]);
});
