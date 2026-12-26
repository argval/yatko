import type { Arch, Asset, Platform } from "./platform-utils";
import { encodeTag } from "./tag-path";
import type { VisitorContext } from "./visitor-context";

export type LinkPick = {
  filename?: string;
  url?: string;
  size?: number;
  confidence?: string;
  reasons?: string[];
  /** "error" is set by this client when the picker could not answer (429, 5xx, network). */
  status?: "selected" | "incompatible" | "unknown" | "ambiguous" | "error";
  alternatives?: { filename: string; url: string; size: number }[];
};

function pickerQuery(platform: Platform, arch: Arch, context?: VisitorContext): string {
  const params = new URLSearchParams({ platform });
  params.set("arch", arch || "unknown");
  if (context) {
    params.set("platform_source", context.platformSource);
    params.set("arch_source", context.archSource);
    const hints = context.clientHints;
    for (const [key, value] of [
      ["hint_platform", hints?.platform],
      ["hint_architecture", hints?.architecture],
      ["hint_bitness", hints?.bitness],
      ["hint_platform_version", hints?.platformVersion],
    ]) {
      if (key && value) params.set(key, value.slice(0, 128));
    }
  }
  return params.toString();
}

function pickerPath(
  prefix: "/api/link" | "/dl",
  owner: string,
  repo: string,
  tagName: string,
  platform: Platform,
  arch: Arch,
  context?: VisitorContext,
): string {
  return `${prefix}/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}/${encodeTag(tagName)}?${pickerQuery(platform, arch, context)}`;
}

/** Same-origin path for the Go picker JSON. Arch must be a query param — Mac ARM is often missing from the UA. */
export function downloadLinkPath(
  owner: string,
  repo: string,
  tagName: string,
  platform: Platform,
  arch: Arch,
  context?: VisitorContext,
): string {
  return pickerPath("/api/link", owner, repo, tagName, platform, arch, context);
}

/** Picker path for the latest release, used before the page knows its tag. */
export function latestLinkPath(owner: string, repo: string, platform: Platform, arch: Arch, context?: VisitorContext): string {
  return `/api/link/${encodeURIComponent(owner)}/${encodeURIComponent(repo)}?${pickerQuery(platform, arch, context)}`;
}

/** Pin a displayed filename while Go rechecks compatibility on click. */
export function downloadRedirectPath(
  owner: string,
  repo: string,
  tagName: string,
  platform: Platform,
  arch: Arch,
  filename?: string,
  context?: VisitorContext,
): string {
  const path = pickerPath("/dl", owner, repo, tagName, platform, arch, context);
  return filename ? `${path}&asset=${encodeURIComponent(filename)}` : path;
}

/** Key used by /api/release `picks` — prefer arch-specific, then platform-only. */
export function releasePickKey(platform: Platform, arch: Arch): string {
  return arch ? `${platform}/${arch}` : platform;
}

/**
 * Sync lookup against the release-page picks table.
 * Returns undefined when the table does not cover this target, so the page asks
 * /api/link, and null when the table says that nothing fits.
 */
export function pickFromReleaseTable(
  picks: Record<string, LinkPick | null> | undefined,
  platform: Platform,
  arch: Arch,
): LinkPick | null | undefined {
  return picks?.[releasePickKey(platform, arch)];
}

export function parseLinkPick(body: unknown): LinkPick | null {
  if (typeof body !== "object" || body === null) return null;
  const rec = body as Record<string, unknown>;
  const status = rec.status;
  if (status === "unknown" || status === "ambiguous" || status === "incompatible") {
    return {
      status,
      reasons: Array.isArray(rec.reasons) ? rec.reasons.filter((value): value is string => typeof value === "string") : [],
    };
  }
  if (status !== undefined && status !== "selected") return null;
  if (typeof rec.error === "string" && rec.error !== "") return null;
  if (rec.confidence === "low") return null;
  if (typeof rec.filename !== "string" || rec.filename === "") return null;
  if (typeof rec.url !== "string" || rec.url === "") return null;
  const size = typeof rec.size === "number" && Number.isFinite(rec.size) ? rec.size : 0;
  return {
    filename: rec.filename, url: rec.url, size,
    ...(status === "selected" ? {
      status,
      confidence: typeof rec.confidence === "string" ? rec.confidence : undefined,
      reasons: Array.isArray(rec.reasons) ? rec.reasons.filter((value): value is string => typeof value === "string") : [],
    } : {}),
  };
}

/** Map an /api/link payload onto the release's asset list. Never invents a URL. */
export function assetFromLinkPick(assets: Asset[], pick: LinkPick | null | undefined): Asset | null | undefined {
  if (pick === undefined) return undefined;
  if (pick === null || (pick.status && pick.status !== "selected") ||
      !pick.filename || !pick.url || pick.confidence === "low") return null;
  const match = assets.find((a) => a.name === pick.filename);
  if (match) return match;
  return {
    name: pick.filename,
    browser_download_url: pick.url,
    size: pick.size ?? 0,
    download_count: 0,
  };
}

type LinkResult = { pick: LinkPick | null; version?: string };

/** The picker gave no answer. This is not the same as "no compatible file". */
export const PICK_ERROR: LinkPick = { status: "error" };

/** Fetch a pick plus the release tag Go decided it for. */
async function fetchLinkResult(path: string, signal?: AbortSignal): Promise<LinkResult> {
  const res = await fetch(path, { signal });
  if (!res.ok && res.status !== 404 && res.status !== 409) return { pick: PICK_ERROR };
  try {
    const body: unknown = await res.json();
    const pick = parseLinkPick(body);
    const version = typeof body === "object" && body !== null && "version" in body &&
      typeof body.version === "string" ? body.version : undefined;
    return { pick: res.ok || (pick?.status && pick.status !== "selected") ? pick : null, version };
  } catch {
    return { pick: PICK_ERROR };
  }
}

export async function fetchLinkPick(path: string, signal?: AbortSignal): Promise<LinkPick | null> {
  return (await fetchLinkResult(path, signal)).pick;
}

// Picks started during homepage navigation, keyed by latest-release path, so
// the pick runs in parallel with the page render. Entries are reused only for
// the same visitor query and release tag. ponytail: one entry per navigation, never pruned.
const earlyPicks = new Map<string, Promise<LinkResult | null>>();

/** Start the latest-release pick before the release page has rendered. */
export function prefetchLatestPick(owner: string, repo: string, platform: Platform, arch: Arch, context?: VisitorContext): void {
  const path = latestLinkPath(owner, repo, platform, arch, context);
  earlyPicks.set(path, fetchLinkResult(path).catch(() => null));
}

/** Use the early pick when it was decided for this tag; otherwise fetch the tag's pick. */
export async function fetchReleasePick(path: string, latestPath: string, tagName: string, signal?: AbortSignal): Promise<LinkPick | null> {
  const early = await earlyPicks.get(latestPath);
  if (early?.version === tagName) return early.pick;
  return fetchLinkPick(path, signal);
}

/** Explain a server abstention without turning uncertain candidates into a recommendation. */
export function downloadDecisionMessage(decision: LinkPick | null | undefined, platformLabel: string): string {
  if (decision?.status === "error") return "Couldn't look up the file name. The button still picks a file, or choose one below.";
  if (decision?.status === "ambiguous") return "Several downloads may fit. Choose a file below.";
  if (decision?.status === "unknown") return "The download target is not confirmed. Choose a file below.";
  return `No compatible download found for ${platformLabel}. See all downloads below.`;
}
