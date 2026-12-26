import Markdown, { defaultUrlTransform } from "react-markdown";
import type { Components } from "react-markdown";
import type { Element } from "hast";
import type { ReactNode } from "react";
import remarkGfm from "remark-gfm";
import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import type { Schema } from "hast-util-sanitize";
import type { PluggableList } from "unified";
import { clipMarkdown } from "./clip-markdown";
import { MarkdownCodeBlock } from "./markdown-code-block";
import { encodeTag } from "./tag-path";

/** GitHub-flavored HTML that shows up in READMEs and release notes. */
const sanitizeSchema: Schema = {
  ...defaultSchema,
  attributes: {
    ...defaultSchema.attributes,
    details: [...(defaultSchema.attributes?.details ?? []), "open"],
    img: [
      ...(defaultSchema.attributes?.img ?? []),
      "src",
      "alt",
      "title",
      "width",
      "height",
      "align",
    ],
    a: [...(defaultSchema.attributes?.a ?? []), "title"],
    td: [...(defaultSchema.attributes?.td ?? []), "align", "colSpan", "rowSpan"],
    th: [...(defaultSchema.attributes?.th ?? []), "align", "colSpan", "rowSpan"],
    // No free-form style/class: hast-util-sanitize does not restrict CSS, so
    // style would allow fixed full-viewport overlays (UI redress) on release pages.
    svg: ["xmlns", "viewBox", "width", "height", "fill", "aria-hidden", "role"],
    path: ["d", "fill", "stroke", "strokeWidth", "stroke-width"],
    circle: ["cx", "cy", "r", "fill", "stroke"],
    rect: ["x", "y", "width", "height", "rx", "ry", "fill", "stroke"],
    g: ["fill", "stroke", "transform"],
  },
  tagNames: [...(defaultSchema.tagNames ?? []), "svg", "path", "circle", "rect", "g"],
};

const remarkPlugins: PluggableList = [remarkGfm];
const rehypePlugins: PluggableList = [rehypeRaw, [rehypeSanitize, sanitizeSchema]];

/** Typography plugin + a few GFM extras in globals.css */
const proseBase =
  "prose prose-sm dark:prose-invert max-w-none prose-a:text-blue-500 prose-img:rounded-lg";

function isExternalHref(href: string | undefined): boolean {
  if (!href) return false;
  return href.startsWith("http://") || href.startsWith("https://") || href.startsWith("//");
}

/** Language and text of a code fence, or null when a raw <pre> holds other markup. */
export function codeBlockContent(pre: Element): { code: string; language?: string } | null {
  const [only] = pre.children;
  const block = pre.children.length === 1 && only?.type === "element" && only.tagName === "code" ? only : pre;
  let code = "";
  for (const child of block.children) {
    if (child.type !== "text") return null;
    code += child.value;
  }
  const classes = block.properties.className;
  const language = Array.isArray(classes)
    ? classes.map((name) => /^language-([\w-]+)/.exec(String(name))?.[1]).find(Boolean)
    : undefined;
  return { code: code.replace(/\n$/, ""), language };
}

/** Hosts GitHub itself uses for README/release images (and our relative-URL rewrite). */
const ALLOWED_IMG_HOSTS = new Set([
  "github.com",
  "www.github.com",
  "raw.github.com", // legacy raw URLs still appear in older READMEs
]);

/**
 * True when src is an https URL on a GitHub-controlled image host.
 * Blocks attacker-hosted tracking pixels that would otherwise load on yatko.app.
 */
export function isAllowedMarkdownImageSrc(src: string): boolean {
  let parsed: URL;
  try {
    const normalized = src.startsWith("//") ? `https:${src}` : src;
    parsed = new URL(normalized);
  } catch {
    return false;
  }
  if (parsed.protocol !== "https:") return false;
  const host = parsed.hostname.toLowerCase();
  if (ALLOWED_IMG_HOSTS.has(host)) return true;
  // raw / user-images / camo / avatars / private-user-images / media / …
  return host === "githubusercontent.com" || host.endsWith(".githubusercontent.com");
}

/**
 * Rewrite every srcset candidate like a normal image URL and drop those that
 * are malformed or on a foreign host. Returns undefined when none is left.
 */
export function resolveSrcSet(srcSet: string, resolve: (url: string) => string): string | undefined {
  const candidates: string[] = [];
  for (const [, url, descriptor = ""] of srcSet.matchAll(/[\s,]*(\S*[^\s,])(?:\s+([^,]+))?/g)) {
    const src = resolve(url!);
    const size = descriptor.trim();
    if (isAllowedMarkdownImageSrc(src) && /^(?:\d+(?:\.\d+)?[wx])?$/.test(size)) {
      candidates.push(size ? `${src} ${size}` : src);
    }
  }
  return candidates.join(", ") || undefined;
}

