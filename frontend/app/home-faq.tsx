import { JsonLd } from "@/components/json-ld";
import { formatDate } from "@/components/content-page";
import { CONTACT_EMAIL, CONTENT_UPDATED } from "@/lib/site";

/** Short, direct answers. Answer engines quote these, and the same text feeds
 *  the FAQPage JSON-LD, so the visible copy and structured data never drift. */
const FAQ = [
  {
    q: "What is Yatko?",
    a: "Yatko is a free service that gives any public GitHub repository a permanent download link. The link picks the right release file for each visitor's OS and CPU.",
  },
  {
    q: "How do I get a download link for a GitHub release?",
    a: "Replace github.com with yatko.app in the repository URL. For example, github.com/zed-industries/zed becomes yatko.app/zed-industries/zed.",
  },
  {
    q: "How much does Yatko cost?",
    a: `Yatko is free, as of ${formatDate(CONTENT_UPDATED)}. There is no paid plan or sign-up.`,
  },
  {
    q: "How does Yatko pick the right file?",
    a: "Yatko detects the visitor's OS and CPU from the browser and matches them to the files in the latest GitHub release. Command-line tools such as curl default to Linux x64.",
  },
  {
    q: "Can I link straight to the file?",
    a: "Yes, yatko.app/dl/owner/repo redirects to the file that matches the visitor's OS and CPU. Mac browsers do not say which CPU they run on, so Mac visitors often get the GitHub release page instead. For them, link to yatko.app/owner/repo or add ?platform=macos&arch=arm64. You can also add ?prefer=deb to pick a package type.",
  },
  {
    q: "Is there an API for scripts and CI?",
    a: "Yes, yatko.app/api/link/owner/repo returns the download URL as JSON. It accepts the same options as the direct link.",
  },
  {
    q: "Does Yatko host the files?",
    a: "No, every download comes straight from GitHub Releases. Yatko only picks the file and redirects to it.",
  },
  {
    q: "How do I contact Yatko?",
    a: `Email ${CONTACT_EMAIL}. For bugs, open an issue at github.com/argval/yatko.`,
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
