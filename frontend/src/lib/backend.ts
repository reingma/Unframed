import "server-only";

import { headers } from "next/headers";
import { cache } from "react";
import type { z } from "zod";

import {
  decodeDocument,
  diagnosticsSchema,
  envelopeSchema,
  manifestSchema,
  previewMissSchema,
  type Diagnostics,
  type Envelope,
  type Manifest,
  type PreviewMiss,
} from "./documents";
import { transport } from "./transport";

export const REQUEST_ID_HEADER = "X-Request-ID";
export const ADMIN_TOKEN_HEADER = "X-Admin-Token";
export const BUILD_ID_HEADER = "X-Build-ID";
// CLOUDFRONT_ID_HEADER is CloudFront's ID for the viewer request; Next.js
// logs it and passes it to Go so all three logs correlate.
export const CLOUDFRONT_ID_HEADER = "X-Amz-Cf-Id";
export const SNAPSHOT_STALE_HEADER = "X-Snapshot-Stale";

const KEEP_FROM_EDGE = Symbol.for("unframed.keepFromEdge");

// keepFromEdge stops src/edge-cache.mjs from letting CloudFront cache this
// request's page; Go answered from a snapshot that may be out of date.
function keepFromEdge(): void {
  (globalThis as unknown as Record<symbol, (() => void) | undefined>)[
    KEEP_FROM_EDGE
  ]?.();
}
export const BACKEND_TIMEOUT_MS = 2_000;
// RELOAD_TIMEOUT_MS outlasts Go's 8 s reload timeout, so Go reports its own.
export const RELOAD_TIMEOUT_MS = 10_000;

export type FailureReason =
  | "unavailable"
  | "http-status"
  | "invalid-json"
  | "unsupported-schema-version"
  | "invalid-document";

// BackendError is the defined failure for an unusable backend response. Its
// path never contains a preview token.
export class BackendError extends Error {
  constructor(
    readonly reason: FailureReason,
    readonly path: string,
  ) {
    super(`backend request failed: ${reason} ${path}`);
    this.name = "BackendError";
  }
}

// requestId is the page request's correlation ID, shared by every backend
// fetch the request makes and sent to Go as X-Request-ID.
export const requestId = cache((): string => crypto.randomUUID());

const cloudFrontIdPattern = /^[A-Za-z0-9_=-]{1,128}$/;

// cloudFrontId is the request's well-formed X-Amz-Cf-Id, if CloudFront sent one.
export const cloudFrontId = cache(async (): Promise<string | undefined> => {
  const id = (await headers()).get(CLOUDFRONT_ID_HEADER);
  return id && cloudFrontIdPattern.test(id) ? id : undefined;
});

// correlationHeaders are the backend request headers that tie Go's log line
// to this page request and to CloudFront's.
function correlationHeaders(
  id: string,
  cfId: string | undefined,
): Record<string, string> {
  const result: Record<string, string> = {
    [REQUEST_ID_HEADER.toLowerCase()]: id,
  };
  if (cfId) result[CLOUDFRONT_ID_HEADER.toLowerCase()] = cfId;
  return result;
}

// logRedirect records an alias redirect with the request's correlation ID.
export async function logRedirect(from: string, to: string): Promise<void> {
  console.info(
    JSON.stringify({
      level: "info",
      msg: "redirect",
      request_id: requestId(),
      cf_id: await cloudFrontId(),
      from,
      to,
    }),
  );
}

function fail(
  reason: FailureReason,
  logPath: string,
  id: string,
  cfId: string | undefined,
  detail?: string | number,
): BackendError {
  console.error(
    JSON.stringify({
      level: "error",
      msg: "backend request failed",
      request_id: id,
      cf_id: cfId,
      path: logPath,
      reason,
      detail,
    }),
  );
  return new BackendError(reason, logPath);
}

type Fetched = {
  status: 200 | 404;
  body: unknown;
  id: string;
  cfId?: string;
  buildId?: string;
};

