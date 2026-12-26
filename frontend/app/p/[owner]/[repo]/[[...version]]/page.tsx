import type { Metadata } from "next";
import {
  releasePageMetadata,
  renderReleasePage,
} from "../release-route";
import { tagFromParams } from "../tag-path";

type Props = {
  params: Promise<{ owner: string; repo: string; version?: string[] }>;
};

/** Cache release HTML/RSC for an hour. Platform is detected client-side so we
 *  avoid headers()-forced dynamic rendering. Literal required for Next segment
 *  config static analysis — keep aligned with BACKEND_FETCH_REVALIDATE_SECONDS /
 *  Redis soft TTL.
 *
 *  Optional catch-all (not a sibling `[version]` segment) so `/p/o/r` and
 *  `/p/o/r/tag` share one route tree. A nested `[version]` page was tripping
 *  Next's "Could not resolve param value for segment: owner" invariant on
 *  2-segment RSC requests.
 *
 *  `generateStaticParams` is required for App Router ISR on dynamic segments —
 *  `revalidate` alone still leaves the route fully dynamic (`private, no-store`).
 *  It returns no paths: every page generates on demand, because a build cannot
 *  rely on the backend being reachable. */
export const revalidate = 3600;

export function generateStaticParams() {
  return [];
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { owner, repo, version: versionSegments } = await params;
  return releasePageMetadata({
    owner,
    repo,
    version: tagFromParams(versionSegments),
  });
}

export default async function ReleasePage({ params }: Props) {
  const { owner, repo, version: versionSegments } = await params;
  return renderReleasePage({
    owner,
    repo,
    version: tagFromParams(versionSegments),
  });
}
