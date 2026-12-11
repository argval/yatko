import { JsonLd } from "@/components/json-ld";
import { formatDate } from "@/components/content-page";
import { CONTACT_EMAIL, CONTENT_UPDATED } from "@/lib/site";

/** Short, direct answers. Answer engines quote these, and the same text feeds
 *  the FAQPage JSON-LD, so the visible copy and structured data never drift. */
const FAQ = [
  {
    q: "What is Yatko?",
    a: "Yatko (yatko.app) is a free service that gives any public GitHub repository a permanent download link. The link picks the right release file for each visitor's operating system (Windows, macOS or Linux) and CPU architecture (x64, ARM64, ARM or x86). For example, yatko.app/sharkdp/bat shows a Mac on Apple Silicon the ARM64 macOS build of bat and shows a Windows PC the Windows build. Maintainers put one Yatko link in a README or website instead of a release page with 15 or more files, and the link keeps working when a new version ships.",
  },
  {
    q: "How do I get a download link for a GitHub release?",
    a: "Replace github.com with yatko.app in the repository URL. For example, github.com/zed-industries/zed becomes yatko.app/zed-industries/zed, which opens a download page for the latest Zed release with the right file already chosen. There is no sign-up, API key or setup, and it works for any public repository that publishes GitHub Releases. Repositories without releases still get a page with a source code ZIP link (yatko.app/code/owner/repo). Private repositories and other hosts, such as GitLab, are not supported.",
  },
  {
    q: "How much does Yatko cost?",
    a: `Yatko is free, as of ${formatDate(CONTENT_UPDATED)}. There is no paid plan, no account and no usage fee for download links, landing pages or the JSON API. A fair-use limit per IP address protects the service from abuse. The source code is open under the MIT License.`,
  },
  {
    q: "How does Yatko pick the right file?",
    a: "Yatko reads the visitor's browser details (User-Agent and client hints) to find the operating system and CPU architecture. Then it compares them with the file names and types in the latest GitHub release, and skips checksums, signatures and source archives. Command-line tools such as curl and wget, and CI runners, default to Linux x64 unless a platform is given.",
  },
  {
    q: "Can I link straight to the file?",
    a: "Yes. yatko.app/dl/owner/repo sends an HTTP 302 redirect straight to the correct release file, so the download starts at once. Add ?platform= (windows, macos, linux) and ?arch= (amd64, arm64) to force a target, ?prefer= (deb, rpm, appimage, msi, dmg and more) to choose a package type, or ?libc= (musl, gnu, static) for Linux builds. yatko.app/dl/owner/repo/v1.2.3 pins a release tag.",
  },
  {
    q: "Is there an API for scripts and CI?",
    a: "Yes. yatko.app/api/link/owner/repo returns JSON with the chosen file's url, filename, size, platform, arch and version. It takes the same ?platform=, ?arch=, ?prefer= and ?libc= options as the /dl link. Unknown routes return an RFC 9457 problem+json error with a stable code, a docs link and a request id.",
  },
  {
    q: "Does Yatko host the files?",
    a: "No. Every download comes straight from GitHub Releases. Yatko only chooses the file and redirects to it, so the file you get is the exact file the maintainer published on GitHub.",
  },
  {
    q: "How do I contact Yatko?",
    a: `Email ${CONTACT_EMAIL}, or open an issue at github.com/argval/yatko for a wrong download or a bug. Yatko is an independent project by @argvalue and is not affiliated with GitHub.`,
  },
] as const;

/** Homepage FAQ (native <details>, no JS) plus its FAQPage structured data. */
export function HomeFaq() {
  return (
    <section className="space-y-6 text-left" aria-labelledby="faq-heading">
      <JsonLd
        data={{
          "@context": "https://schema.org",
          "@type": "FAQPage",
          mainEntity: FAQ.map(({ q, a }) => ({
            "@type": "Question",
            name: q,
            acceptedAnswer: { "@type": "Answer", text: a },
          })),
        }}
      />
      <h2 id="faq-heading" className="text-lg font-semibold tracking-tight text-center">
        Frequently asked questions about Yatko
      </h2>
      <div className="rounded-xl border border-border bg-surface/60 divide-y divide-border">
        {FAQ.map(({ q, a }) => (
          <details key={q} className="group">
            <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-4 px-5 py-3 text-sm font-medium tracking-tight rounded-xl focus-visible:outline-2 focus-visible:outline-offset-2 [&::-webkit-details-marker]:hidden">
              <h3>{q}</h3>
              <span
                aria-hidden
                className="text-muted transition-transform duration-150 group-open:rotate-45 motion-reduce:transition-none"
              >
                +
              </span>
            </summary>
            <p className="px-5 pb-4 text-xs text-muted leading-relaxed">{a}</p>
          </details>
        ))}
      </div>
    </section>
  );
}