// fetchJSON fetches a Go route without caching. Only 200 and 404 are
// expected answers; anything else is a failure.
async function fetchJSON(path: string, logPath: string): Promise<Fetched> {
  const id = requestId();
  const cfId = await cloudFrontId();
  let response;
  try {
    response = await transport()(
      {
        method: "GET",
        path,
        headers: correlationHeaders(id, cfId),
      },
      AbortSignal.timeout(BACKEND_TIMEOUT_MS),
    );
  } catch (error) {
    throw fail("unavailable", logPath, id, cfId, (error as Error)?.name);
  }
  if (response.status !== 200 && response.status !== 404) {
    throw fail("http-status", logPath, id, cfId, response.status);
  }
  if (response.headers[SNAPSHOT_STALE_HEADER.toLowerCase()]) keepFromEdge();
  const buildId = response.headers[BUILD_ID_HEADER.toLowerCase()] || undefined;
  try {
    return {
      status: response.status,
      body: JSON.parse(response.body),
      id,
      cfId,
      buildId,
    };
  } catch {
    throw fail("invalid-json", logPath, id, cfId);
  }
}

function decode<T>(schema: z.ZodType<T>, fetched: Fetched, logPath: string): T {
  const decoded = decodeDocument(schema, fetched.body);
  if (!decoded.ok)
    throw fail(decoded.reason, logPath, fetched.id, fetched.cfId);
  return decoded.data;
}

function articleRoute(urlPath: string): string {
  return urlPath === "/" ? "/articles/" : `/articles${urlPath}`;
}

type Built<T> = { value: T; buildId?: string };

// cachedManifest is this instance's latest manifest that named its build. It
// is used only when an article answer from the same build confirms it.
let cachedManifest: Built<Manifest> | undefined;

async function loadManifest(): Promise<Built<Manifest>> {
  const fetched = await fetchJSON("/manifest", "/manifest");
  if (fetched.status !== 200) {
    throw fail(
      "http-status",
      "/manifest",
      fetched.id,
      fetched.cfId,
      fetched.status,
    );
  }
  const manifest = {
    value: decode(manifestSchema, fetched, "/manifest"),
    buildId: fetched.buildId,
  };
  if (manifest.buildId) cachedManifest = manifest;
  return manifest;
}

export const getManifest = cache(
  async (): Promise<Manifest> => (await loadManifest()).value,
);

type Settled<T> =
  { ok: true; value: T; buildId?: string } | { ok: false; error: unknown };

async function loadArticle(
  urlPath: string,
): Promise<Settled<Envelope | undefined>> {
  const path = articleRoute(urlPath);
  try {
    const fetched = await fetchJSON(path, path);
    const value =
      fetched.status === 404
        ? undefined
        : decode(envelopeSchema, fetched, path);
    return { ok: true, value, buildId: fetched.buildId };
  } catch (error) {
    return { ok: false, error };
  }
}

// getArticle returns the published envelope at urlPath, or undefined when
// Go has none.
export const getArticle = cache(
  async (urlPath: string): Promise<Envelope | undefined> => {
    const article = await loadArticle(urlPath);
    if (!article.ok) throw article.error;
    return article.value;
  },
);

// A SiteData pairs the manifest with the answer for one article path from
// the same build. The article throws its failure only when read, since the
// manifest may resolve the path without it.
export type SiteData = {
  manifest: Manifest;
  article: () => Envelope | undefined;
};

function siteData(
  manifest: Built<Manifest>,
  article: Settled<Envelope | undefined>,
): SiteData {
  return {
    manifest: manifest.value,
    article: () => {
      if (!article.ok) throw article.error;
      return article.value;
    },
  };
}

