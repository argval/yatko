const STEPS = [
  {
    title: "Swap the domain",
    path: "github.com/owner/repo → yatko.app/owner/repo",
    body: "Opens a download page with the right file for the visitor's computer.",
  },
  {
    title: "Link straight to the file",
    path: "yatko.app/dl/owner/repo",
    body: "Redirects to the file that matches the visitor's computer. If Yatko cannot tell which file fits, it opens the GitHub release page.",
  },
  {
    title: "Use the API in scripts",
    path: "yatko.app/api/link/owner/repo",
    body: "Returns the file URL as JSON for CI and install scripts.",
  },
] as const;

/** Three numbered steps: the domain swap first, then the direct link, then the API. */
export function HomeHowItWorks() {
  return (
    <section className="space-y-6 text-left" aria-labelledby="how-heading">
      <h2 id="how-heading" className="text-lg font-semibold tracking-tight text-center">
        How do I use Yatko?
      </h2>
      <ol className="grid gap-3">
        {STEPS.map((step, i) => (
          <li key={step.title} className="flex gap-4 rounded-xl border border-border bg-surface/60 p-5">
            <span aria-hidden className="font-mono text-sm text-muted">
              {i + 1}
            </span>
            <div className="min-w-0 space-y-2">
              <h3 className="text-sm font-medium tracking-tight">{step.title}</h3>
              <p className="text-xs text-muted/80 font-mono break-all">{step.path}</p>
              <p className="text-xs text-muted leading-relaxed">{step.body}</p>
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}
