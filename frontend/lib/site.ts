/** Canonical site identity for metadata, sitemap, robots, and JSON-LD. */
export const SITE_URL = "https://yatko.app";
export const SITE_NAME = "Yatko";
export const SITE_DOMAIN = "yatko.app";
export const GITHUB_REPO_URL = "https://github.com/argval/yatko";
export const TWITTER_URL = "https://x.com/argvalue";
export const GITHUB_PROFILE_URL = "https://github.com/argval";
export const PRODUCT_HUNT_URL = "https://www.producthunt.com/products/yatko";
export const CONTACT_EMAIL = "anuragr.vallur@gmail.com";

/** Official profiles, used for footer links and Organization `sameAs`. */
export const SAME_AS = [GITHUB_REPO_URL, GITHUB_PROFILE_URL, TWITTER_URL, PRODUCT_HUNT_URL];

/** Last content review of the marketing pages; feeds "Last updated" lines and JSON-LD. */
export const CONTENT_UPDATED = "2026-12-11";

export const SITE_TAGLINE =
  "The download button GitHub forgot to add";

export const SITE_DESCRIPTION =
  "Yatko (yatko.app) turns github.com/owner/repo into clean download links that pick the right release asset for each visitor's OS and architecture. Swap the domain — one click to the right binary.";

export const SITE_TITLE = "Yatko — Download links for GitHub releases";

export const SITE_KEYWORDS = [
  "Yatko",
  "yatko.app",
  "GitHub releases",
  "GitHub download",
  "release download",
  "download binary",
  "platform detection",
  "open source downloads",
] as const;
