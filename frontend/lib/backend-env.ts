import "server-only";

/** Shared frontend → Go backend connection settings. */
export const BACKEND_URL = process.env.BACKEND_URL || "http://localhost:8080";

/** Cap wall time so hung upstreams cannot pin a Fluid instance near max duration. */
export const BACKEND_FETCH_TIMEOUT_MS = 8_000;

/** The release lookup is the one call the page cannot render without. A cold
 *  backend container can take ~5s to boot before handling it, so allow more. */
export const BACKEND_RELEASE_TIMEOUT_MS = 15_000;

/** How long Next may reuse a cached backend/GitHub response before revalidating. */
export const BACKEND_FETCH_REVALIDATE_SECONDS = 3600;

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