// mismatched reports a manifest and an article that both name their build
// and name different ones.
function mismatched(
  manifest: Built<Manifest>,
  article: Settled<unknown>,
): boolean {
  return (
    article.ok &&
    manifest.buildId !== undefined &&
    article.buildId !== undefined &&
    article.buildId !== manifest.buildId
  );
}

// getSiteData answers a public path with one Go call when the article's
// X-Build-ID confirms the cached manifest. Otherwise it fetches the manifest
// too, in parallel on a cold instance, and fetches both again once if a
// publish landed between them, so a page never mixes builds.
export const getSiteData = cache(async (urlPath: string): Promise<SiteData> => {
  const cached = cachedManifest;
  const pending = loadArticle(urlPath);
  let manifest: Built<Manifest>;
  let article: Settled<Envelope | undefined>;
  if (cached) {
    article = await pending;
    if (article.ok && article.buildId === cached.buildId) {
      return siteData(cached, article);
    }
    manifest = await loadManifest();
  } else {
    [manifest, article] = await Promise.all([loadManifest(), pending]);
  }
  if (mismatched(manifest, article)) {
    [manifest, article] = await Promise.all([
      loadManifest(),
      loadArticle(urlPath),
    ]);
    if (mismatched(manifest, article)) {
      throw fail(
        "unavailable",
        articleRoute(urlPath),
        requestId(),
        await cloudFrontId(),
        "build-mismatch",
      );
    }
  }
  return siteData(manifest, article);
});

export type PreviewResult =
  | { kind: "article"; envelope: Envelope }
  | { kind: "miss"; miss: PreviewMiss }
  | { kind: "denied" };

// getPreviewArticle passes a preview through to Go. A miss carries Go's
// diagnostics; a wrong or disabled token is denied with the public 404.
export const getPreviewArticle = cache(
  async (token: string, urlPath: string): Promise<PreviewResult> => {
    const route = articleRoute(urlPath);
    const logPath = `/preview/<redacted>${route}`;
    const fetched = await fetchJSON(
      `/preview/${encodeURIComponent(token)}${route}`,
      logPath,
    );
    if (fetched.status === 200) {
      return {
        kind: "article",
        envelope: decode(envelopeSchema, fetched, logPath),
      };
    }
    const miss = previewMissSchema.safeParse(fetched.body);
    return miss.success
      ? { kind: "miss", miss: miss.data }
      : { kind: "denied" };
  },
);

// getDiagnostics returns Go's build diagnostics, or undefined when the
// token is denied.
export const getDiagnostics = cache(
  async (token: string): Promise<Diagnostics | undefined> => {
    const logPath = "/preview/<redacted>/diagnostics";
    const fetched = await fetchJSON(
      `/preview/${encodeURIComponent(token)}/diagnostics`,
      logPath,
    );
    if (fetched.status === 404) return undefined;
    const parsed = diagnosticsSchema.safeParse(fetched.body);
    if (!parsed.success)
      throw fail("invalid-document", logPath, fetched.id, fetched.cfId);
    return parsed.data;
  },
);

export type ReloadAnswer = { status: number; body: string };

// reload forwards an admin reload to Go, which stays the authority for the
// token. The viewer sends it as X-Admin-Token, because CloudFront's request
// signature occupies Authorization; Go reads it as a bearer token. The token
// is never logged.
export async function reload(adminToken: string | null): Promise<ReloadAnswer> {
  const id = requestId();
  const cfId = await cloudFrontId();
  const headers = correlationHeaders(id, cfId);
  if (adminToken) headers.authorization = `Bearer ${adminToken}`;
  try {
    const response = await transport()(
      { method: "POST", path: "/admin/reload", headers },
      AbortSignal.timeout(RELOAD_TIMEOUT_MS),
    );
    return { status: response.status, body: response.body };
  } catch (error) {
    fail("unavailable", "/admin/reload", id, cfId, (error as Error)?.name);
    return {
      status: 503,
      body: JSON.stringify({ error: "backend unavailable" }),
    };
  }
}
