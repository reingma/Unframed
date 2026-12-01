// Proxies to the backend and marks every answer X-Snapshot-Stale.
// Usage: node e2e/stale-backend.mjs <listen URL> <backend URL>
import { Buffer } from "node:buffer";
import http from "node:http";
import process from "node:process";
import { URL } from "node:url";

const [listen, target] = process.argv.slice(2).map((url) => new URL(url));

http
  .createServer(async (request, response) => {
    const headers = { ...request.headers };
    delete headers.host;
    try {
      const upstream = await globalThis.fetch(
        new URL(request.url ?? "/", target),
        {
          method: request.method,
          headers,
        },
      );
      const answer = Object.fromEntries(upstream.headers);
      delete answer["content-encoding"];
      delete answer["content-length"];
      answer["x-snapshot-stale"] = "1";
      response.writeHead(upstream.status, answer);
      response.end(Buffer.from(await upstream.arrayBuffer()));
    } catch {
      response.writeHead(502).end();
    }
  })
  .listen(Number(listen.port), listen.hostname);