type RepoRef = { owner: string; repo: string; refName?: string };

/** Element overrides. `node` is dropped so the syntax tree never reaches the browser. */
function markdownComponents(repoRef: RepoRef): Components {
  return {
    a({ href, children, target: _target, rel: _rel, node: _node, ...props }) {
      const external = isExternalHref(href);
      // Drop any target/rel from props, then set ours last so raw HTML cannot strip noopener.
      return (
        <a
          href={href}
          {...props}
          {...(external ? { target: "_blank", rel: "noopener noreferrer" } : {})}
        >
          {children}
        </a>
      );
    },
    img({ src, alt, node: _node, ...props }) {
      // react-markdown types src as string | Blob; only string URLs are allowlisted.
      if (typeof src !== "string" || !isAllowedMarkdownImageSrc(src)) return null;
      // Plain <img>: next/image needs a static host allowlist; GitHub hosts vary by path.
      return <img src={src} alt={alt ?? ""} loading="lazy" decoding="async" {...props} />;
    },
    // react-markdown rewrites src but not srcset.
    source({ srcSet, node: _node, ...props }) {
      const safe = srcSet && resolveSrcSet(srcSet, (url) => resolveRepoContentUrl(url, repoRef, "image"));
      return safe ? <source srcSet={safe} {...props} /> : null;
    },
    // MarkdownCodeBlock brings its own <pre>, language label and copy button.
    pre({ children, node }) {
      const block = node && codeBlockContent(node);
      return block ? <MarkdownCodeBlock {...block} /> : <pre>{children}</pre>;
    },
  };
}

/**
 * Resolve repo-relative markdown URLs: images load from raw.githubusercontent.com,
 * links open the file on github.com. A leading "/" means the repo root.
 * Anchors and non-path schemes are left alone (sanitize still vets protocols).
 */
export function resolveRepoContentUrl(
  url: string,
  { owner, repo, refName = "HEAD" }: RepoRef,
  kind: "image" | "link",
): string {
  const safe = defaultUrlTransform(url);
  if (!safe || /^https?:\/\//.test(safe) || safe.startsWith("//")) return safe;
  if (safe.startsWith("#") || safe.includes(":")) return safe;
  const base = kind === "image"
    ? `https://raw.githubusercontent.com/${owner}/${repo}/${encodeTag(refName)}/`
    : `https://github.com/${owner}/${repo}/blob/${encodeTag(refName)}/`;
  try {
    return new URL(safe.replace(/^\//, ""), base).toString();
  } catch {
    return safe;
  }
}

/** Shown when the markdown cannot be rendered: the escaped source and a link to GitHub. */
function MarkdownSource({ source, githubUrl }: { source: string; githubUrl: string }) {
  return (
    <div className="space-y-3">
      <a href={githubUrl} target="_blank" rel="noopener noreferrer" className="text-sm text-blue-500 hover:underline">
        View on GitHub
      </a>
      <pre className="text-xs whitespace-pre-wrap break-words">{source}</pre>
    </div>
  );
}

/**
 * Renders on the server, so the markdown libraries stay out of the client
 * bundle. Some broken HTML makes the parser throw, and an error boundary cannot
 * catch that here, so the parse runs inside try/catch.
 */
export function RepoMarkdown({
  children,
  ...repoRef
}: RepoRef & {
  /** Markdown source. Relative URLs resolve at refName (tag, branch, or HEAD). */
  children: string;
}) {
  const source = clipMarkdown(children);
  let content: ReactNode;
  try {
    // Called as a function: rendered as an element it would throw outside this try.
    content = Markdown({
      remarkPlugins,
      rehypePlugins,
      urlTransform: (url, key) => resolveRepoContentUrl(url, repoRef, key === "src" ? "image" : "link"),
      components: markdownComponents(repoRef),
      children: source,
    });
  } catch (error) {
    const { owner, repo, refName } = repoRef;
    console.warn(`markdown of ${owner}/${repo} failed to render:`, error);
    const githubUrl = `https://github.com/${owner}/${repo}${refName ? `/releases/tag/${encodeTag(refName)}` : "#readme"}`;
    content = <MarkdownSource source={source} githubUrl={githubUrl} />;
  }
  return <div className={proseBase}>{content}</div>;
}
