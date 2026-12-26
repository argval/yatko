"use client";

import {
  useEffect,
  useId,
  useReducer,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
} from "react";
import { useRouter } from "next/navigation";
import { REPO_NAME_RE, REPO_OWNER_RE } from "@/lib/repo-name";
import {
  getLoadedSearchIndex,
  mergeSearchItems,
  preloadSearchIndex,
  querySearchIndex,
} from "@/lib/search-index";

export type SearchItem = {
  owner: string;
  repo: string;
  description: string;
  stars: number;
  avatar_url: string;
};

// Fast fallback debounce when the local catalog has no matches; longer pause
// when instant local matches are already shown so rapid typing avoids wasting
// GitHub Search quota on intermediate prefixes.
const SEARCH_DEBOUNCE_MS = 100;
const REFINE_DEBOUNCE_MS = 280;
const SEARCH_MIN_LEN = 2;
const CLIENT_CACHE_MAX = 40;
/** Delay idle background loading of /search-index.json so initial paint stays free. */
const IDLE_INDEX_LOAD_MS = 1200;
/** A release page costs several backend calls, so wait until typing stops. */
const TYPED_PREFETCH_DELAY_MS = 400;

/**
 * What the search shows. `loading` holds filtered leftovers from an earlier
 * query; `refining` holds fresh instant matches from the local catalog while
 * live GitHub search augments them in the background. Transitions:
 *   idle → loading | refining → results | empty | error, and any state → loading | refining | idle.
 */
export type SearchResult =
  | { status: "idle"; hint: boolean }
  | { status: "loading"; items: SearchItem[] }
  | { status: "refining"; items: SearchItem[] }
  | { status: "results"; items: SearchItem[] }
  | { status: "empty" }
  | { status: "error"; items: SearchItem[]; message: string };

export type SearchState = {
  result: SearchResult;
  /** Closed with Escape or blur. A late reply must not reopen the list. */
  dismissed: boolean;
  activeIndex: number;
};

export type SearchEvent =
  | { type: "cleared" }
  | { type: "searching"; query: string; instant?: SearchItem[]; cached?: SearchItem[] }
  | { type: "found"; items: SearchItem[] }
  | { type: "failed"; message: string }
  | { type: "dismissed" }
  | { type: "reopened" }
  | { type: "highlighted"; index: number };

export const initialSearch: SearchState = { result: { status: "idle", hint: false }, dismissed: false, activeIndex: -1 };

export function searchItems(result: SearchResult): SearchItem[] {
  return "items" in result ? result.items : [];
}

/** Typing (cleared, searching) opens the list again. Replies never do. */
export function searchReducer(state: SearchState, event: SearchEvent): SearchState {
  switch (event.type) {
    case "cleared":
      return initialSearch;
    case "searching":
      if (event.instant && event.instant.length > 0) {
        return {
          result: { status: "refining", items: event.instant },
          dismissed: false,
          activeIndex: -1,
        };
      }
      return {
        result: {
          status: "loading",
          items: event.cached ?? searchItems(state.result).filter((item) => matchesQuery(item, event.query)),
        },
        dismissed: false,
        activeIndex: -1,
      };
    case "found":
      return {
        ...state,
        result: event.items.length > 0 ? { status: "results", items: event.items } : { status: "empty" },
        activeIndex: -1,
      };
    case "failed":
      return { ...state, result: { status: "error", items: searchItems(state.result), message: event.message } };
    case "dismissed":
      return { ...state, dismissed: true, activeIndex: -1 };
    case "reopened":
      return {
        ...state,
        dismissed: false,
        result: state.result.status === "idle" ? { status: "idle", hint: true } : state.result,
      };
    case "highlighted":
      return { ...state, activeIndex: event.index };
  }
}

/** Where Go leads: the highlighted row, then a typed owner/repo, then the first current result. */
export function goTarget(state: SearchState, input: string): { owner: string; repo: string } | null {
  const items = searchItems(state.result);
  const canOpenFirst = state.result.status === "results" || state.result.status === "refining";
  return items[state.activeIndex] ?? parseInput(input) ?? (canOpenFirst ? items[0] ?? null : null);
}

function errorMessage(status?: number): string {
  if (status === 429) return "Too many searches. Wait a moment, or type owner/repo and press Go.";
  return "Search is not available right now. Type owner/repo and press Go.";
}

const GITHUB_REPO_URL_RE =
  /^(?:https?:\/\/)?(?:www\.)?github\.com\/([a-zA-Z0-9._-]+)\/([a-zA-Z0-9._-]+)/i;
