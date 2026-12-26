import { Suspense } from "react";
import Image from "next/image";
import { InstallCommands } from "./install-commands";
import { DownloadSection } from "./download-section";
import { VersionSelector } from "./version-selector";
import { PrereleaseToggle } from "./prerelease-toggle";
import { BelowFoldSections } from "./below-fold";
import { CollapsibleCard } from "./collapsible-card";
import { RepoDescription } from "./repo-description";
import { RepoMarkdown } from "./markdown";
import { extractInstallCommands } from "./extract-install-commands";
import { BackToYatko } from "@/components/back-to-yatko";
import type { Asset } from "./platform-utils";
import { encodeTag } from "./tag-path";

export type ReleasePick = {
  filename: string;
  url: string;
  size: number;
};

export type ReleaseData = {
  owner: string;
  repo: string;
  tag_name: string;
  name: string;
  body: string;
  published_at: string;
  html_url: string;
  prerelease: boolean;
  assets: Asset[];
  /** Precomputed Go DecideAsset results keyed by platform or platform/arch. */
  picks?: Record<string, ReleasePick>;
};

export type RepoMeta = {
  description: string;
  avatar_url: string;
  stars: number;
};

const compactStars = new Intl.NumberFormat("en", {
  notation: "compact",
  maximumFractionDigits: 1,
});

export type ReleaseSummary = {
  tag_name: string;
  name: string;
  published_at: string;
  prerelease: boolean;
};

