import { describe, expect, test } from "bun:test";
import { mergeSearchItems, parseSearchIndex, querySearchIndex } from "./search-index";

describe("parseSearchIndex", () => {
  test("parses compact tuples and ignores invalid rows", () => {
    const parsed = parseSearchIndex([
      ["oven-sh", "bun", 78000, "Fast JS runtime"],
      ["bad"],
      [123, "nope", 5, ""],
      ["astral-sh", "uv", 52000, "Fast Python package manager"],
    ]);
    expect(parsed).toHaveLength(2);
    expect(parsed[0]).toMatchObject({
      owner: "oven-sh",
      repo: "bun",
      stars: 78000,
      description: "Fast JS runtime",
      ownerLower: "oven-sh",
      repoLower: "bun",
    });
  });

  test("returns empty for non-array payloads", () => {
    expect(parseSearchIndex({ items: [] })).toEqual([]);
    expect(parseSearchIndex(null)).toEqual([]);
  });
});

describe("querySearchIndex", () => {
  const index = parseSearchIndex([
    ["oven-sh", "bun", 78000, "JS runtime"],
    ["oven-sh", "setup-bun", 600, "GitHub Action"],
    ["bun", "dotfiles", 15, "User dotfiles"],
    ["godotengine", "godot", 95000, "Game engine"],
    ["godotengine", "godot-docs", 3000, "Docs"],
    ["someone", "my-godot-plugin", 400, "Plugin"],
  ]);

  test("ranks exact repo name before owned-by-query, prefix, and substring", () => {
    const res = querySearchIndex(index, "bun");
    expect(res.hasExactMatch).toBe(true);
    expect(res.items.map((i) => `${i.owner}/${i.repo}`)).toEqual([
      "oven-sh/bun",
      "bun/dotfiles",
      "oven-sh/setup-bun",
    ]);
  });

  test("ranks slug exact match before owner prefix matches", () => {
    const res = querySearchIndex(index, "godotengine/godot");
    expect(res.hasExactMatch).toBe(true);
    expect(res.items.map((i) => `${i.owner}/${i.repo}`)).toEqual([
      "godotengine/godot",
      "godotengine/godot-docs",
    ]);
  });

  test("ranks prefix before substring", () => {
    const res = querySearchIndex(index, "god");
    expect(res.hasExactMatch).toBe(false);
    expect(res.items.map((i) => `${i.owner}/${i.repo}`)).toEqual([
      "godotengine/godot",
      "godotengine/godot-docs",
      "someone/my-godot-plugin",
    ]);
  });
});

describe("mergeSearchItems", () => {
  test("dedupes case-insensitively, prefers live metadata, and preserves live-only hits", () => {
    const local = [
      { owner: "oven-sh", repo: "bun", description: "Old", stars: 70000, avatar_url: "" },
      { owner: "oven-sh", repo: "setup-bun", description: "Action", stars: 500, avatar_url: "" },
    ];
    const live = [
      { owner: "oven-sh", repo: "bun", description: "Fresh", stars: 82000, avatar_url: "https://a/1" },
      { owner: "acme", repo: "bun-cli", description: "Live only", stars: 90, avatar_url: "https://a/2" },
    ];

    const merged = mergeSearchItems(live, local, "bun");
    expect(merged.map((i) => `${i.owner}/${i.repo}`)).toEqual([
      "oven-sh/bun",
      "acme/bun-cli",
      "oven-sh/setup-bun",
    ]);
    expect(merged[0]?.stars).toBe(82000);
    expect(merged[0]?.avatar_url).toBe("https://a/1");
  });
});
