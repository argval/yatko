import { describe, expect, test } from "bun:test";
import {
  findChecksumAssets,
  parseChecksumText,
} from "./parse-checksums";
import type { Asset } from "./platform-utils";

const sha256 = "a".repeat(64);

function asset(name: string): Asset {
  return { name, browser_download_url: `https://example.com/${name}`, size: 1, download_count: 0 };
}

describe("findChecksumAssets", () => {
  test("keeps only files that can hold SHA256 values", () => {
    const wanted = ["SHA256SUMS", "tool.sha256", "tool.SHA256", "checksums.txt"];
    const others = ["SHA512SUMS", "checksums-sha-512.txt", "tool.md5", "tool.tar.gz"];
    expect(findChecksumAssets([...wanted, ...others].map(asset)).map((a) => a.name)).toEqual(wanted);
  });

  test("prefers SHA256 manifests, then sidecars, then generic manifests", () => {
    const assets = [
      asset("checksums.txt"),
      asset("app-linux.tar.gz.sha256"),
      asset("SHA512SUMS"),
      asset("SHA256SUMS"),
    ];
    expect(findChecksumAssets(assets).map((candidate) => candidate.name)).toEqual([
      "SHA256SUMS",
      "app-linux.tar.gz.sha256",
      "checksums.txt",
    ]);
  });

  test("returns no candidates when none match", () => {
    expect(findChecksumAssets([asset("app.zip")])).toEqual([]);
  });
});

describe("parseChecksumText", () => {
  test("parses GNU and BSD SHA256 manifests without losing filename spaces", () => {
    const text = `
${sha256}  app linux.tar.gz
${sha256} *app-darwin.zip
SHA256 (./nested/app.exe) = ${sha256}
${"b".repeat(128)}  app-with-sha512.tar.gz
ignored
`.trim();
    expect(parseChecksumText(text)).toEqual({
      "app linux.tar.gz": sha256,
      "app-darwin.zip": sha256,
      "nested/app.exe": sha256,
    });
  });

  test("uses a standalone SHA256 only for a named sidecar", () => {
    expect(parseChecksumText(sha256, "app-linux.tar.gz")).toEqual({
      "app-linux.tar.gz": sha256,
    });
    expect(parseChecksumText(sha256)).toEqual({});
  });

  test("empty input yields empty map", () => {
    expect(parseChecksumText("")).toEqual({});
  });
});
