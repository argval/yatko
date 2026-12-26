#!/usr/bin/env bun
/**
 * Builds frontend/public/search-index.json: a compact list of popular GitHub
 * repositories that publish downloadable release assets.
 *
 * Usage:
 *   GITHUB_TOKEN=... bun run scripts/build-search-index.ts
 *   # or locally with `gh` logged in (token is read from `gh auth token`).
 */
import { execSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import { resolve } from "node:path";

export type SearchIndexTuple = [owner: string, repo: string, stars: number, description: string];

const MAX_REPOS = 2500;
const MAX_DESC_LEN = 120;
const REQUEST_SPACING_MS = 2200; // Stay strictly under GitHub's 30/min search cap.
const OUTPUT_PATH = resolve(import.meta.dir, "../frontend/public/search-index.json");

// Star bands stay under GitHub's 1,000-result cap per search query.
const SEARCH_QUERIES = [
  "stars:>=50000 archived:false fork:false sort:stars-desc",
  "stars:25000..49999 archived:false fork:false sort:stars-desc",
  "stars:15000..24999 archived:false fork:false sort:stars-desc",
  "stars:10000..14999 archived:false fork:false sort:stars-desc",
  "stars:7000..9999 archived:false fork:false sort:stars-desc",
  "stars:5000..6999 archived:false fork:false sort:stars-desc",
  "stars:3500..4999 archived:false fork:false sort:stars-desc",
  "stars:2500..3499 archived:false fork:false sort:stars-desc",
];

// Always seed homepage examples even if star bands shift.
const PINNED_REPOS: [string, string][] = [
  ["godotengine", "godot"],
  ["zed-industries", "zed"],
  ["logseq", "logseq"],
  ["audacity", "audacity"],
];

const GRAPHQL_SEARCH = `
query SearchRepos($q: String!, $after: String) {
  search(query: $q, type: REPOSITORY, first: 100, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {
      ... on Repository {
        name
        isArchived
        stargazerCount
        description
        owner { login }
        latestRelease {
          releaseAssets(first: 1) { totalCount }
        }
      }
    }
  }
}
`;

const GRAPHQL_REPO = `
query SingleRepo($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    name
    isArchived
    stargazerCount
    description
    owner { login }
    latestRelease {
      releaseAssets(first: 1) { totalCount }
    }
  }
}
`;

type RepoNode = {
  name?: string;
  isArchived?: boolean;
  stargazerCount?: number;
  description?: string | null;
  owner?: { login?: string };
  latestRelease?: { releaseAssets?: { totalCount?: number } } | null;
};

function getToken(): string {
  const fromEnv = process.env.GITHUB_TOKEN?.trim();
  if (fromEnv) return fromEnv;
  try {
    return execSync("gh auth token", { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();
  } catch {
    throw new Error("GITHUB_TOKEN is unset and `gh auth token` failed.");
  }
}

function cleanDescription(raw: string | null | undefined): string {
  if (!raw) return "";
  const collapsed = raw.replace(/\s+/g, " ").trim();
  if (collapsed.length <= MAX_DESC_LEN) return collapsed;
  return `${collapsed.slice(0, MAX_DESC_LEN - 1).trimEnd()}…`;
}

function hasDownloadableRelease(node: RepoNode): boolean {
  return (node.latestRelease?.releaseAssets?.totalCount ?? 0) > 0;
}

async function graphql<T>(token: string, query: string, variables: Record<string, unknown>): Promise<T> {
  for (let attempt = 1; attempt <= 5; attempt++) {
    try {
      const res = await fetch("https://api.github.com/graphql", {
        method: "POST",
        headers: {
          Authorization: `Bearer ${token}`,
          "Content-Type": "application/json",
          "User-Agent": "Yatko-Index-Builder/1.0",
        },
        body: JSON.stringify({ query, variables }),
        signal: AbortSignal.timeout(25_000),
      });
      if (res.ok) {
        const json = (await res.json()) as { data?: T; errors?: Array<{ message: string }> };
        if (json.data) return json.data;
        throw new Error(`GraphQL errors: ${json.errors?.map((e) => e.message).join("; ") ?? "unknown"}`);
      }
      if ((res.status === 403 || res.status === 429) && attempt < 5) {
        const retrySec = Number(res.headers.get("retry-after"));
        const waitMs = Number.isFinite(retrySec) && retrySec > 0 ? retrySec * 1000 : 35_000 * attempt;
        console.warn(`[index] rate limited (${res.status}), waiting ${Math.round(waitMs / 1000)}s...`);
        await Bun.sleep(waitMs);
        continue;
      }
      if ((res.status === 502 || res.status === 503 || res.status === 504) && attempt < 5) {
        await Bun.sleep(attempt * 3000);
        continue;
      }
      throw new Error(`GitHub GraphQL HTTP ${res.status}: ${await res.text()}`);
    } catch (err) {
      if (attempt < 5 && err instanceof Error && (err.name === "TimeoutError" || err.name === "AbortError")) {
        await Bun.sleep(attempt * 3000);
        continue;
      }
      throw err;
    }
  }
  throw new Error("GraphQL request failed after retries");
}

async function main() {
  const token = getToken();
  const bySlug = new Map<string, SearchIndexTuple>();

  const addNode = (node: RepoNode | null | undefined, requireAssets: boolean) => {
    if (!node || node.isArchived) return;
    const owner = node.owner?.login?.trim();
    const repo = node.name?.trim();
    if (!owner || !repo) return;
    if (requireAssets && !hasDownloadableRelease(node)) return;
    const key = `${owner}/${repo}`.toLowerCase();
    const tuple: SearchIndexTuple = [owner, repo, node.stargazerCount ?? 0, cleanDescription(node.description)];
    const prev = bySlug.get(key);
    if (!prev || tuple[2] > prev[2]) bySlug.set(key, tuple);
  };

  for (const q of SEARCH_QUERIES) {
    if (bySlug.size >= MAX_REPOS) break;
    let cursor: string | null = null;
    for (let page = 0; page < 10; page++) {
      if (bySlug.size >= MAX_REPOS) break;
      const data = await graphql<{
        search: {
          pageInfo: { hasNextPage: boolean; endCursor: string | null };
          nodes: RepoNode[];
        };
      }>(token, GRAPHQL_SEARCH, { q, after: cursor });
      for (const node of data.search.nodes) addNode(node, true);
      if (!data.search.pageInfo.hasNextPage || !data.search.pageInfo.endCursor) break;
      cursor = data.search.pageInfo.endCursor;
      await Bun.sleep(REQUEST_SPACING_MS);
    }
    console.log(`[index] ${q} -> total collected: ${bySlug.size}`);
    await Bun.sleep(REQUEST_SPACING_MS);
  }

  for (const [owner, name] of PINNED_REPOS) {
    const key = `${owner}/${name}`.toLowerCase();
    if (bySlug.has(key)) continue;
    const data = await graphql<{ repository: RepoNode | null }>(token, GRAPHQL_REPO, { owner, name });
    addNode(data.repository, false);
  }

  const rows = [...bySlug.values()]
    .sort((a, b) => b[2] - a[2] || a[0].localeCompare(b[0]) || a[1].localeCompare(b[1]))
    .slice(0, MAX_REPOS);

  const json = JSON.stringify(rows);
  writeFileSync(OUTPUT_PATH, json);
  console.log(`[index] wrote ${rows.length} repos (${(json.length / 1024).toFixed(1)} KB) to ${OUTPUT_PATH}`);
}

await main();
