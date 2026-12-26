import { describe, expect, spyOn, test } from "bun:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { clipMarkdown } from "./clip-markdown";
import { isAllowedMarkdownImageSrc, RepoMarkdown, resolveRepoContentUrl, resolveSrcSet } from "./markdown";

const html = (children: string, refName?: string) =>
  renderToStaticMarkup(createElement(RepoMarkdown, { owner: "acme", repo: "app", refName, children }));

describe("isAllowedMarkdownImageSrc", () => {
  test("allows GitHub-controlled https hosts", () => {
    expect(isAllowedMarkdownImageSrc("https://raw.githubusercontent.com/o/r/HEAD/img.png")).toBe(
      true,
    );
    expect(
      isAllowedMarkdownImageSrc("https://user-images.githubusercontent.com/1/abc.png"),
    ).toBe(true);
    expect(isAllowedMarkdownImageSrc("https://camo.githubusercontent.com/abc")).toBe(true);
    expect(isAllowedMarkdownImageSrc("https://avatars.githubusercontent.com/u/1")).toBe(true);
    expect(isAllowedMarkdownImageSrc("https://github.com/user-attachments/assets/abc")).toBe(
      true,
    );
    expect(isAllowedMarkdownImageSrc("https://www.github.com/o/r/raw/main/x.png")).toBe(true);
  });

  test("rejects attacker and non-https hosts", () => {
    expect(isAllowedMarkdownImageSrc("https://evil.tld/px.gif")).toBe(false);
    expect(isAllowedMarkdownImageSrc("http://raw.githubusercontent.com/o/r/HEAD/x.png")).toBe(
      false,
    );
    expect(isAllowedMarkdownImageSrc("//evil.tld/px.gif")).toBe(false);
    expect(isAllowedMarkdownImageSrc("https://evilgithubusercontent.com/x.png")).toBe(false);
    expect(isAllowedMarkdownImageSrc("https://notgithub.com/x.png")).toBe(false);
    expect(isAllowedMarkdownImageSrc("data:image/png;base64,abc")).toBe(false);
    expect(isAllowedMarkdownImageSrc("/relative/path.png")).toBe(false);
  });
});

describe("resolveRepoContentUrl", () => {
  const repoRef = { owner: "acme", repo: "app", refName: "pkg@1/v1" };

  test("loads images from raw and opens links on github.com", () => {
    expect(resolveRepoContentUrl("docs/logo.png", repoRef, "image")).toBe(
      "https://raw.githubusercontent.com/acme/app/pkg%401/v1/docs/logo.png",
    );
    expect(resolveRepoContentUrl("docs/a.md#top", { owner: "acme", repo: "app" }, "link")).toBe(
      "https://github.com/acme/app/blob/HEAD/docs/a.md#top",
    );
  });

  test("treats a leading slash as the repo root and leaves other URLs alone", () => {
    expect(resolveRepoContentUrl("/assets/logo.png", { owner: "acme", repo: "app" }, "image")).toBe(
      "https://raw.githubusercontent.com/acme/app/HEAD/assets/logo.png",
    );
    for (const url of ["#usage", "https://x.dev/a", "//evil.tld/px.gif", "mailto:a@b.c"]) {
      expect(resolveRepoContentUrl(url, repoRef, "link")).toBe(url);
    }
    expect(resolveRepoContentUrl("javascript:alert(1)", repoRef, "link")).toBe("");
  });
});

describe("resolveSrcSet", () => {
  const resolve = (url: string) => resolveRepoContentUrl(url, { owner: "o", repo: "r" }, "image");

  test("rewrites relative candidates and drops foreign or malformed ones", () => {
    expect(resolveSrcSet("a.png, /b.png 2x,https://evil.tld/px.gif 3x, c.png 100h", resolve)).toBe(
      "https://raw.githubusercontent.com/o/r/HEAD/a.png, https://raw.githubusercontent.com/o/r/HEAD/b.png 2x",
    );
    expect(resolveSrcSet("//evil.tld/px.gif", resolve)).toBeUndefined();
    expect(resolveSrcSet(" , ", resolve)).toBeUndefined();
  });
});

describe("RepoMarkdown", () => {
  test("keeps dark-mode images and blocks tracking sources", () => {
    const out = html(
      '<picture><source media="(prefers-color-scheme: dark)" srcset="dark.png"><source srcset="https://evil.tld/px.gif"><img src="light.png"></picture>',
    );
    expect(out).toContain('srcSet="https://raw.githubusercontent.com/acme/app/HEAD/dark.png" media="(prefers-color-scheme: dark)"');
    expect(out).toContain('src="https://raw.githubusercontent.com/acme/app/HEAD/light.png"');
    expect(out).not.toContain("evil.tld");
  });

  test("gives one-line fences without a language a copy button, but not inline code", () => {
    const fence = html("```\nbrew install app\n```");
    expect(fence).toContain('aria-label="Copy code"');
    expect(fence).toContain("brew install app</code></pre>");
    expect(html("```sh\nls\n```")).toContain(">sh</span>");
    expect(html("run `ls` now")).toContain("<code>ls</code>");
    expect(html("run `ls` now")).not.toContain("Copy code");
    expect(html('<pre><a href="x.md">x</a></pre>')).toContain("blob/HEAD/x.md");
  });

  test("shows the escaped source when broken HTML crashes the parser", () => {
    const warn = spyOn(console, "warn").mockImplementation(() => {});
    try {
      const out = html("Hello <math><template>", "v1");
      expect(out).toContain("Hello &lt;math&gt;&lt;template&gt;");
      expect(out).toContain('href="https://github.com/acme/app/releases/tag/v1"');
      expect(warn).toHaveBeenCalledTimes(1);
    } finally {
      warn.mockRestore();
    }
  });
});

describe("clipMarkdown", () => {
  test("leaves short sources unchanged", () => {
    expect(clipMarkdown("hello", 100)).toBe("hello");
  });

  test("truncates oversized sources with an ellipsis marker", () => {
    const source = "a".repeat(50);
    expect(clipMarkdown(source, 20)).toBe(`${"a".repeat(20)}\n\n…\n`);
  });
});
