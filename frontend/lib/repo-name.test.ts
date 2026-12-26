import { expect, test } from "bun:test";
import { getPathMatch } from "next/dist/shared/lib/router/utils/path-match";
import { REPO_NAME_RE, REPO_OWNER_RE, REPO_ROUTE } from "./repo-name";

const matchRoute = getPathMatch(REPO_ROUTE);

test("routes real repos, including dotted names and old owners", () => {
  for (const [owner, repo] of [["vercel", "next.js"], ["Seldaek", "monolog.php"], ["node-", "x"], ["a".repeat(39), "_x-1"], ["wp-admin", "index.php"], ["wp-cli", "wp-cli"]]) {
    expect(matchRoute(`/${owner}/${repo}`)).toEqual({ owner, repo });
    expect(REPO_OWNER_RE.test(owner!) && REPO_NAME_RE.test(repo!)).toBe(true);
  }
});

test("rejects names GitHub cannot have and known scanner paths", () => {
  for (const path of ["/a_b/x", "/.git/config", "/a--b/x", "/-a/x", `/${"a".repeat(40)}/x`, "/a/b%20c", "/wp-content/setup.php", "/wp-includes/x", "/cgi-bin/luci", "/wp-admin/install.php"]) {
    expect(matchRoute(path)).toBe(false);
  }
});
