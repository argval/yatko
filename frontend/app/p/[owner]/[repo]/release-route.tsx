import type { Metadata } from "next";
import { ReleasePageBody } from "./release-page";
import {
  digestChecksums,
  getChecksums,
  getReadme,
  getRelease,
  getReleases,
  getRepoMeta,
  reportOptionalFailure,
} from "./backend";
import { NotFoundStatus } from "./not-found-status";
import { ReleaseMissing } from "./release-missing";
import { JsonLd } from "@/components/json-ld";
import { REPO_NAME_RE, REPO_OWNER_RE } from "@/lib/repo-name";
import { SITE_URL } from "@/lib/site";

type ReleaseTarget = { owner: string; repo: string; version?: string };

/** How long the page waits for optional data after the release has arrived. */
const OPTIONAL_GRACE_MS = 2_000;

export function releasePageMetadata({ owner, repo, version }: ReleaseTarget): Metadata {
  const title = version
    ? `Download ${owner}/${repo} ${version}`
    : `Download ${owner}/${repo}`;
  const description = version
    ? `Download ${owner}/${repo} ${version} on Yatko (yatko.app) — the right GitHub release asset for your OS and architecture.`
    : `Download the latest ${owner}/${repo} release on Yatko (yatko.app) — swap github.com for clean, platform-aware download links.`;
  // All releases of a repo share the github-swap canonical. Version pins live
  // under /p/, which robots.txt blocks, so they must not name themselves.
  const canonicalPath = `/${owner}/${repo}`;
  // opengraph-image.tsx sits on the [repo] segment (sibling of [[...version]]),
  // so Next won't auto-inject og:image into the page head — set it explicitly.
  // Use the github-swap path (rewritten to /p/.../opengraph-image) so the image
  // URL is not under robots Disallow:/p/.
  const ogImage = {
    url: `/${owner}/${repo}/opengraph-image`,
    width: 1200,
    height: 630,
    alt: `${owner}/${repo} on Yatko`,
  };
  return {
    title,
    description,
    alternates: {
      canonical: canonicalPath,
    },
    openGraph: {
      title,
      description,
      type: "website",
      siteName: "Yatko",
      url: canonicalPath,
      images: [ogImage],
    },
    twitter: {
      card: "summary_large_image",
      title,
      description,
      images: [ogImage.url],
    },
  };
}

/** Optional data may fail or be late; the page then uses the fallback and refreshes soon. */
async function optional<T>(data: Promise<T>, release: Promise<unknown>, fallback: T): Promise<T> {
  const deadline = release.then(async () => {
    await new Promise((resolve) => setTimeout(resolve, OPTIONAL_GRACE_MS));
    throw new Error(`not ready ${OPTIONAL_GRACE_MS} ms after the release`);
  });
  try {
    return await Promise.race([data, deadline]);
  } catch (error) {
    await reportOptionalFailure(error);
    return fallback;
  }
}

/** Shared load + error branching for latest and version-pinned release pages. */
export async function renderReleasePage(target: ReleaseTarget) {
  const { owner, repo, version } = target;
  // Impossible names never reach the backend.
  if (!REPO_OWNER_RE.test(owner) || !REPO_NAME_RE.test(repo)) {
    return <NotFoundStatus card={<ReleaseMissing {...target} reason="repo" />} />;
  }
  const releasePromise = getRelease(owner, repo, version);
  // These need only owner/repo, so they overlap with the release lookup.
  const readmePromise = optional(getReadme(owner, repo), releasePromise, "");
  const repoMetaPromise = optional(getRepoMeta(owner, repo), releasePromise, null);
  const releasesPromise = optional(getReleases(owner, repo), releasePromise, []);

  const result = await releasePromise;
  if (!result.ok) return <NotFoundStatus card={<ReleaseMissing {...target} reason={result.reason} />} />;

  const release = result.data;
  const checksumsPromise = optional(getChecksums(release.assets), releasePromise, digestChecksums(release.assets));
  return (
    <>
      <JsonLd
        data={{
          "@context": "https://schema.org",
          "@type": "SoftwareApplication",
          name: repo,
          alternateName: `${owner}/${repo}`,
          url: `${SITE_URL}/${owner}/${repo}`,
          softwareVersion: release.tag_name,
          datePublished: release.published_at,
          downloadUrl: `${SITE_URL}/dl/${owner}/${repo}`,
          sameAs: `https://github.com/${owner}/${repo}`,
        }}
      />
      <ReleasePageBody
        owner={owner}
        repo={repo}
        release={release}
        repoMetaPromise={repoMetaPromise}
        readmePromise={readmePromise}
        releasesPromise={releasesPromise}
        checksumsPromise={checksumsPromise}
      />
    </>
  );
}
