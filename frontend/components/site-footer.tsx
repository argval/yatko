import Link from "next/link";
import {
  CONTACT_EMAIL,
  GITHUB_REPO_URL,
  PRODUCT_HUNT_URL,
  SITE_NAME,
  TWITTER_URL,
} from "@/lib/site";

const footerLink =
  "inline-flex min-h-11 items-center px-2 transition-colors hover:text-foreground active:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2";

const PAGES = [
  ["/about", "About"],
  ["/contact", "Contact"],
  ["/changelog", "Changelog"],
  ["/privacy", "Privacy"],
  ["/terms", "Terms"],
] as const;

const PROFILES = [
  [GITHUB_REPO_URL, "GitHub"],
  [TWITTER_URL, "X"],
  [PRODUCT_HUNT_URL, "Product Hunt"],
] as const;

/** Site pages, the plain-text contact email, and official profiles (mirrors JSON-LD sameAs). */
export function SiteFooter() {
  return (
    <footer className="mt-auto border-t border-border/60 px-4 py-2">
      <nav
        aria-label={`${SITE_NAME} site`}
        className="mx-auto flex max-w-xl flex-wrap items-center justify-center gap-x-1 text-xs text-muted"
      >
        {PAGES.map(([href, label]) => (
          <Link key={href} href={href} className={footerLink}>
            {label}
          </Link>
        ))}
      </nav>
      <div className="mx-auto flex max-w-xl flex-wrap items-center justify-center gap-x-1 text-xs text-muted">
        <a href={`mailto:${CONTACT_EMAIL}`} className={footerLink}>
          {CONTACT_EMAIL}
        </a>
        {PROFILES.map(([href, label]) => (
          <a key={href} href={href} target="_blank" rel="noopener noreferrer me" className={footerLink}>
            {label}
          </a>
        ))}
      </div>
    </footer>
  );
}
