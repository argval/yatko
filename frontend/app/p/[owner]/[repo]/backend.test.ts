import { afterEach, describe, expect, mock, test } from "bun:test";
import type { Asset } from "./platform-utils";

mock.module("server-only", () => ({}));
// Counts how often a page asked for the short lifetime of incomplete pages.
let shortened = 0;
mock.module("next/cache", () => ({ unstable_cache: () => async () => { shortened++; } }));
process.env.INTERNAL_API_SECRET = "s3cret";
const { getChecksums, getReadme, getRelease } = await import("./backend");

const sha256 = "a".repeat(64);
const linuxSha256 = "b".repeat(64);
const originalFetch = globalThis.fetch;

function asset(name: string): Asset {
  return { name, browser_download_url: `https://example.com/${name}`, size: 1, download_count: 0 };
}

afterEach(() => {
  globalThis.fetch = originalFetch;
  shortened = 0;
});

/** Answer every request the same way and record what was asked. */
function answer(respond: () => Response) {
  const calls: { url: string; headers: Headers }[] = [];
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    calls.push({ url: input.toString(), headers: new Headers(init?.headers) });
    return respond();
  }) as typeof fetch;
  return calls;
}

describe("getRelease", () => {
  test("throws on temporary failures so Next keeps the last good page", async () => {
    for (const status of [429, 500, 502, 503]) {
      answer(() => Response.json({ error: "x" }, { status }));
      await expect(getRelease("o", "r")).rejects.toThrow(String(status));
    }
    globalThis.fetch = (async () => { throw new TypeError("fetch failed"); }) as unknown as typeof fetch;
    await expect(getRelease("o", "r")).rejects.toThrow("fetch failed");
    // A 404 that is not the backend's own JSON comes from the platform.
    answer(() => new Response("404 page not found", { status: 404 }));
    await expect(getRelease("o", "r")).rejects.toThrow();
  });

  test("says what is missing", async () => {
    answer(() => Response.json({ error: "not found" }, { status: 404 }));
    expect(await getRelease("o", "r")).toEqual({ ok: false, reason: "repo" });
    answer(() => Response.json({ reason: "no_releases" }, { status: 404 }));
    expect(await getRelease("o", "r")).toEqual({ ok: false, reason: "releases" });
    expect(await getRelease("o", "r", "v9")).toEqual({ ok: false, reason: "version" });
    answer(() => Response.json({ error: "forbidden" }, { status: 403 }));
    expect(await getRelease("o", "r")).toEqual({ ok: false, reason: "forbidden" });
  });

  test("encodes the tag and identifies the caller", async () => {
    const calls = answer(() => Response.json({ tag_name: "t" }));
    await getRelease("o", "r", "@scope/pkg@1.0+a%");
    expect(calls[0]!.url).toEndWith("/api/release/o/r/%40scope/pkg%401.0%2Ba%25");
    expect(calls[0]!.headers.get("X-Yatko-Internal-Secret")).toBe("s3cret");
  });
});

test("optional data reports a failure instead of looking empty", async () => {
  answer(() => new Response(null, { status: 502 }));
  await expect(getReadme("o", "r")).rejects.toThrow("502");
});

describe("getChecksums", () => {
  test("merges SHA256 manifests and sidecars for release assets only", async () => {
    globalThis.fetch = (async (input: string | URL | Request) => {
      const url = input.toString();
      if (url.endsWith("SHA256SUMS")) return new Response(`${sha256}  app-macos.zip`);
      if (url.endsWith("app-linux.tar.gz.sha256")) return new Response(linuxSha256);
      return new Response(null, { status: 404 });
    }) as typeof fetch;

    const checksums = await getChecksums([
      asset("app-macos.zip"),
      asset("app-linux.tar.gz"),
      asset("SHA256SUMS"),
      asset("app-linux.tar.gz.sha256"),
      asset("SHA512SUMS"),
    ]);

    expect(checksums).toEqual({
      "app-macos.zip": sha256,
      "app-linux.tar.gz": linuxSha256,
    });
  });

  test("uses GitHub digests without downloading checksum files", async () => {
    const calls = answer(() => new Response(null, { status: 500 }));
    const assets = [{ ...asset("app-macos.zip"), digest: `sha256:${sha256}` }, asset("SHA256SUMS")];
    expect(await getChecksums(assets)).toEqual({ "app-macos.zip": sha256 });
    expect(calls).toHaveLength(0);
  });

  test("keeps digests when a checksum file fails, and never sends it the secret", async () => {
    const calls = answer(() => new Response(null, { status: 500 }));
    const assets = [{ ...asset("app-macos.zip"), digest: `sha256:${sha256}` }, asset("app-linux.tar.gz"), asset("SHA256SUMS")];
    expect(await getChecksums(assets)).toEqual({ "app-macos.zip": sha256 });
    expect(shortened).toBe(1);
    expect(calls).toHaveLength(1);
    expect([...calls[0]!.headers.keys()]).toEqual([]);
  });
});
