"use client";

import { useRouter } from "next/navigation";
import type { ReleaseSummary } from "./release-page";
import { releasePath } from "./tag-path";

type VersionOption = Pick<ReleaseSummary, "tag_name" | "prerelease">;

/**
 * Tags for the selector. The backend lists only the newest releases, so an
 * older current tag is added at the end. List order does not tell which
 * release is the latest: GitHub decides that per repo.
 */
export function versionOptions(releases: ReleaseSummary[], currentTag: string, showPrereleases: boolean): VersionOption[] {
  const visible = showPrereleases ? releases : releases.filter((r) => !r.prerelease);
  return visible.some((r) => r.tag_name === currentTag)
    ? visible
    : [...visible, { tag_name: currentTag, prerelease: showPrereleases }];
}

export function VersionSelector({
  owner,
  repo,
  currentTag,
  showPrereleases,
  releases,
}: {
  owner: string;
  repo: string;
  currentTag: string;
  showPrereleases: boolean;
  releases: ReleaseSummary[];
}) {
  const router = useRouter();

  const visible = versionOptions(releases, currentTag, showPrereleases);

  if (visible.length <= 1) return null;

  function handleChange(tag: string) {
    if (tag === currentTag) return;
    router.push(releasePath(owner, repo, tag));
  }

  return (
    <select
      value={currentTag}
      onChange={(e) => handleChange(e.target.value)}
      onFocus={() => {
        for (const r of visible.slice(0, 8)) {
          if (r.tag_name !== currentTag) router.prefetch(releasePath(owner, repo, r.tag_name));
        }
      }}
      className="px-3 py-1.5 text-sm rounded-lg border border-border bg-surface text-foreground focus:outline-none focus:ring-2 focus:ring-foreground/60 cursor-pointer"
      aria-label="Select version"
    >
      {visible.map((r) => (
        <option key={r.tag_name} value={r.tag_name}>
          {r.tag_name}
          {r.prerelease ? " (pre-release)" : ""}
        </option>
      ))}
    </select>
  );
}
