/** Encode a release tag for backend, /dl and GitHub paths. Slashes stay separators. */
export function encodeTag(tag: string): string {
  return tag.split("/").map(encodeURIComponent).join("/");
}

/**
 * Link to the page of one release. Next decodes static page paths twice and
 * fails on a lone "%", so a "%" in the tag gets one extra level of encoding.
 */
export function releasePath(owner: string, repo: string, tag: string): string {
  return `/p/${owner}/${repo}/${encodeTag(tag.replaceAll("%", "%25"))}`;
}

/** Read the tag back from the still encoded catch-all params of the release page. */
export function tagFromParams(segments: string[] | undefined): string | undefined {
  if (!segments?.length) return undefined;
  const path = segments.join("/");
  try {
    return decodeURIComponent(path).replaceAll("%25", "%");
  } catch {
    return path;
  }
}
