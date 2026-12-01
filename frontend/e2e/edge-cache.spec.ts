import { expect, test } from "./fixtures";
import {
  PREVIEW_TOKEN,
  SITE,
  SITE_STALE,
  SITE_WITHOUT_BACKEND,
} from "./servers";

// The servers preload src/edge-cache.mjs as the Lambda image does, so these
// fail if a Next.js upgrade changes how it sets Cache-Control.
const EDGE = "public, max-age=0, s-maxage=31536000";

for (const [name, path, status] of [
  ["an article", "/guides/alpha", 200],
  ["the root listing", "/", 200],
  ["a missing page", "/no/such/page", 404],
  ["an alias redirect", "/journal/archive/beta-note", 308],
] as const) {
  test(`lets CloudFront cache ${name}`, async ({ request }) => {
    const response = await request.get(`${SITE}${path}`, { maxRedirects: 0 });
    expect(response.status()).toBe(status);
    expect(response.headers()["cache-control"]).toBe(EDGE);
  });
}

test("keeps immutable static assets as Next.js marks them", async ({
  page,
  request,
}) => {
  await page.goto(`${SITE}/guides/alpha`);
  const asset = await page
    .locator('link[rel="stylesheet"][href^="/_next/static/"]')
    .first()
    .getAttribute("href");
  const response = await request.get(`${SITE}${asset}`);
  expect(response.headers()["cache-control"]).toContain("immutable");
});

for (const [name, send] of [
  [
    "a preview page",
    (request: import("@playwright/test").APIRequestContext) =>
      request.get(`${SITE}/preview/${PREVIEW_TOKEN}/articles/guides/alpha`),
  ],
  [
    "a reload",
    (request: import("@playwright/test").APIRequestContext) =>
      request.post(`${SITE}/admin/reload`),
  ],
  [
    "a failed page",
    (request: import("@playwright/test").APIRequestContext) =>
      request.get(SITE_WITHOUT_BACKEND),
  ],
] as const) {
  test(`never lets CloudFront cache ${name}`, async ({ request }) => {
    const response = await send(request);
    expect(response.headers()["cache-control"]).toContain("no-store");
  });
}

for (const [name, path, status] of [
  ["an article", "/guides/alpha", 200],
  ["a missing page", "/no/such/page", 404],
] as const) {
  test(`never lets CloudFront cache ${name} from a stale snapshot`, async ({
    request,
  }) => {
    const response = await request.get(`${SITE_STALE}${path}`);
    expect(response.status()).toBe(status);
    expect(response.headers()["cache-control"]).toContain("no-store");
  });
}
