import { downloadRedirectPath } from "./link-decision";
import { platformLabels, type Arch, type Asset, type Platform } from "./platform-utils";
import type { VisitorContext } from "./visitor-context";

export function downloadCta({
  platform,
  arch,
  tagName,
  primaryAsset,
  pickFailed = false,
  hasAssets,
  owner,
  repo,
  githubUrl,
  visitorContext,
}: {
  platform: Platform;
  arch: Arch;
  tagName: string;
  /** undefined = pick still in flight; null = Go abstained. */
  primaryAsset: Asset | null | undefined;
  /** The picker did not answer. /dl decides again on click, so the link stays active. */
  pickFailed?: boolean;
  hasAssets: boolean;
  owner: string;
  repo: string;
  githubUrl: string;
  visitorContext?: VisitorContext;
}): { href: string; label: string; external: boolean } {
  if (!hasAssets) {
    return {
      href: githubUrl,
      label: "View Release on GitHub",
      external: true,
    };
  }
  if (primaryAsset === null && !pickFailed) {
    return {
      href: "#downloads",
      label: "See all downloads",
      external: false,
    };
  }
  // While the pick is in flight, /dl still works if clicked, but the label
  // must not promise a platform build that may not exist.
  return {
    href: downloadRedirectPath(owner, repo, tagName, platform, arch, primaryAsset?.name, visitorContext),
    label: primaryAsset
      ? `Download for ${platformLabels[platform]}`
      : pickFailed ? "Download" : "Finding your download…",
    external: false,
  };
}
