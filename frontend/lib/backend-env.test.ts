import { afterEach, beforeEach, expect, mock, spyOn, test } from "bun:test";

mock.module("server-only", () => ({}));
let isBot = false;
mock.module("botid/server", () => ({ checkBotId: async () => ({ isBot }) }));
const { backendHeaders, BACKEND_URL, backendUrl, fetchBackend, normalizeBackendUrl } = await import("./backend-env");
const { GET } = await import("../app/api/search/route");

const savedSecret = process.env.INTERNAL_API_SECRET;
beforeEach(() => { delete process.env.INTERNAL_API_SECRET; });
afterEach(() => {
  isBot = false;
  if (savedSecret === undefined) delete process.env.INTERNAL_API_SECRET;
  else process.env.INTERNAL_API_SECRET = savedSecret;
});

test("normalizes trailing slashes on BACKEND_URL so joins never form //api/...", () => {
  expect(normalizeBackendUrl("https://backend.example.services.vercel-infra.com/")).toBe(
    "https://backend.example.services.vercel-infra.com",
  );
  expect(normalizeBackendUrl("  https://backend.example.com///  ")).toBe("https://backend.example.com");
  expect(normalizeBackendUrl(undefined)).toBe("http://localhost:8080");
  expect(normalizeBackendUrl("   ")).toBe("http://localhost:8080");
  expect(backendUrl("/api/release/cli/cli", "https://backend.example.com/").toString()).toBe(
    "https://backend.example.com/api/release/cli/cli",
  );
  expect(backendUrl("api/search", "https://backend.example.com/prefix/").toString()).toBe(
    "https://backend.example.com/prefix/api/search",
  );
});

test("fetchBackend follows same-host redirects and http-to-https upgrades", async () => {
  const seen: string[] = [];
  const upstream = spyOn(globalThis, "fetch").mockImplementation((async (input: string | URL | Request, init?: RequestInit) => {
    const url = input.toString();
    seen.push(url);
    expect(init?.redirect).toBe("manual");
    if (seen.length === 1) {
      return new Response(null, { status: 308, headers: { Location: "https://backend.example/api/release/cli/cli" } });
    }
    return Response.json({ ok: true });
  }) as unknown as typeof fetch);
  try {
    const res = await fetchBackend("http://backend.example/api/release/cli/cli", {
      headers: { "X-Yatko-Internal-Secret": "s3cret" },
    });
    expect(res.status).toBe(200);
    expect(seen).toEqual([
      "http://backend.example/api/release/cli/cli",
      "https://backend.example/api/release/cli/cli",
    ]);
  } finally {
    upstream.mockRestore();
  }
});

test("fetchBackend refuses cross-host redirects, downgrades, and redirect loops", async () => {
  const seen: string[] = [];
  let nextResponse = () => new Response(null, { status: 302, headers: { Location: "https://evil.example/steal" } });
  const upstream = spyOn(globalThis, "fetch").mockImplementation((async (input: string | URL | Request) => {
    seen.push(input.toString());
    return nextResponse();
  }) as unknown as typeof fetch);
  try {
    await expect(
      fetchBackend("https://backend.example/api/release/cli/cli", {
        headers: { "X-Yatko-Internal-Secret": "s3cret" },
      }),
    ).rejects.toThrow("refused backend redirect 302 to https://evil.example");
    // Must stop before sending headers to the foreign host.
    expect(seen).toEqual(["https://backend.example/api/release/cli/cli"]);

    seen.length = 0;
    nextResponse = () => new Response(null, { status: 308, headers: { Location: "http://backend.example/api/release/cli/cli" } });
    await expect(fetchBackend("https://backend.example/api/release/cli/cli")).rejects.toThrow("refused backend redirect");
    expect(seen).toHaveLength(1);

    seen.length = 0;
    nextResponse = () => new Response(null, { status: 308, headers: { Location: "/api/release/cli/cli" } });
    await expect(fetchBackend("https://backend.example/api/release/cli/cli")).rejects.toThrow("too many backend redirects");
    expect(seen).toHaveLength(3);
  } finally {
    upstream.mockRestore();
  }
});

test("omits the secret when it is unset or empty", () => {
  expect(backendHeaders()).toEqual({});
  process.env.INTERNAL_API_SECRET = "";
  expect(backendHeaders()).toEqual({});
});

test("sends the secret without an IP for page renders", () => {
  process.env.INTERNAL_API_SECRET = "s3cret";
  expect(backendHeaders()).toEqual({ "X-Yatko-Internal-Secret": "s3cret" });
});

test("forwards one trimmed visitor IP", () => {
  const ip = (headers: Record<string, string>) => backendHeaders(new Headers(headers))["X-Yatko-Client-IP"];
  expect(ip({ "x-forwarded-for": " 203.0.113.7 , 10.0.0.1" })).toBe("203.0.113.7");
  expect(ip({ "x-forwarded-for": "2001:db8::1" })).toBe("2001:db8::1");
  expect(ip({ "x-real-ip": "203.0.113.8" })).toBe("203.0.113.8");
  expect(ip({})).toBeUndefined();
  expect(ip({ "x-forwarded-for": " , 10.0.0.1" })).toBeUndefined();
});

test("search forwards the visitor and passes a 429 with Retry-After through", async () => {
  process.env.INTERNAL_API_SECRET = "s3cret";
  const upstream = spyOn(globalThis, "fetch").mockImplementation((async () =>
    Response.json({ error: "rate limit exceeded" }, { status: 429, headers: { "Retry-After": "17" } })) as unknown as typeof fetch);
  try {
    const res = await GET(new Request("https://yatko.app/api/search?q=zed", { headers: { "x-forwarded-for": "203.0.113.7" } }));
    expect(res.status).toBe(429);
    expect(res.headers.get("Retry-After")).toBe("17");
    expect(res.headers.get("Cache-Control")).toBe("no-store");
    const [target, init] = upstream.mock.calls[0]!;
    expect(String(target)).toBe(`${BACKEND_URL}/api/search?q=zed`);
    expect(init?.headers).toMatchObject({ "X-Yatko-Client-IP": "203.0.113.7", "X-Yatko-Internal-Secret": "s3cret" });

    upstream.mockImplementationOnce((async () => Response.json({ items: [] })) as unknown as typeof fetch);
    const ok = await GET(new Request("https://yatko.app/api/search?q=godot"));
    expect(ok.status).toBe(200);
    expect(ok.headers.get("Cache-Control")).toBe("private, max-age=300");

    isBot = true;
    expect((await GET(new Request("https://yatko.app/api/search?q=zed"))).status).toBe(403);
    expect(upstream).toHaveBeenCalledTimes(2);
  } finally {
    upstream.mockRestore();
  }
});
