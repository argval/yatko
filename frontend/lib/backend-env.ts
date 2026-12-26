import "server-only";

const DEFAULT_BACKEND_URL = "http://localhost:8080";
const MAX_BACKEND_REDIRECTS = 2;

/**
 * Strip trailing slashes from BACKEND_URL so joining "/api/..." never forms
 * "//api/...", which Vercel's edge router redirects with HTTP 308.
 */
export function normalizeBackendUrl(raw: string | undefined): string {
  const trimmed = (raw ?? "").trim().replace(/\/+$/, "");
  return trimmed || DEFAULT_BACKEND_URL;
}

/** Shared frontend → Go backend connection settings. */
export const BACKEND_URL = normalizeBackendUrl(process.env.BACKEND_URL);

/** Cap wall time so hung upstreams cannot pin a Fluid instance near max duration. */
export const BACKEND_FETCH_TIMEOUT_MS = 8_000;

/** The release lookup is the one call the page cannot render without. A cold
 *  backend container can take ~5s to boot before handling it, so allow more. */
export const BACKEND_RELEASE_TIMEOUT_MS = 15_000;

/** How long Next may reuse a cached backend/GitHub response before revalidating. */
export const BACKEND_FETCH_REVALIDATE_SECONDS = 3600;

/** Build an absolute backend URL without double slashes at the join boundary. */
export function backendUrl(path: string, base = BACKEND_URL): URL {
  const normalizedBase = normalizeBackendUrl(base);
  const normalizedPath = path.startsWith("/") ? path : `/${path}`;
  return new URL(`${normalizedBase}${normalizedPath}`);
}

/**
 * Headers for server-side calls to BACKEND_URL only, never for other hosts.
 * The secret marks a trusted caller. Pass the visitor's request headers to
 * forward one client IP, so visitors do not share one backend rate limit.
 */
export function backendHeaders(visitor?: Headers): Record<string, string> {
  const headers: Record<string, string> = {};
  const secret = process.env.INTERNAL_API_SECRET;
  if (secret) headers["X-Yatko-Internal-Secret"] = secret;
  // Vercel overwrites both headers, so a visitor cannot forge them there.
  const ip = visitor?.get("x-forwarded-for")?.split(",")[0]?.trim() || visitor?.get("x-real-ip")?.trim();
  if (ip) headers["X-Yatko-Client-IP"] = ip;
  return headers;
}

function isSafeBackendRedirect(from: URL, to: URL): boolean {
  if (to.host !== from.host) return false;
  if (to.protocol === from.protocol) return true;
  return from.protocol === "http:" && to.protocol === "https:";
}

/**
 * Fetch from the backend while keeping internal headers on the backend host.
 * Follows at most two same-host redirects (including http -> https upgrades)
 * and rejects cross-host redirects before sending headers there.
 */
export async function fetchBackend(target: string | URL, init: RequestInit = {}): Promise<Response> {
  let current = target instanceof URL ? new URL(target.href) : new URL(target);
  for (let hops = 0; ; hops++) {
    const res = await fetch(current.toString(), { ...init, redirect: "manual" });
    if (res.status < 300 || res.status >= 400) return res;

    const location = res.headers.get("location");
    await res.body?.cancel().catch(() => {});
    if (!location) {
      throw new Error(`backend redirect ${res.status} missing Location header`);
    }
    const next = new URL(location, current);
    if (!isSafeBackendRedirect(current, next)) {
      throw new Error(`refused backend redirect ${res.status} to ${next.origin}`);
    }
    if (hops >= MAX_BACKEND_REDIRECTS) {
      throw new Error(`too many backend redirects (${hops + 1}) at ${next.pathname}`);
    }
    console.warn(`backend redirect ${res.status}: ${current.pathname} -> ${next.pathname}`);
    current = next;
  }
}
