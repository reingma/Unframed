import "server-only";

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
export const BUILD_ID_HEADER = "X-Build-ID";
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

// logRedirect records an alias redirect with the request's correlation ID.
export function logRedirect(from: string, to: string): void {
  console.info(
    JSON.stringify({
      level: "info",
      msg: "redirect",
      request_id: requestId(),
      from,
      to,
    }),
  );
}

function fail(
  reason: FailureReason,
  logPath: string,
  id: string,
  detail?: string | number,
): BackendError {
  console.error(
    JSON.stringify({
      level: "error",
      msg: "backend request failed",
      request_id: id,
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
  buildId?: string;
};

// fetchJSON fetches a Go route without caching. Only 200 and 404 are
// expected answers; anything else is a failure.
async function fetchJSON(path: string, logPath: string): Promise<Fetched> {
  const id = requestId();
  let response;
  try {
    response = await transport()(
      {
        method: "GET",
        path,
        headers: { [REQUEST_ID_HEADER.toLowerCase()]: id },
      },
      AbortSignal.timeout(BACKEND_TIMEOUT_MS),
    );
  } catch (error) {
    throw fail("unavailable", logPath, id, (error as Error)?.name);
  }
  if (response.status !== 200 && response.status !== 404) {
    throw fail("http-status", logPath, id, response.status);
  }
  const buildId = response.headers[BUILD_ID_HEADER.toLowerCase()] || undefined;
  try {
    return {
      status: response.status,
      body: JSON.parse(response.body),
      id,
      buildId,
    };
  } catch {
    throw fail("invalid-json", logPath, id);
  }
}

function decode<T>(schema: z.ZodType<T>, fetched: Fetched, logPath: string): T {
  const decoded = decodeDocument(schema, fetched.body);
  if (!decoded.ok) throw fail(decoded.reason, logPath, fetched.id);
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
    throw fail("http-status", "/manifest", fetched.id, fetched.status);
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
    if (!parsed.success) throw fail("invalid-document", logPath, fetched.id);
    return parsed.data;
  },
);

export type ReloadAnswer = { status: number; body: string };

// reload forwards an admin reload to Go, which stays the authority for the
// token. The Authorization header is never logged.
export async function reload(
  authorization: string | null,
): Promise<ReloadAnswer> {
  const id = requestId();
  const headers: Record<string, string> = {
    [REQUEST_ID_HEADER.toLowerCase()]: id,
  };
  if (authorization) headers.authorization = authorization;
  try {
    const response = await transport()(
      { method: "POST", path: "/admin/reload", headers },
      AbortSignal.timeout(RELOAD_TIMEOUT_MS),
    );
    return { status: response.status, body: response.body };
  } catch (error) {
    fail("unavailable", "/admin/reload", id, (error as Error)?.name);
    return {
      status: 503,
      body: JSON.stringify({ error: "backend unavailable" }),
    };
  }
}