export function ReleasePageBody({
  owner,
  repo,
  release,
  repoMetaPromise,
  readmePromise,
  releasesPromise,
  checksumsPromise,
}: {
  owner: string;
  repo: string;
  release: ReleaseData;
  repoMetaPromise: Promise<RepoMeta | null>;
  readmePromise: Promise<string>;
  releasesPromise: Promise<ReleaseSummary[]>;
  checksumsPromise: Promise<Record<string, string>>;
}) {
  const publishedDate = new Date(release.published_at).toLocaleDateString("en-US", {
    year: "numeric",
    month: "long",
    day: "numeric",
  });
  const hasReleaseAssets = release.tag_name?.trim() && release.assets.some(
    (asset) => asset.name?.trim() && asset.browser_download_url?.trim(),
  );

  return (
    <>
      <BackToYatko />
      <main
        data-yatko-release={hasReleaseAssets ? `${owner}/${repo}` : undefined}
        className="flex-1 flex flex-col items-center px-4 py-12 sm:py-20"
      >
        <div className="w-full max-w-2xl space-y-8">
          {/* Header */}
          <div className="text-center space-y-4">
            <Image
              src={`https://github.com/${owner}.png?size=96`}
              alt={`${owner} avatar`}
              width={64}
              height={64}
              unoptimized
              fetchPriority="low"
              decoding="async"
              className="rounded-2xl mx-auto"
            />
            <h1 className="text-4xl sm:text-5xl font-semibold tracking-tighter leading-none">{repo}</h1>
            <div className="space-y-1">
              <p className="text-muted text-base sm:text-lg">
                <a
                  href={`https://github.com/${owner}/${repo}`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="hover:text-foreground transition-colors"
                >
                  {owner}/{repo}
                </a>
              </p>
              <Suspense fallback={null}>
                <RepoStarsContent owner={owner} repo={repo} repoMetaPromise={repoMetaPromise} />
              </Suspense>
            </div>
            {release.prerelease && (
              <span className="inline-block text-xs font-medium px-2.5 py-1 rounded-full bg-amber-500/10 text-amber-600 dark:text-amber-400 border border-amber-500/20">
                Pre-release
              </span>
            )}
          </div>

          {/* Download section */}
          <div className="flex flex-col items-center gap-3">
            <Suspense fallback={null}>
              <RepoDescriptionContent repoMetaPromise={repoMetaPromise} />
            </Suspense>
            <DownloadSection
              owner={owner}
              repo={repo}
              assets={release.assets}
              picks={release.picks}
              tagName={release.tag_name}
              githubUrl={release.html_url || `https://github.com/${owner}/${repo}/releases/tag/${encodeTag(release.tag_name)}`}
              publishedDate={publishedDate}
              checksumsPromise={checksumsPromise}
            />
            <Suspense
              fallback={
                <div className="flex flex-col items-center gap-2 w-full max-w-xs">
                  <div className="h-9 w-36 rounded-lg bg-foreground/[0.06] animate-pulse" />
                  <div className="h-4 w-40 rounded bg-foreground/[0.04] animate-pulse" />
                </div>
              }
            >
              <ReleaseVersionControls
                owner={owner}
                repo={repo}
                currentTag={release.tag_name}
                prerelease={release.prerelease}
                releasesPromise={releasesPromise}
              />
            </Suspense>
          </div>

          {/* Install commands + About — stream in with the README */}
          <Suspense
            fallback={
              <div className="space-y-3">
                <div className="h-14 rounded-xl border border-border bg-surface/40 animate-pulse" />
              </div>
            }
          >
            <ReadmeSections
              owner={owner}
              repo={repo}
              readmePromise={readmePromise}
            />
          </Suspense>

          {/* Release notes */}
          {release.body && (
            <CollapsibleCard title="Release Notes" defaultOpen={false} mountChildren="when-opened">
              <RepoMarkdown owner={owner} repo={repo} refName={release.tag_name}>
                {release.body}
              </RepoMarkdown>
            </CollapsibleCard>
          )}

          {/* Below-fold client islands — code-split + mount when near viewport */}
          <BelowFoldSections
            owner={owner}
            repo={repo}
            assets={release.assets}
          />
        </div>
      </main>
    </>
  );
}

async function RepoDescriptionContent({ repoMetaPromise }: { repoMetaPromise: Promise<RepoMeta | null> }) {
  const repoMeta = await repoMetaPromise;
  return repoMeta?.description ? <RepoDescription>{repoMeta.description}</RepoDescription> : null;
}

async function RepoStarsContent({
  owner,
  repo,
  repoMetaPromise,
}: {
  owner: string;
  repo: string;
  repoMetaPromise: Promise<RepoMeta | null>;
}) {
  const repoMeta = await repoMetaPromise;
  if (!repoMeta || repoMeta.stars <= 0) return null;
  return (
    <p className="text-sm text-muted">
      <a
        href={`https://github.com/${owner}/${repo}/stargazers`}
        target="_blank"
        rel="noopener noreferrer"
        className="hover:text-foreground transition-colors tabular-nums"
        aria-label={`${compactStars.format(repoMeta.stars)} stars on GitHub`}
      >
        ★ {compactStars.format(repoMeta.stars)}
      </a>
    </p>
  );
}

async function ReleaseVersionControls({
  owner,
  repo,
  currentTag,
  prerelease,
  releasesPromise,
}: {
  owner: string;
  repo: string;
  currentTag: string;
  prerelease: boolean;
  releasesPromise: Promise<ReleaseSummary[]>;
}) {
  const releases = await releasesPromise;
  return (
    <>
      <VersionSelector owner={owner} repo={repo} currentTag={currentTag} showPrereleases={prerelease} releases={releases} />
      <PrereleaseToggle owner={owner} repo={repo} isCurrentPrerelease={prerelease} releases={releases} />
    </>
  );
}

/** Broken or extremely nested READMEs can crash the parser. The page then has no install commands. */
function installCommandsFrom(readme: string, owner: string, repo: string) {
  try {
    return extractInstallCommands(readme, { owner, repo });
  } catch (error) {
    console.warn(`install commands of ${owner}/${repo} failed to parse:`, error);
    return [];
  }
}

async function ReadmeSections({
  owner,
  repo,
  readmePromise,
}: {
  owner: string;
  repo: string;
  readmePromise: Promise<string>;
}) {
  const readme = await readmePromise;
  if (!readme) return null;
  const installCommands = installCommandsFrom(readme, owner, repo);
  return (
    <>
      {installCommands.length > 0 && (
        <InstallCommands commands={installCommands} />
      )}
      <CollapsibleCard title="About" mountChildren="when-opened">
        <RepoMarkdown owner={owner} repo={repo}>
          {readme}
        </RepoMarkdown>
      </CollapsibleCard>
    </>
  );
}
