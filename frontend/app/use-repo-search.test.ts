import { describe, expect, test } from "bun:test";
import {
  goTarget,
  initialSearch,
  matchesQuery,
  normalizeSearchQuery,
  parseInput,
  searchReducer,
  type SearchEvent,
  type SearchItem,
} from "./use-repo-search";

describe("parseInput", () => {
  test("extracts owner/repo from GitHub URLs", () => {
    expect(parseInput("https://github.com/astral-sh/uv")).toEqual({
      owner: "astral-sh",
      repo: "uv",
    });
    expect(parseInput("https://github.com/facebook/react-native")).toEqual({
      owner: "facebook",
      repo: "react-native",
    });
    expect(parseInput("github.com/astral-sh/uv")).toEqual({
      owner: "astral-sh",
      repo: "uv",
    });
  });

  test("parses plain owner/repo slugs", () => {
    expect(parseInput("astral-sh/uv")).toEqual({ owner: "astral-sh", repo: "uv" });
    expect(parseInput("facebook/react-native")).toEqual({
      owner: "facebook",
      repo: "react-native",
    });
  });

  test("rejects owners that GitHub cannot have", () => {
    expect(parseInput("bad_owner/repo")).toBeNull();
    expect(parseInput("https://github.com/a.b/repo")).toBeNull();
    expect(parseInput("vercel/next.js.git")).toEqual({ owner: "vercel", repo: "next.js" });
  });

  test("returns null for keyword searches", () => {
    expect(parseInput("uv")).toBeNull();
    expect(parseInput("react-native")).toBeNull();
    expect(parseInput("github.com/oven-sh")).toBeNull();
    expect(parseInput("")).toBeNull();
  });
});

describe("normalizeSearchQuery", () => {
  test("collapses pasted repo URLs to owner/repo", () => {
    expect(normalizeSearchQuery("https://github.com/astral-sh/uv")).toBe("astral-sh/uv");
    expect(normalizeSearchQuery("https://github.com/facebook/react-native")).toBe(
      "facebook/react-native",
    );
  });

  test("collapses owner-only URLs to bare login", () => {
    expect(normalizeSearchQuery("https://github.com/oven-sh")).toBe("oven-sh");
    expect(normalizeSearchQuery("https://github.com/oven-sh/")).toBe("oven-sh");
    expect(normalizeSearchQuery("github.com/cli")).toBe("cli");
  });

  test("keeps bare dashed tokens as-is", () => {
    expect(normalizeSearchQuery("react-native")).toBe("react-native");
    expect(normalizeSearchQuery("oven-sh")).toBe("oven-sh");
    expect(normalizeSearchQuery("setup-uv")).toBe("setup-uv");
  });

  test("strips legacy owner: sentinel", () => {
    expect(normalizeSearchQuery("owner:oven-sh")).toBe("oven-sh");
  });
});

describe("matchesQuery", () => {
  const uv: SearchItem = {
    owner: "astral-sh",
    repo: "uv",
    description: "",
    stars: 1,
    avatar_url: "",
  };
  const setup: SearchItem = {
    owner: "astral-sh",
    repo: "setup-uv",
    description: "",
    stars: 1,
    avatar_url: "",
  };
  const rn: SearchItem = {
    owner: "facebook",
    repo: "react-native",
    description: "",
    stars: 1,
    avatar_url: "",
  };

  test("slug queries use owner match + repo prefix", () => {
    expect(matchesQuery(uv, "astral-sh/uv")).toBe(true);
    expect(matchesQuery(setup, "astral-sh/uv")).toBe(false);
    expect(matchesQuery(rn, "facebook/react-native")).toBe(true);
    expect(matchesQuery(rn, "facebook/react")).toBe(true);
  });

  test("bare tokens match owner or repo substring", () => {
    expect(matchesQuery(rn, "react-native")).toBe(true);
    expect(matchesQuery(setup, "setup-uv")).toBe(true);
    expect(matchesQuery(uv, "astral-sh")).toBe(true);
    expect(matchesQuery(rn, "astral-sh")).toBe(false);
  });
});

describe("searchReducer", () => {
  const item = (owner: string, repo: string): SearchItem => ({ owner, repo, description: "", stars: 1, avatar_url: "" });
  const zed = item("zed-industries", "zed");
  const zod = item("colinhacks", "zod");
  const run = (...events: SearchEvent[]) => events.reduce(searchReducer, initialSearch);

  test("moves from loading to results, empty or error", () => {
    const loading: SearchEvent = { type: "searching", query: "zed" };
    expect(run(loading).result).toEqual({ status: "loading", items: [] });
    expect(run(loading, { type: "found", items: [zed] }).result).toEqual({ status: "results", items: [zed] });
    expect(run(loading, { type: "found", items: [] }).result).toEqual({ status: "empty" });
    expect(run(loading, { type: "failed", message: "Too many" }).result).toEqual({ status: "error", items: [], message: "Too many" });
    expect(run(loading, { type: "found", items: [zed] }, { type: "cleared" })).toEqual(initialSearch);
  });

  test("keeps only matching earlier results while the next query loads or fails", () => {
    const typedOn: SearchEvent[] = [{ type: "found", items: [zed, zod] }, { type: "highlighted", index: 1 }, { type: "searching", query: "zed" }];
    expect(run(...typedOn)).toMatchObject({ result: { status: "loading", items: [zed] }, activeIndex: -1 });
    expect(run(...typedOn, { type: "failed", message: "x" }).result).toMatchObject({ status: "error", items: [zed] });
  });

  test("a late reply does not reopen a dismissed list, but typing does", () => {
    const dismissed: SearchEvent[] = [{ type: "searching", query: "zed" }, { type: "dismissed" }];
    expect(run(...dismissed, { type: "found", items: [zed] }).dismissed).toBe(true);
    expect(run(...dismissed, { type: "failed", message: "x" }).dismissed).toBe(true);
    expect(run(...dismissed, { type: "searching", query: "zed " }).dismissed).toBe(false);
    expect(run(...dismissed, { type: "reopened" }).dismissed).toBe(false);
  });

  test("Go opens the highlight, then a typed slug, then the first result", () => {
    const results = run({ type: "found", items: [zed, zod] });
    expect(goTarget(results, "z")).toBe(zed);
    expect(goTarget(results, "acme/tool")).toEqual({ owner: "acme", repo: "tool" });
    expect(goTarget(searchReducer(results, { type: "highlighted", index: 1 }), "acme/tool")).toBe(zod);
  });

  test("Go never opens an earlier query automatically", () => {
    const loading = run({ type: "found", items: [zed] }, { type: "searching", query: "ed" });
    expect(goTarget(loading, "ed")).toBeNull();
    expect(goTarget(searchReducer(loading, { type: "failed", message: "offline" }), "ed")).toBeNull();
    expect(goTarget(searchReducer(loading, { type: "highlighted", index: 0 }), "ed")).toBe(zed);
  });

  test("Go without a target asks for input", () => {
    expect(goTarget(initialSearch, "z")).toBeNull();
    expect(run({ type: "reopened" }).result).toEqual({ status: "idle", hint: true });
  });

  test("instant local matches enter refining and can be opened immediately with Go", () => {
    const refining = run({ type: "searching", query: "zed", instant: [zed] });
    expect(refining.result).toEqual({ status: "refining", items: [zed] });
    expect(goTarget(refining, "zed")).toBe(zed);
    expect(searchReducer(refining, { type: "failed", message: "offline" }).result).toEqual({
      status: "error",
      items: [zed],
      message: "offline",
    });
  });
});
