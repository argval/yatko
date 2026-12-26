import { unstable_cache } from "next/cache";
import type { ReleaseData, ReleaseSummary, RepoMeta } from "./release-page";
import {
  checksumFilename,
  checksumSidecarTarget,
  findChecksumAssets,
  parseChecksumText,
} from "./parse-checksums";
import type { Asset } from "./platform-utils";
import { encodeTag } from "./tag-path";
import {
  BACKEND_FETCH_REVALIDATE_SECONDS,
  BACKEND_FETCH_TIMEOUT_MS,
  BACKEND_RELEASE_TIMEOUT_MS,
  backendHeaders,
  backendUrl,
  fetchBackend,
} from "@/lib/backend-env";

export type MissingReason = "repo" | "releases" | "version" | "forbidden";
export type ReleaseResult = { ok: true; data: ReleaseData } | { ok: false; reason: MissingReason };

const MAX_CHECKSUM_FILE_BYTES = 1 << 20;
const SHA256_DIGEST_RE = /^sha256:([a-f0-9]{64})$/i;

type Fetcher = (input: string | URL, init?: RequestInit) => Promise<Response>;

/**
 * GET with a hard deadline that covers the body too. The timer races the
 * request because Next drops the abort signal when it refreshes a stale entry.
 */
async function cachedGet(
  url: string,
  init: RequestInit,
  timeoutMs: number,
  fetcher: Fetcher = fetch,
): Promise<{ status: number; text: string }> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const deadline = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(`timed out after ${timeoutMs} ms`)), timeoutMs);
  });
  const request = fetcher(url, {
    ...init,
    next: { revalidate: BACKEND_FETCH_REVALIDATE_SECONDS },
    signal: AbortSignal.timeout(timeoutMs),
  }).then(async (res) => ({ status: res.status, text: await res.text() }));
  try {
    return await Promise.race([request, deadline]);
  } finally {
    clearTimeout(timer);
  }
}

function backendGet(path: string, timeoutMs = BACKEND_FETCH_TIMEOUT_MS) {
  return cachedGet(backendUrl(path).toString(), { headers: backendHeaders() }, timeoutMs, fetchBackend);
}

/** Load optional JSON. Throws on any failure so the caller can use a fallback. */
async function optionalJson(path: string): Promise<unknown> {
  const { status, text } = await backendGet(path);
  if (status !== 200) throw new Error(`${path} answered ${status}`);
  return JSON.parse(text);
}

/**
 * Load the release. A missing release is a normal result.
 * Temporary failures (network, 429, 5xx) throw: Next then keeps the last good
 * cached page, and shows error.tsx when there is none.
 */
export async function getRelease(owner: string, repo: string, version?: string): Promise<ReleaseResult> {
  const path = `/api/release/${owner}/${repo}${version ? `/${encodeTag(version)}` : ""}`;
  const { status, text } = await backendGet(path, BACKEND_RELEASE_TIMEOUT_MS);
  if (status === 200) return { ok: true, data: JSON.parse(text) };
  if (status === 403) return { ok: false, reason: "forbidden" };
  if (status !== 404) throw new Error(`${path} answered ${status}`);
  // The backend sends reason "no_releases" when the repo exists but the
  // requested (or any) release does not.
  const body: unknown = JSON.parse(text);
  const repoExists = typeof body === "object" && body !== null && "reason" in body && body.reason === "no_releases";
  return { ok: false, reason: !repoExists ? "repo" : version ? "version" : "releases" };
}

/** Release pages live for an hour. One with missing optional data is rebuilt after a minute. */
const shortenPageLife = unstable_cache(async () => null, ["incomplete-release-page"], { revalidate: 60 });

/** Report failed optional data and let the page refresh soon instead of failing. */
export async function reportOptionalFailure(error: unknown): Promise<void> {
  console.warn("optional release data failed:", error instanceof Error ? error.message : error);
  await shortenPageLife();
}

/** Version list for the selector and the pre-release toggle. */
export async function getReleases(owner: string, repo: string): Promise<ReleaseSummary[]> {
  const body = await optionalJson(`/api/releases/${owner}/${repo}`);
  return Array.isArray(body) ? body : [];
}

export async function getRepoMeta(owner: string, repo: string): Promise<RepoMeta | null> {
  const body = await optionalJson(`/api/repo/${owner}/${repo}`);
  if (
    typeof body === "object" &&
    body !== null &&
    "description" in body &&
    typeof body.description === "string" &&
    "avatar_url" in body &&
    typeof body.avatar_url === "string" &&
    "stars" in body &&
    typeof body.stars === "number"
  ) {
    return {
      description: body.description,
      avatar_url: body.avatar_url,
      stars: body.stars,
    };
  }
  return null;
}

/** README, fetched apart from /api/release so a large file cannot block the download button. */
export async function getReadme(owner: string, repo: string): Promise<string> {
  const body = await optionalJson(`/api/readme/${owner}/${repo}`);
  if (typeof body === "object" && body !== null && "readme" in body && typeof body.readme === "string") {
    return body.readme;
  }
  return "";
}

/** SHA-256 hashes that GitHub itself reports for release files, by filename. */
export function digestChecksums(assets: Asset[]): Record<string, string> {
  const checksums: Record<string, string> = {};
  for (const asset of assets) {
    const hash = SHA256_DIGEST_RE.exec(asset.digest ?? "")?.[1];
    if (hash) checksums[checksumFilename(asset.name)] = hash.toLowerCase();
  }
  return checksums;
}

/** Digest hashes, plus published checksum files when a release file has no digest. */
export async function getChecksums(assets: Asset[]): Promise<Record<string, string>> {
  const checksums = digestChecksums(assets);
  const files = findChecksumAssets(assets);
  const assetNames = new Set(assets.map((asset) => checksumFilename(asset.name)));
  const complete = assets.every((asset) => files.includes(asset) || checksums[checksumFilename(asset.name)]);
  if (complete) return checksums;

  const manifests = await Promise.all(
    files.filter((asset) => asset.size <= MAX_CHECKSUM_FILE_BYTES).map(async (asset) => {
      try {
        const { status, text } = await cachedGet(asset.browser_download_url, {}, BACKEND_FETCH_TIMEOUT_MS);
        if (status !== 200) throw new Error(`checksum file ${asset.name} answered ${status}`);
        return parseChecksumText(text, checksumSidecarTarget(asset.name));
      } catch (error) {
        await reportOptionalFailure(error);
        return {};
      }
    }),
  );
  for (const manifest of manifests) {
    for (const [filename, hash] of Object.entries(manifest)) {
      if (assetNames.has(filename)) checksums[filename] ??= hash;
    }
  }
  return checksums;
}
