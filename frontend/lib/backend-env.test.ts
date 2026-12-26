import { afterEach, beforeEach, expect, mock, spyOn, test } from "bun:test";

mock.module("server-only", () => ({}));
let isBot = false;
mock.module("botid/server", () => ({ checkBotId: async () => ({ isBot }) }));
const { backendHeaders, BACKEND_URL } = await import("./backend-env");
const { GET } = await import("../app/api/search/route");

const savedSecret = process.env.INTERNAL_API_SECRET;
beforeEach(() => { delete process.env.INTERNAL_API_SECRET; });
afterEach(() => {
  isBot = false;
  if (savedSecret === undefined) delete process.env.INTERNAL_API_SECRET;
  else process.env.INTERNAL_API_SECRET = savedSecret;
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
    const [target, init] = upstream.mock.calls[0]!;
    expect(String(target)).toBe(`${BACKEND_URL}/api/search?q=zed`);
    expect(init?.headers).toMatchObject({ "X-Yatko-Client-IP": "203.0.113.7", "X-Yatko-Internal-Secret": "s3cret" });

    isBot = true;
    expect((await GET(new Request("https://yatko.app/api/search?q=zed"))).status).toBe(403);
    expect(upstream).toHaveBeenCalledTimes(1);
  } finally {
    upstream.mockRestore();
  }
});
