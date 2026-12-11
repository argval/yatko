import type { MetadataRoute } from "next";
import { CONTENT_UPDATED, SITE_URL } from "@/lib/site";
import { EXAMPLE_REPOS } from "@/lib/example-repos";

/** Well-known repos with multi-platform binary releases. Gives crawlers a few
 *  github-swap release pages to discover; the full owner/repo space is unbounded. */
const FEATURED_REPOS = [
  { owner: "cli", repo: "cli" },
  { owner: "BurntSushi", repo: "ripgrep" },
  { owner: "sharkdp", repo: "bat" },
  { owner: "junegunn", repo: "fzf" },
  { owner: "jesseduffield", repo: "lazygit" },
  { owner: "neovim", repo: "neovim" },
  { owner: "ollama", repo: "ollama" },
  { owner: "localsend", repo: "localsend" },
] as const;

/** Marketing pages plus a curated set of release pages (`/:owner/:repo`). */
export default function sitemap(): MetadataRoute.Sitemap {
  const lastModified = new Date();
  const repoPages: MetadataRoute.Sitemap = [...EXAMPLE_REPOS, ...FEATURED_REPOS].map(
    ({ owner, repo }) => ({
      url: `${SITE_URL}/${owner}/${repo}`,
      changeFrequency: "weekly",
      priority: 0.6,
    }),
  );
  return [
    {
      url: SITE_URL,
      lastModified,
      changeFrequency: "weekly",
      priority: 1,
    },
    {
      url: `${SITE_URL}/privacy`,
      lastModified,
      changeFrequency: "yearly",
      priority: 0.3,
    },
    ...["/about", "/contact", "/terms", "/guides/github-download-link"].map((path) => ({
      url: `${SITE_URL}${path}`,
      lastModified: CONTENT_UPDATED,
      changeFrequency: "monthly" as const,
      priority: 0.5,
    })),
    {
      url: `${SITE_URL}/changelog`,
      changeFrequency: "monthly",
    },
    ...repoPages,
  ];
}
