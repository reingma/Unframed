import { readFileSync } from "node:fs";

import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("server-only", () => ({}));
const viewerHeaders = vi.hoisted(() => ({ current: new Headers() }));
vi.mock("next/headers", () => ({ headers: async () => viewerHeaders.current }));

function golden(name: string): Record<string, unknown> {
  const url = new URL(
    `../../../backend/internal/document/testdata/${name}`,
    import.meta.url,
  );
  return JSON.parse(readFileSync(url, "utf8"));
}

const envelope = golden("envelope.json");
const manifest = golden("manifest.json");
let build = "b1";
let fetchMock: ReturnType<typeof vi.fn>;

// go answers like Go: the manifest, the envelope at /articles/a, and 404s,
// each named by the current build unless named is false.
function go(named = true) {
  return async (url: URL) => {
    const headers = named ? { "X-Build-ID": build } : undefined;
    if (url.pathname === "/manifest")
      return Response.json(manifest, { headers });
    if (url.pathname === "/articles/a")
      return Response.json(envelope, { headers });
    return Response.json({ error: "not found" }, { status: 404, headers });
  };
}

const calls = () => fetchMock.mock.calls.map(([url]) => (url as URL).pathname);

// Each test starts on a cold instance with no cached manifest.
async function load() {
  vi.resetModules();
  return import("./backend");
}

beforeEach(() => {
  build = "b1";
  vi.stubEnv("BACKEND_URL", "http://go.test:9000");
  fetchMock = vi.fn(go());
  vi.stubGlobal("fetch", fetchMock);
  vi.spyOn(console, "error").mockImplementation(() => {});
});

describe("site data", () => {
  it("fetches both in parallel on a cold instance, then only the article", async () => {
    const { getSiteData } = await load();
    const cold = await getSiteData("/a");
    expect(cold.manifest).toEqual(manifest);
    expect(cold.article()).toEqual(envelope);
    expect(calls().sort()).toEqual(["/articles/a", "/manifest"]);

    fetchMock.mockClear();
    const warm = await getSiteData("/a");
    expect(warm.article()).toEqual(envelope);
    expect(calls()).toEqual(["/articles/a"]);
  });

  it("resolves a 404 from the cached manifest", async () => {
    const { getSiteData } = await load();
    await getSiteData("/a");
    fetchMock.mockClear();
    expect((await getSiteData("/missing")).article()).toBeUndefined();
    expect(calls()).toEqual(["/articles/missing"]);
  });

  it("refetches the manifest after a publish", async () => {
    const { getSiteData } = await load();
    await getSiteData("/a");
    build = "b2";
    fetchMock.mockClear();
    await getSiteData("/a");
    expect(calls()).toEqual(["/articles/a", "/manifest"]);
    fetchMock.mockClear();
    await getSiteData("/a");
    expect(calls()).toEqual(["/articles/a"]);
  });

  it("fetches both again once when a publish lands between them", async () => {
    const { getSiteData } = await load();
    const answer = go();
    fetchMock.mockImplementation(async (url: URL) => {
      const response = await answer(url);
      if (url.pathname === "/manifest" && build === "b1") build = "b2";
      return response;
    });
    // The first manifest names b1, the first article b1 or b2 by timing;
    // either way the pair it returns is from one build.
    await getSiteData("/a");
    const pairs = fetchMock.mock.results.length;
    expect(pairs === 2 || pairs === 4).toBe(true);
  });

  it("fails rather than mix builds that keep changing", async () => {
    const { getSiteData, BackendError } = await load();
    let n = 0;
    fetchMock.mockImplementation(async (url: URL) => {
      build = `b${n++}`;
      return go()(url);
    });
    await expect(getSiteData("/a")).rejects.toBeInstanceOf(BackendError);
    expect(fetchMock).toHaveBeenCalledTimes(4);
  });

  it("never caches a manifest without a build ID", async () => {
    fetchMock.mockImplementation(go(false));
    const { getSiteData } = await load();
    await getSiteData("/a");
    fetchMock.mockClear();
    await getSiteData("/a");
    expect(calls().sort()).toEqual(["/articles/a", "/manifest"]);
  });

  it("does not trust the cache when the article call fails", async () => {
    const { getSiteData } = await load();
    await getSiteData("/a");
    fetchMock.mockClear();
    fetchMock.mockImplementation(async (url: URL) =>
      url.pathname === "/manifest"
        ? go()(url)
        : Promise.reject(new TypeError("fetch failed")),
    );
    const data = await getSiteData("/missing");
    expect(calls()).toEqual(["/articles/missing", "/manifest"]);
    expect(() => data.article()).toThrow();
  });
});

describe("admin reload", () => {
  it("forwards X-Admin-Token as a bearer token and Go's answer", async () => {
    fetchMock.mockImplementation(async () =>
      Response.json({ error: "unauthorized" }, { status: 401 }),
    );
    const { reload } = await load();
    expect(await reload("wrong")).toEqual({
      status: 401,
      body: '{"error":"unauthorized"}',
    });
    const [url, init] = fetchMock.mock.lastCall!;
    expect((url as URL).pathname).toBe("/admin/reload");
    expect(init.method).toBe("POST");
    expect(new Headers(init.headers).get("authorization")).toBe("Bearer wrong");
  });

  it("sends no Authorization without a token", async () => {
    fetchMock.mockImplementation(async () =>
      Response.json({ error: "unauthorized" }, { status: 401 }),
    );
    const { reload } = await load();
    expect((await reload(null)).status).toBe(401);
    const [, init] = fetchMock.mock.lastCall!;
    expect(new Headers(init.headers).has("authorization")).toBe(false);
  });

  it("answers 503 when Go is unreachable, without logging the token", async () => {
    fetchMock.mockImplementation(() =>
      Promise.reject(new TypeError("fetch failed")),
    );
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const { reload } = await load();
    expect((await reload("secret-admin-token")).status).toBe(503);
    expect(JSON.stringify(errors.mock.calls)).not.toContain(
      "secret-admin-token",
    );
  });
});
