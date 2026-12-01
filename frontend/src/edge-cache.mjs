// Preloaded into the Next.js server with `node --import`. Next.js marks every
// request-rendered page no-store and offers no override, so this module gives
// public answers a CloudFront TTL instead (ADR 0012). CloudFront's managed
// CachingOptimized policy then keeps them until an invalidation, while browsers
// revalidate on every visit. Preview, admin and error answers keep their headers,
// and so does any answer built from a snapshot Go marked stale.
import { AsyncLocalStorage } from "node:async_hooks";
import http from "node:http";

export const EDGE_CACHE_CONTROL = "public, max-age=0, s-maxage=31536000";

const CACHEABLE_STATUSES = new Set([200, 301, 308, 404]);
const PRIVATE_PREFIXES = ["/preview", "/admin"];

/**
 * @param {string | undefined} method
 * @param {string | undefined} url
 * @param {number} status
 * @param {number | string | string[] | undefined} current
 */
export function edgeCacheControl(method, url, status, current) {
  if (method !== "GET" && method !== "HEAD") return current;
  if (!CACHEABLE_STATUSES.has(status)) return current;
  const path = (url ?? "").split("?")[0].replace(/\/{2,}/g, "/");
  const isPrivate = PRIVATE_PREFIXES.some(
    (prefix) => path === prefix || path.startsWith(`${prefix}/`),
  );
  if (isPrivate) return current;
  if (current !== undefined && !String(current).includes("no-store")) {
    return current;
  }
  return EDGE_CACHE_CONTROL;
}

// Each request's handling runs with its response as the store, so code deep in
// a render can reach the response it will produce.
const responses = new AsyncLocalStorage();
const keptFromEdge = new WeakSet();

const emit = http.Server.prototype.emit;

http.Server.prototype.emit = function (event, ...args) {
  if (event !== "request") return emit.call(this, event, ...args);
  return responses.run(args[1], () => emit.call(this, event, ...args));
};

// keepFromEdge leaves the current request's answer with the headers Next.js
// gave it. lib/backend.ts calls it through the global symbol, so code that
// runs without this preload still works.
export function keepFromEdge() {
  const response = responses.getStore();
  if (response) keptFromEdge.add(response);
}

globalThis[Symbol.for("unframed.keepFromEdge")] = keepFromEdge;

const writeHead = http.ServerResponse.prototype.writeHead;

http.ServerResponse.prototype.writeHead = function (statusCode, ...rest) {
  if (keptFromEdge.has(this)) return writeHead.call(this, statusCode, ...rest);
  const headers = rest.find(
    (arg) => arg !== null && typeof arg === "object" && !Array.isArray(arg),
  );
  const key = headers
    ? Object.keys(headers).find(
        (name) => name.toLowerCase() === "cache-control",
      )
    : undefined;
  const current = key ? headers[key] : this.getHeader("cache-control");
  const value = edgeCacheControl(
    this.req?.method,
    this.req?.url,
    statusCode,
    current,
  );
  if (value !== current) {
    if (key) headers[key] = value;
    else this.setHeader("Cache-Control", value);
  }
  return writeHead.call(this, statusCode, ...rest);
};
