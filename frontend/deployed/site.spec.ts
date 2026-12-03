import { expect, test, type Page } from "@playwright/test";

// Collects console errors and failed or error asset requests while a page loads.
function watchPage(page: Page): string[] {
  const problems: string[] = [];
  page.on("console", (message) => {
    if (message.type() === "error") problems.push(`console: ${message.text()}`);
  });
  page.on("requestfailed", (request) =>
    problems.push(`failed: ${request.url()}`),
  );
  page.on("response", (response) => {
    if (
      response.status() >= 400 &&
      response.request().resourceType() !== "document"
    ) {
      problems.push(`${response.status()}: ${response.url()}`);
    }
  });
  return problems;
}

const navLinks = (page: Page) =>
  page.getByRole("navigation", { name: "Site" }).getByRole("link");

test("the home page renders the site frame and its assets", async ({
  page,
}) => {
  const problems = watchPage(page);
  const response = await page.goto("/");
  expect(response?.status()).toBe(200);
  await expect(page.locator(".site-title")).not.toBeEmpty();
  await expect(navLinks(page).first()).toBeVisible();
  await page.waitForLoadState("networkidle");
  expect(problems).toEqual([]);
});

test("the first navigation link opens its page", async ({ page }) => {
  await page.goto("/");
  const link = navLinks(page).first();
  const href = await link.getAttribute("href");
  expect(href).toMatch(/^\//);

  const problems = watchPage(page);
  await link.click();
  await expect(page).toHaveURL(new URL(href!, page.url()).href);
  await expect(page.locator(".site-title")).not.toBeEmpty();
  await expect(page.getByRole("heading", { level: 1 })).not.toHaveText(
    "Content unavailable",
  );
  await page.waitForLoadState("networkidle");
  expect(problems).toEqual([]);
});

test("an unknown path shows the 404 page", async ({ page }) => {
  const response = await page.goto(`/deployed-check-${Date.now()}`);
  expect(response?.status()).toBe(404);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Page not found",
  );
});
