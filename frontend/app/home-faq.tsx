import { JsonLd } from "@/components/json-ld";

/** Short, direct answers. Answer engines quote these, and the same text feeds
 *  the FAQPage JSON-LD, so the visible copy and structured data never drift. */
const FAQ = [
  {
    q: "What is Yatko?",
    a: "Yatko gives any public GitHub repository a permanent download link. The link picks the right release file for each visitor's operating system and CPU architecture.",
  },
  {
    q: "How do I get a download link for a GitHub release?",
    a: "Replace github.com with yatko.app in the repository URL. For example, github.com/zed-industries/zed becomes yatko.app/zed-industries/zed. No sign-up or setup is needed.",
  },
  {
    q: "How does Yatko pick the right file?",
    a: "Yatko reads the visitor's browser or client details to find the OS (Windows, macOS, Linux) and architecture (x64, ARM). Then it matches them against the file names in the latest GitHub release.",
  },
  {
    q: "Can I link straight to the file?",
    a: "Yes. yatko.app/dl/owner/repo redirects to the correct binary. Add ?platform= or ?prefer=deb, dmg, msi and so on to choose a specific build.",
  },
  {
    q: "Is there an API for scripts and CI?",
    a: "Yes. yatko.app/api/link/owner/repo returns JSON with the resolved download URL.",
  },
  {
    q: "Does Yatko host the files?",
    a: "No. Every download comes straight from GitHub Releases. Yatko only chooses the file and redirects to it.",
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
        Questions
      </h2>
      <div className="rounded-xl border border-border bg-surface/60 divide-y divide-border">
        {FAQ.map(({ q, a }) => (
          <details key={q} className="group">
            <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-4 px-5 py-3 text-sm font-medium tracking-tight rounded-xl focus-visible:outline-2 focus-visible:outline-offset-2 [&::-webkit-details-marker]:hidden">
              {q}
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
