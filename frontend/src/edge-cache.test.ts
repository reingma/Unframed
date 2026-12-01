import { once } from "node:events";
import http from "node:http";
import type { AddressInfo } from "node:net";

import { describe, expect, it } from "vitest";

import {
  EDGE_CACHE_CONTROL,
  edgeCacheControl,
  keepFromEdge,
} from "./edge-cache.mjs";

const NEXT_DYNAMIC = "private, no-cache, no-store, max-age=0, must-revalidate";
const IMMUTABLE = "public, max-age=31536000, immutable";

describe("edgeCacheControl", () => {
  it.each([
    ["GET", "/", 200],
    ["GET", "/guides/alpha?utm=x", 200],
    ["HEAD", "/guides/alpha", 200],
    ["GET", "/missing", 404],
    ["GET", "/old-alias", 308],
    ["GET", "/previews/a", 200],
    ["GET", "/administration", 200],
  ])("caches a public %s %s answering %d", (method, url, status) => {
    expect(edgeCacheControl(method, url, status, NEXT_DYNAMIC)).toBe(
      EDGE_CACHE_CONTROL,
    );
    expect(edgeCacheControl(method, url, status, undefined)).toBe(
      EDGE_CACHE_CONTROL,
    );
  });

  it.each([
    ["GET", "/preview/token/articles/a", 200],
    ["GET", "/preview", 404],
    ["GET", "//preview//token/diagnostics", 200],
    ["POST", "/admin/reload", 200],
    ["GET", "/admin/reload", 404],
    ["GET", "/admin", 404],
    ["POST", "/guides/alpha", 200],
    ["GET", "/guides/alpha", 500],
    ["GET", "/guides/alpha", 503],
    ["GET", "/guides/alpha", 307],
  ])("leaves %s %s answering %d alone", (method, url, status) => {
    expect(edgeCacheControl(method, url, status, NEXT_DYNAMIC)).toBe(
      NEXT_DYNAMIC,
    );
  });

  it("keeps a header that already allows caching", () => {
    expect(
      edgeCacheControl("GET", "/_next/static/chunks/a.js", 200, IMMUTABLE),
    ).toBe(IMMUTABLE);
  });

  it("rewrites the header on a real server response", async () => {
    const server = http.createServer((request, response) => {
      if (request.url === "/inline") {
        response.writeHead(200, { "cache-control": NEXT_DYNAMIC });
      } else {
        response.setHeader("Cache-Control", NEXT_DYNAMIC);
        response.statusCode = request.url === "/preview/t" ? 200 : 404;
      }
      response.end("ok");
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    try {
      const header = async (path: string) =>
        (await fetch(`${base}${path}`)).headers.get("cache-control");
      expect(await header("/inline")).toBe(EDGE_CACHE_CONTROL);
      expect(await header("/missing")).toBe(EDGE_CACHE_CONTROL);
      expect(await header("/preview/t")).toBe(NEXT_DYNAMIC);
    } finally {
      server.close();
    }
  });

  it("keeps a marked answer from the edge, even after awaits", async () => {
    const server = http.createServer(async (request, response) => {
      await new Promise((resolve) => setTimeout(resolve, 5));
      if (request.url === "/stale") {
        await Promise.resolve();
        (globalThis as unknown as Record<symbol, () => void>)[
          Symbol.for("unframed.keepFromEdge")
        ]();
      }
      response.setHeader("Cache-Control", NEXT_DYNAMIC);
      response.end("ok");
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    try {
      const header = async (path: string) =>
        (await fetch(`${base}${path}`)).headers.get("cache-control");
      const [stale, fresh] = await Promise.all([
        header("/stale"),
        header("/fresh"),
      ]);
      expect(stale).toBe(NEXT_DYNAMIC);
      expect(fresh).toBe(EDGE_CACHE_CONTROL);
    } finally {
      server.close();
    }
  });

  it("ignores a mark outside any request", () => {
    expect(() => keepFromEdge()).not.toThrow();
  });
});
