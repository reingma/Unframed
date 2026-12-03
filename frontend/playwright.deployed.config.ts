import { defineConfig } from "@playwright/test";

// Browser checks against a deployed environment (make test-deployed ENV=…).
// They assume no particular content and send about 30 requests, well inside
// the edge's per-IP rate limit.
const baseURL = process.env.DEPLOYED_URL;
if (!baseURL) {
  throw new Error(
    "set DEPLOYED_URL, e.g. https://staging.blog.unframedworks.com",
  );
}

export default defineConfig({
  testDir: "./deployed",
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? "github" : "list",
  use: {
    baseURL,
    browserName: "chromium",
    trace: "retain-on-failure",
  },
});
