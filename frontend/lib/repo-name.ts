/**
 * GitHub owner names: letters, digits and single hyphens, 39 characters at
 * most. A few old accounts end in a hyphen (github.com/node-), so that is
 * allowed. Kept as text because next.config.ts builds its rewrites from it.
 */
const OWNER = "(?=[^/]{1,39}(?:/|$))[a-zA-Z0-9](?:-?[a-zA-Z0-9])*-?";
const REPO = "[a-zA-Z0-9._-]{1,100}";

export const REPO_OWNER_RE = new RegExp(`^${OWNER}$`);
export const REPO_NAME_RE = new RegExp(`^${REPO}$`);

/**
 * WordPress and CGI paths that scanners probe. As GitHub accounts, wp-content,
 * wp-includes and cgi-bin have no public repos; wp-admin has only "index.php".
 */
const NOT_SCANNER = "(?!(?:wp-content|wp-includes|cgi-bin)/|wp-admin/(?!index\\.php)[^/]*\\.php)";

/** Next.js route source that matches only paths that can be a GitHub repo. */
export const REPO_ROUTE = `/:owner(${NOT_SCANNER}${OWNER})/:repo(${REPO})`;
