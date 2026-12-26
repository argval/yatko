import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import ReleaseError from "@/app/p/[owner]/[repo]/error";
import { expect, test } from "bun:test";
import { githubUrlForPath } from "./load-error";

test("links the failed page to its GitHub releases", () => {
  expect(githubUrlForPath("/vercel/next.js")).toBe("https://github.com/vercel/next.js/releases");
  expect(githubUrlForPath("/p/acme/tool/pkg/v1")).toBe("https://github.com/acme/tool/releases");
});

test("falls back to GitHub for pages without a repo", () => {
  for (const path of ["/", "/privacy", "/p/", "/a_b/x", "/@evil/..%2F"]) {
    expect(githubUrlForPath(path)).toBe("https://github.com");
  }
});

test("the release error boundary offers recovery after a server failure", () => {
  const html = renderToStaticMarkup(createElement(ReleaseError));
  expect(html).toContain("Try again");
  expect(html).toContain("Open GitHub");
});
