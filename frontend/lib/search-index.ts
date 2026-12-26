import type { SearchItem } from "@/app/use-repo-search";

export type SearchIndexTuple = [owner: string, repo: string, stars: number, description: string];

export type IndexedRepo = SearchItem & {
  ownerLower: string;
  repoLower: string;
  slugLower: string;
};

const SEARCH_INDEX_URL = "/search-index.json";
const MAX_SUGGESTIONS = 8;

let loadedIndex: IndexedRepo[] | null = null;
let loadPromise: Promise<IndexedRepo[]> | null = null;

/** Parse compact [owner, repo, stars, description] tuples into pre-lowercased entries. */
export function parseSearchIndex(raw: unknown): IndexedRepo[] {
  if (!Array.isArray(raw)) return [];
  const entries: IndexedRepo[] = [];
  for (const row of raw) {
    if (!Array.isArray(row) || row.length < 4) continue;
    const [owner, repo, stars, description] = row;
    if (typeof owner !== "string" || typeof repo !== "string" || !owner || !repo) continue;
    const ownerLower = owner.toLowerCase();
    const repoLower = repo.toLowerCase();
    entries.push({
      owner,
      repo,
      stars: typeof stars === "number" && Number.isFinite(stars) ? stars : 0,
      description: typeof description === "string" ? description : "",
      avatar_url: "",
      ownerLower,
      repoLower,
      slugLower: `${ownerLower}/${repoLower}`,
    });
  }
  return entries;
}

/** Return the in-memory index if already fetched, or null if still loading. */
export function getLoadedSearchIndex(): IndexedRepo[] | null {
  return loadedIndex;
}

/**
 * Lazy-load /search-index.json once per page session. Never throws; a failed
 * or malformed response resolves to an empty list so live search still works.
 */
export function preloadSearchIndex(): Promise<IndexedRepo[]> {
  if (loadedIndex) return Promise.resolve(loadedIndex);
  if (loadPromise) return loadPromise;

  loadPromise = fetch(SEARCH_INDEX_URL)
    .then((res) => (res.ok ? res.json() : null))
    .then((data) => {
      const parsed = parseSearchIndex(data);
      // Only cache non-empty responses so a transient hiccup can retry later.
      if (parsed.length > 0) loadedIndex = parsed;
      else loadPromise = null;
      return parsed;
    })
    .catch(() => {
      loadPromise = null;
      return [];
    });
  return loadPromise;
}

/** Test helper to inject or clear the module-level index without network I/O. */
export function setSearchIndexForTests(entries: IndexedRepo[] | null) {
  loadedIndex = entries;
  loadPromise = null;
}

function matchRank(ownerLower: string, repoLower: string, query: string): number {
  const slash = query.indexOf("/");
  if (slash >= 0) {
    const owner = query.slice(0, slash);
    const repo = query.slice(slash + 1);
    if (!owner || !repo || ownerLower !== owner) return -1;
    if (repoLower === repo) return 0;
    if (repoLower.startsWith(repo)) return 1;
    if (repoLower.includes(repo)) return 2;
    return -1;
  }
  if (repoLower === query) return 0;
  if (ownerLower === query) return 1;
  if (repoLower.startsWith(query)) return 2;
  if (ownerLower.startsWith(query)) return 3;
  if (repoLower.includes(query)) return 4;
  return -1;
}

/**
 * Rank local catalog entries for a normalized query using the same precedence
 * as the Go backend: exact match -> owned by query -> prefix -> substring,
 * tie-broken by stars descending.
 */
export function querySearchIndex(
  entries: readonly IndexedRepo[],
  query: string,
  limit = MAX_SUGGESTIONS,
): { items: SearchItem[]; hasExactMatch: boolean } {
  if (!query || entries.length === 0) return { items: [], hasExactMatch: false };

  const scored: Array<{ rank: number; item: IndexedRepo }> = [];
  let hasExactMatch = false;

  for (const entry of entries) {
    const rank = matchRank(entry.ownerLower, entry.repoLower, query);
    if (rank < 0) continue;
    if (rank === 0) hasExactMatch = true;
    scored.push({ rank, item: entry });
  }

  scored.sort((a, b) => a.rank - b.rank || b.item.stars - a.item.stars);

  const items: SearchItem[] = [];
  for (let i = 0; i < scored.length && i < limit; i++) {
    const { owner, repo, description, stars, avatar_url } = scored[i]!.item;
    items.push({ owner, repo, description, stars, avatar_url });
  }
  return { items, hasExactMatch };
}

/**
 * Merge live GitHub results with instant local hits, preferring live metadata
 * (stars, avatar_url) when both contain the same repo, and re-ranking cleanly.
 */
export function mergeSearchItems(
  live: readonly SearchItem[],
  local: readonly SearchItem[],
  query: string,
  limit = MAX_SUGGESTIONS,
): SearchItem[] {
  const bySlug = new Map<string, SearchItem>();
  for (const item of live) {
    bySlug.set(`${item.owner}/${item.repo}`.toLowerCase(), item);
  }
  for (const item of local) {
    const key = `${item.owner}/${item.repo}`.toLowerCase();
    if (!bySlug.has(key)) bySlug.set(key, item);
  }

  const scored = [...bySlug.values()].map((item) => {
    const rank = matchRank(item.owner.toLowerCase(), item.repo.toLowerCase(), query);
    // Keep live GitHub hits even if GitHub matched loosely (rank -1 -> lowest tier).
    return { rank: rank < 0 ? 5 : rank, item };
  });
  scored.sort((a, b) => a.rank - b.rank || b.item.stars - a.item.stars);
  return scored.slice(0, limit).map((s) => s.item);
}