const GITHUB_OWNER_URL_RE =
  /^(?:https?:\/\/)?(?:www\.)?github\.com\/([a-zA-Z0-9._-]+)\/?$/i;
const OWNER_REPO_RE = /^([a-zA-Z0-9._-]+)\/([a-zA-Z0-9._-]+)\/?$/;

/** Extract owner/repo from a slug or pasted GitHub URL. */
export function parseInput(value: string): { owner: string; repo: string } | null {
  const trimmed = value.trim();
  if (!trimmed) return null;

  // Bare github.com/owner (no repo) is not a slug — leave it for normalizeSearchQuery.
  if (GITHUB_OWNER_URL_RE.test(trimmed)) return null;

  const match = trimmed.match(GITHUB_REPO_URL_RE) ?? trimmed.match(OWNER_REPO_RE);
  const owner = match?.[1] ?? "";
  const repo = match?.[2]?.replace(/\.git$/i, "") ?? "";
  // The same rule as the release page route, so Go never leads to a bare 404.
  return REPO_OWNER_RE.test(owner) && REPO_NAME_RE.test(repo) ? { owner, repo } : null;
}

/** Stable autocomplete query: trim, lowercase, collapse GitHub URLs. */
export function normalizeSearchQuery(q: string) {
  const trimmed = q.trim();
  const ownerOnly = trimmed.match(GITHUB_OWNER_URL_RE);
  // Owner URL → bare login (same as typing the owner; backend dual-searches).
  if (ownerOnly?.[1]) return ownerOnly[1].toLowerCase();
  const parsed = parseInput(q);
  if (parsed) return `${parsed.owner}/${parsed.repo}`.toLowerCase();
  const lower = trimmed.toLowerCase().replace(/\/$/, "");
  // Legacy sentinel from older clients → bare login.
  if (lower.startsWith("owner:")) {
    const owner = lower.slice("owner:".length);
    if (owner) return owner;
  }
  return lower;
}

/** Keep prior results only while they still match the typed query. */
export function matchesQuery(item: SearchItem, q: string): boolean {
  const slash = q.indexOf("/");
  if (slash >= 0) {
    const owner = q.slice(0, slash);
    const repo = q.slice(slash + 1);
    if (!owner || !repo) return false;
    if (item.owner.toLowerCase() !== owner) return false;
    return item.repo.toLowerCase().startsWith(repo);
  }
  const slug = `${item.owner}/${item.repo}`.toLowerCase();
  return slug.includes(q) || item.repo.toLowerCase().includes(q) || item.owner.toLowerCase().includes(q);
}

/** Filter all session-cached items matching q so backspacing or refining reuses prior replies. */
function cachedPrefixMatches(cache: Map<string, SearchItem[]>, current: SearchItem[], q: string): SearchItem[] {
  const seen = new Set<string>();
  const matches: SearchItem[] = [];
  const add = (item: SearchItem) => {
    if (!matchesQuery(item, q)) return;
    const key = `${item.owner}/${item.repo}`.toLowerCase();
    if (seen.has(key)) return;
    seen.add(key);
    matches.push(item);
  };
  for (const item of current) add(item);
  for (const list of cache.values()) {
    for (const item of list) add(item);
  }
  return matches.slice(0, 8);
}

