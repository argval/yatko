"use client";

import { useSyncExternalStore } from "react";
import { StatusCard, statusCardPrimaryAction, statusCardSecondaryAction } from "@/app/p/[owner]/[repo]/status-card";
import { REPO_NAME_RE, REPO_OWNER_RE } from "@/lib/repo-name";

/** GitHub releases page for a Yatko release URL, or GitHub itself for any other URL. */
export function githubUrlForPath(pathname: string): string {
  const [owner = "", repo = ""] = pathname.replace(/^\/p\//, "/").split("/").slice(1);
  return REPO_OWNER_RE.test(owner) && REPO_NAME_RE.test(repo)
    ? `https://github.com/${owner}/${repo}/releases`
    : "https://github.com";
}

/**
 * Card for temporary failures. Next hides server error messages and serves one
 * static 500 page for every URL, so the text is general and the GitHub link
 * comes from the address bar.
 */
export function LoadError() {
  const pathname = useSyncExternalStore(() => () => {}, () => window.location.pathname, () => "/");
  return (
    <StatusCard
      emoji="⚠️"
      title="Couldn't load this page"
      description="Yatko or GitHub is busy or unreachable right now. This is usually temporary: try again in a minute, or go to GitHub."
    >
      <button type="button" onClick={() => window.location.reload()} className={statusCardPrimaryAction}>
        Try again
      </button>
      <a
        href={githubUrlForPath(pathname)}
        target="_blank"
        rel="noopener noreferrer"
        className={statusCardSecondaryAction}
      >
        Open GitHub
      </a>
      {/* A full load, because the client router may be in a failed state here. */}
      <a href="/" className={statusCardSecondaryAction}>
        Back to search
      </a>
    </StatusCard>
  );
}
