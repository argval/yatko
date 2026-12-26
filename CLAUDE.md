# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Yatko turns a GitHub repo into clean, permanent download links (`yatko.app/dl/:owner/:repo`) that auto-detect the visitor's platform/arch and redirect to the right release asset. One Vercel project, deployed as two [Services](https://vercel.com/docs/services) sharing a domain:

- `backend/` — Go + Gin API, deployed as a container-image service (`backend/Dockerfile`)
- `frontend/` — Next.js 16 (App Router, React 19), deployed as the default Node.js service

Root-level `vercel.json` defines both services and the rewrites that route `/dl`, `/code`, `/api`, `/health` to the backend and everything else to the frontend. The one exception is `/api/search`: it goes to the frontend service, which checks BotID and then proxies to the backend. See the root `README.md` for the public route table and feature list — don't duplicate that here.

## Commands

Run both services together for local dev:

```bash
./dev.sh
```

### Backend (`backend/`)

```bash
go run .                          # start the API on :8080
go test ./...                     # run all tests
go test ./cache/ -run TestName    # run a single test
go build ./...                    # compile check
```

Useful local env vars: `GITHUB_TOKEN` (a GitHub personal access token — classic PAT with no scopes is enough for public read; raises REST from 60→5000 req/hr and Search from 10→30 req/min), `GITHUB_BACKUP_TOKEN` (second token, used when `GITHUB_TOKEN` is missing or GitHub rejects it with a 401), `REDIS_URL`, `KV_URL`, `UPSTASH_REDIS_URL` (Redis-protocol URL; the first one set wins, in that order. Without one, the cache is in-process only — Redis also makes repeated search queries near-instant), `ARTIFACT_SCAN_DIR` or `ARTIFACT_SCAN_REDIS_URL` (store for artifact scan results; set only one. Scans are off when both are unset, and they never use the cache Redis URLs. See `backend/artifactscan/README.md`), `CACHE_TTL_SECONDS`, `CACHE_REFRESH_SECRET` (required value for `?refresh=` cache bust on `/api/release/...`; ignored when unset), `RATE_LIMIT_RPM`, `SEARCH_RATE_LIMIT_RPM` (stricter per-IP cap on `/api/search`, default 20), `PORT`, `TYPESAFE_API_KEY` (makes Jev, `backend/jev/`, the primary asset decider: Jev describes each release file's OS/CPU/role once per release, code decides which files run for the visitor, and a Jev Choice picks among those using the UA, client hints, explicit choices and repo description; the rule picker answers only on Jev errors, malformed replies or slow calls — a Jev "no compatible file" / "not enough information" stays a miss, and a pinned `?asset=` must match the current validated choice or an unexpired, previously offered API selection for the same visitor, release and file identity that still passes the current compatibility guard), `JEV_PRIMARY=0` (keep the rule picker primary even with a key), `JEV_MODEL` (default `jev-1.14.0`).

### Frontend (`frontend/`)

```bash
bun install
bun run dev      # Next.js dev server on :3000
bun run build
bun run start
bun test             # run all tests
```

Requires `BACKEND_URL` (server-side only for release pages — every backend call under `frontend/app/p/` is server-side). The homepage autocomplete calls same-origin `/api/search`. Vercel and local `next dev` both serve it from `frontend/app/api/search/route.ts`, which checks BotID and then proxies to `BACKEND_URL`. For local dev outside `./dev.sh`, set `BACKEND_URL` to `http://localhost:8080`.

The frontend test runner is `bun test`. There is no lint script. To typecheck, run `bunx next typegen && bunx tsc --noEmit`.

## Backend architecture

Request flow for a download: `main.go` wires a single `github.Client` and `cache.Cache` into each handler; handlers stay thin and delegate to these packages.

- **`github/`** — GitHub REST API client (releases by tag/latest, README fetch, repo search). Returns `*github.APIError` with a `StatusCode` on failure; `handlers/errors.go` maps that to the outward-facing HTTP status (404/403/429/502). Search uses a separate request path that does not update the core rate-limit budget (Search API remaining is ~30/min and would falsely trip the core reserve of 200).
- **`cache/`** — Redis-backed cache wrapping every GitHub fetch through `cache.FetchCached`. Uses only the in-process L1 when no Redis URL is set, so it works without Redis in local dev. Design (read before changing cache behavior):
 - **Soft TTL** (`CACHE_TTL_SECONDS`, default 1 hour): serve cached value as-is, zero network calls. Search keys use a longer soft TTL (2h).
 - **L1 (in-process)**: hot keys are also kept in a small process-local LRU so repeated `/dl` hits skip Upstash.
 - **Revalidation**: after soft TTL, serve the stale value immediately and revalidate in the background with `If-None-Match`; a `304` does not count against GitHub's rate limit and extends freshness.
 - **Hard TTL** (24h): how long a stale entry (and its ETag) is kept so revalidation stays possible.
  - **Request coalescing**: concurrent misses for the same key are deduplicated via `singleflight`.
  - **Stale-while-error**: if GitHub is unreachable or rate-limited, serve the last known-good value when one exists.
  - **Rate-limit budget guard**: the GitHub client refuses new requests once `X-RateLimit-Remaining` drops below a reserve (200), so bursts of cold repos fail fast with 429 instead of starving already-cached ones. Tracks `X-RateLimit-Reset` and clears the observed budget once that window ends so the guard doesn't stick until process restart.
- **`picker/`** — pure platform/arch detection and asset-matching logic (User-Agent parsing → OS/arch → best-matching release asset). No I/O.
- **`handlers/`** — Gin route handlers, one file per route family (`redirect`, `link`, `page`, `releases`, `search`). Each handler fetches via `cache.FetchCached(ctx, cache, key, ghClientCall)`, then hands assets to `picker` if it needs to pick one.
- **`middleware/`** — per-IP HTTP rate limit (`RATE_LIMIT_RPM`, default 120/min); uses a process-local fixed window when Redis is not configured or is unreachable, so it never fails open. Separate from the GitHub cache/rate-limit budget above. `/api/search` also has a tighter prefixed budget (`SEARCH_RATE_LIMIT_RPM`, default 20).

No CORS policy: frontend and backend are Vercel services sharing one origin, so only same-origin requests ever reach the API. `main.go` trusts the `X-Forwarded-For` header for the per-IP rate limiter's client identity — safe because Vercel's edge overwrites that header and never forwards a client-supplied value. Calls from the frontend service arrive with one Vercel-internal address, so they prove themselves with a shared secret: set `INTERNAL_API_SECRET` (a long random value, the same for both services; never `NEXT_PUBLIC_*`), and the frontend sends it as `X-Yatko-Internal-Secret`. Such a call may name the visitor in `X-Yatko-Client-IP` (one IP address) and then counts against that visitor's own budget; without a visitor IP (page renders) it shares a 600/min budget. With no secret set, or a wrong one, both headers are ignored and callers are counted by address.

## Frontend architecture

App Router structure: `app/page.tsx` is the homepage/search; `app/p/[owner]/[repo]/` is the release landing page, with `[[...version]]/page.tsx` for both the latest and a pinned version. Route-scoped components (download button, version selector, checksum display, install-command extraction, share links, etc.) live alongside the pages they belong to rather than in a shared `components/` tree — `platform-utils.ts` and related hooks in that directory are shared for that route family.

The frontend calls the Go backend (`BACKEND_URL`), not GitHub directly.

**Important:** `frontend/AGENTS.md` (pulled in via `frontend/CLAUDE.md`) warns that this Next.js version has breaking API/convention changes from training data — check `node_modules/next/dist/docs/` before writing Next.js-specific code in `frontend/`.

## graphify

This project has a knowledge graph at `graphify-out/` with god nodes, community structure, and cross-file relationships.

Rules:
- For codebase questions, first run `graphify query "<question>"` when `graphify-out/graph.json` exists. Use `graphify path "<A>" "<B>"` for relationships and `graphify explain "<concept>"` for focused concepts. These return a scoped subgraph, usually much smaller than `GRAPH_REPORT.md` or raw grep output.
- If `graphify-out/wiki/index.md` exists, use it for broad navigation instead of raw source browsing.
- Read `graphify-out/GRAPH_REPORT.md` only for broad architecture review or when query/path/explain do not surface enough context.
- After modifying code, run `graphify update .` to keep the graph current (AST-only, no API cost).
