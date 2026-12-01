// Servers playwright.config.ts starts for the suite.
export const BACKEND = "http://127.0.0.1:18080";
export const SITE = "http://127.0.0.1:13000";
export const SITE_WITHOUT_BACKEND = "http://127.0.0.1:13001";
// SITE_STALE's backend is BACKEND behind a proxy that marks every answer
// X-Snapshot-Stale, as the Go Lambda does after a failed pointer check.
export const STALE_BACKEND = "http://127.0.0.1:18082";
export const SITE_STALE = "http://127.0.0.1:13002";
export const PREVIEW_TOKEN = "e2e-preview-token-0123456789abcdef";
