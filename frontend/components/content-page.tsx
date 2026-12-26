import type { Metadata } from "next";
import { BackToYatko } from "@/components/back-to-yatko";
import { CONTENT_UPDATED, SITE_NAME } from "@/lib/site";

/** Shared metadata (canonical, OG, Twitter) for a secondary text page. Next replaces the
 *  root openGraph/twitter objects as a whole, so the site card images are set here again. */
export function contentMetadata(title: string, description: string, path: string): Metadata {
  const socialTitle = `${title} · ${SITE_NAME}`;
  return {
    title,
    description,
    alternates: { canonical: path },
    openGraph: {
      title: socialTitle,
      description,
      type: "website",
      siteName: SITE_NAME,
      url: path,
      images: ["/opengraph-image"],
    },
    twitter: {
      card: "summary_large_image",
      title: socialTitle,
      description,
      images: ["/twitter-image"],
    },
  };
}

/** Formats an ISO date (YYYY-MM-DD) as "December 11, 2026" without timezone drift. */
export function formatDate(iso: string): string {
  return new Date(`${iso}T00:00:00Z`).toLocaleDateString("en-US", {
    year: "numeric",
    month: "long",
    day: "numeric",
    timeZone: "UTC",
  });
}

type Props = {
  title: string;
  updated?: string;
  /** Jump links shown under the title; each id must match a section heading id. */
  toc?: readonly { id: string; label: string }[];
  children: React.ReactNode;
};

/** Layout for About, Contact, Terms and guides: back control, H1, dates, prose body.
 *  Jump links sit above the body on small screens and in a sticky side column on large ones. */
export function ContentPage({ title, updated = CONTENT_UPDATED, toc, children }: Props) {
  return (
    <>
      <BackToYatko />
      <main className="flex-1 px-4 py-16 sm:py-20">
        <article
          className={`prose prose-sm dark:prose-invert mx-auto max-w-xl prose-headings:tracking-tight prose-h2:text-base prose-h2:font-medium prose-a:font-medium prose-a:underline-offset-2 prose-th:text-left prose-code:before:content-none prose-code:after:content-none prose-code:break-words ${
            toc ? "lg:grid lg:max-w-[52rem] lg:grid-cols-[minmax(0,1fr)_13rem] lg:gap-x-12" : ""
          }`}
        >
          <header>
            <h1 className="text-3xl font-semibold tracking-tight">{title}</h1>
            <p className="text-muted">
              Last updated <time dateTime={updated}>{formatDate(updated)}</time>
            </p>
          </header>
          {toc && (
            <nav
              aria-label="On this page"
              className="not-prose rounded-xl border border-border bg-surface/60 p-4 lg:sticky lg:top-20 lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:self-start lg:rounded-none lg:border-y-0 lg:border-r-0 lg:bg-transparent lg:py-0"
            >
              <p className="text-xs font-medium text-muted">On this page</p>
              <ul className="mt-1 flex flex-col text-sm lg:text-xs">
                {toc.map(({ id, label }) => (
                  <li key={id}>
                    <a
                      href={`#${id}`}
                      className="inline-flex min-h-11 items-center hover:underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-2 lg:min-h-9 lg:text-muted lg:hover:text-foreground"
                    >
                      {label}
                    </a>
                  </li>
                ))}
              </ul>
            </nav>
          )}
          <div className="min-w-0">{children}</div>
        </article>
      </main>
    </>
  );
}
