import { describe, expect, test } from "bun:test";
import { downloadCta } from "./download-cta";
import type { Asset } from "./platform-utils";

const apk: Asset = {
  name: "termux.apk",
  browser_download_url: "https://example.com/termux.apk",
  size: 1024,
  download_count: 10,
};

const githubUrl = "https://github.com/termux/termux-app/releases/tag/v0.118.0";

describe("downloadCta", () => {
  test("points at /dl before the pick returns, without promising a platform build", () => {
    expect(
      downloadCta({
        platform: "android",
        arch: "arm64",
        tagName: "v0.118.0",
        primaryAsset: undefined,
        hasAssets: true,
        owner: "termux",
        repo: "termux-app",
        githubUrl,
      }),
    ).toEqual({
      href: "/dl/termux/termux-app/v0.118.0?platform=android&arch=arm64",
      label: "Finding your download…",
      external: false,
    });
  });

  test("pins the confirmed filename while Go rechecks compatibility", () => {
    expect(
      downloadCta({
        platform: "android",
        arch: "arm64",
        tagName: "v0.118.0",
        primaryAsset: apk,
        hasAssets: true,
        owner: "termux",
        repo: "termux-app",
        githubUrl,
      }),
    ).toEqual({
      href: "/dl/termux/termux-app/v0.118.0?platform=android&arch=arm64&asset=termux.apk",
      label: "Download for Android",
      external: false,
    });
  });

  test("does not claim a platform download when Go abstains", () => {
    expect(
      downloadCta({
        platform: "ios",
        arch: "arm64",
        tagName: "v0.118.0",
        primaryAsset: null,
        hasAssets: true,
        owner: "termux",
        repo: "termux-app",
        githubUrl,
      }),
    ).toEqual({
      href: "#downloads",
      label: "See all downloads",
      external: false,
    });
  });

  test("keeps /dl active with a neutral label when the picker fails", () => {
    expect(
      downloadCta({
        platform: "linux",
        arch: "",
        tagName: "pkg/v1",
        primaryAsset: null,
        pickFailed: true,
        hasAssets: true,
        owner: "termux",
        repo: "termux-app",
        githubUrl,
      }),
    ).toEqual({
      href: "/dl/termux/termux-app/pkg/v1?platform=linux&arch=unknown",
      label: "Download",
      external: false,
    });
  });

  test("falls back to GitHub when the release has no assets", () => {
    expect(
      downloadCta({
        platform: "ios",
        arch: "arm64",
        tagName: "v0.118.0",
        primaryAsset: null,
        hasAssets: false,
        owner: "termux",
        repo: "termux-app",
        githubUrl,
      }),
    ).toEqual({
      href: githubUrl,
      label: "View Release on GitHub",
      external: true,
    });
  });
});
