import Link from "next/link";
import type { MissingReason } from "./backend";
import { StatusCard, statusCardPrimaryAction, statusCardSecondaryAction } from "./status-card";

/** Explains why there is no release page and offers the closest next step. */
export function ReleaseMissing({
  owner,
  repo,
  version,
  reason,
}: {
  owner: string;
  repo: string;
  version?: string;
  reason: MissingReason;
}) {
  const text: Record<MissingReason, { title: string; description: string }> = {
    repo: {
      title: "No releases found",
      description: `${owner}/${repo} doesn't exist or hasn't published any releases yet.`,
    },
    releases: {
      title: "No releases yet",
      description: `${owner}/${repo} exists but hasn't published any releases yet.`,
    },
    version: {
      title: "Release not found",
      description: `${owner}/${repo} has no published release tagged ${version}.`,
    },
    forbidden: {
      title: "Repository not available",
      description: `${owner}/${repo} is private or access to it is blocked.`,
    },
  };
  return (
    <StatusCard emoji="📦" {...text[reason]}>
      {reason === "releases" && (
        <a href={`/code/${owner}/${repo}`} className={statusCardPrimaryAction}>
          Download source code
        </a>
      )}
      {reason === "version" && (
        <Link href={`/${owner}/${repo}`} className={statusCardPrimaryAction}>
          View latest release
        </Link>
      )}
      <a
        href={`https://github.com/${owner}/${repo}${reason === "version" ? "/releases" : ""}`}
        target="_blank"
        rel="noopener noreferrer"
        className={statusCardSecondaryAction}
      >
        Open GitHub
      </a>
      <Link href="/" className={statusCardSecondaryAction}>
        Back to search
      </Link>
    </StatusCard>
  );
}