export function useRepoSearch(onNavigate: (owner: string, repo: string) => void) {
  const [input, setInput] = useState("");
  const [search, dispatch] = useReducer(searchReducer, initialSearch);
  const router = useRouter();
  const listId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const blurTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const searchTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const cacheRef = useRef<Map<string, SearchItem[]>>(new Map());
  const warmedRef = useRef(false);

  // Preload the compact popular-repos catalog once the homepage is idle so the
  // first keystroke can answer locally in <5ms without slowing initial paint.
  useEffect(() => {
    const timer = setTimeout(() => {
      void preloadSearchIndex();
    }, IDLE_INDEX_LOAD_MS);
    return () => clearTimeout(timer);
  }, []);

  function warmBackendOnce() {
    if (warmedRef.current) return;
    warmedRef.current = true;
    void preloadSearchIndex();
    // Wake a cold Go container while the user starts typing.
    void fetch("/health").catch(() => {});
  }

  function cacheSet(query: string, items: SearchItem[]) {
    // Don't persist empty hits — the next attempt should ask the network again.
    if (items.length === 0) return;
    const cache = cacheRef.current;
    if (cache.has(query)) cache.delete(query);
    cache.set(query, items);
    while (cache.size > CLIENT_CACHE_MAX) {
      const oldest = cache.keys().next().value;
      if (oldest === undefined) break;
      cache.delete(oldest);
    }
  }

  // Prefetch only the row the user is about to open (highlighted, or an
  // explicit owner/repo paste). Prefetching the whole suggestion list was
  // blocking keystroke paint (~3s) because each release page is a heavy RSC.
  const items = searchItems(search.result);
  const active = items[search.activeIndex];
  const activeSlug = active ? `${active.owner}/${active.repo}` : null;
  const typed = parseInput(input);
  const typedSlug = typed ? `${typed.owner}/${typed.repo}` : null;

  useEffect(() => {
    if (activeSlug) router.prefetch(`/${activeSlug}`);
  }, [activeSlug, router]);

  useEffect(() => {
    if (!typedSlug) return;
    const timer = setTimeout(() => router.prefetch(`/${typedSlug}`), TYPED_PREFETCH_DELAY_MS);
    return () => clearTimeout(timer);
  }, [typedSlug, router]);

  function go() {
    const target = goTarget(search, input);
    if (target) onNavigate(target.owner, target.repo);
    // Nothing to open yet: show the current search status, or how to search.
    else {
      dispatch({ type: "reopened" });
      inputRef.current?.focus();
    }
  }

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    go();
  }

  async function runSearch(query: string, instant: SearchItem[], ctrl: AbortController) {
    try {
      const res = await fetch(`/api/search?q=${encodeURIComponent(query)}`, { signal: ctrl.signal });
      if (!res.ok) {
        if (!ctrl.signal.aborted) dispatch({ type: "failed", message: errorMessage(res.status) });
        return;
      }
      const data = (await res.json()) as { items?: SearchItem[] };
      if (ctrl.signal.aborted) return;
      const live = Array.isArray(data.items) ? data.items : [];
      const found = instant.length > 0 ? mergeSearchItems(live, instant, query) : live;
      cacheSet(query, found);
      dispatch({ type: "found", items: found });
    } catch {
      // A newer query or unmount aborted this one; anything else is a failure.
      if (!ctrl.signal.aborted) dispatch({ type: "failed", message: errorMessage() });
    }
  }

  function changeInput(value: string) {
    setInput(value);
    abortRef.current?.abort();
    if (searchTimer.current) clearTimeout(searchTimer.current);
    const query = normalizeSearchQuery(value);
    if (query.length < SEARCH_MIN_LEN) {
      dispatch({ type: "cleared" });
      return;
    }
    const cached = cacheRef.current.get(query);
    if (cached) {
      dispatch({ type: "searching", query });
      dispatch({ type: "found", items: cached });
      return;
    }
    const localIndex = getLoadedSearchIndex();
    const local = localIndex ? querySearchIndex(localIndex, query) : { items: [], hasExactMatch: false };
    const fallback = local.items.length === 0 ? cachedPrefixMatches(cacheRef.current, searchItems(search.result), query) : undefined;
    dispatch({ type: "searching", query, instant: local.items, cached: fallback });

    const ctrl = new AbortController();
    abortRef.current = ctrl;
    const delay = local.items.length > 0 ? REFINE_DEBOUNCE_MS : SEARCH_DEBOUNCE_MS;
    searchTimer.current = setTimeout(() => void runSearch(query, local.items, ctrl), delay);
  }

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      if (searchTimer.current) clearTimeout(searchTimer.current);
      if (blurTimer.current) clearTimeout(blurTimer.current);
    };
  }, []);

  function handleFocus() {
    if (blurTimer.current) clearTimeout(blurTimer.current);
    warmBackendOnce();
    if (search.result.status !== "idle") dispatch({ type: "reopened" });
  }

  function handleBlur() {
    // Delayed so that a click on a row still lands.
    blurTimer.current = setTimeout(() => dispatch({ type: "dismissed" }), 120);
  }

  const showList = search.result.status !== "idle" && !search.dismissed;

  function handleKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (!showList || items.length === 0) return;
      e.preventDefault();
      const i = search.activeIndex;
      const index = e.key === "ArrowDown" ? (i + 1) % items.length : i <= 0 ? items.length - 1 : i - 1;
      dispatch({ type: "highlighted", index });
      return;
    }
    if (e.key === "Escape") {
      dispatch({ type: "dismissed" });
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      go();
    }
  }

  return {
    input,
    inputRef,
    changeInput,
    result: search.result,
    items,
    activeIndex: search.activeIndex,
    highlight: (index: number) => dispatch({ type: "highlighted", index }),
    listId,
    handleSubmit,
    handleKeyDown,
    handleFocus,
    handleBlur,
    hintSlug: typedSlug,
    showList,
  };
}
