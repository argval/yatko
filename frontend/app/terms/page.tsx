import Link from "next/link";
import { ContentPage, contentMetadata } from "@/components/content-page";
import { CONTACT_EMAIL, GITHUB_REPO_URL } from "@/lib/site";

export const metadata = contentMetadata(
  "Terms of use",
  "Terms of use for Yatko (yatko.app): a free service, provided as is, for download links to public GitHub releases.",
  "/terms",
);

const TOC = [
  { id: "service", label: "What is the service?" },
  { id: "cost", label: "Does Yatko cost anything?" },
  { id: "use", label: "What use is allowed?" },
  { id: "files", label: "Who is responsible for the files?" },
  { id: "warranty", label: "Is there a warranty?" },
  { id: "changes", label: "Can these terms change?" },
] as const;

export default function TermsPage() {
  return (
    <ContentPage title="Terms of use" toc={TOC}>
      <p>
        These terms apply when you use yatko.app, its download links and its API. By using Yatko
        you agree to them. Read the <Link href="/privacy">privacy policy</Link> for how data is
        handled.
      </p>

      <h2 id="service">What is the service?</h2>
      <p>
        Yatko makes download links for releases of public GitHub repositories. It chooses a file
        and redirects you to GitHub. It is an independent project and is not affiliated with
        GitHub, Inc.
      </p>

      <h2 id="cost">Does Yatko cost anything?</h2>
      <p>
        No. Yatko is free and has no accounts, sign-up or payments. Any change to this would be
        posted on this page first.
      </p>

      <h2 id="use">What use is allowed?</h2>
      <p>
        You may link to Yatko from any website, README, script or CI pipeline. Do not use Yatko
        to overload GitHub or Yatko, to get around rate limits, or to distribute malware. Yatko
        applies per-IP rate limits and may block traffic that harms the service.
      </p>

      <h2 id="files">Who is responsible for the files?</h2>
      <p>
        Repository owners publish and control every release file. Yatko does not host or change
        files. It may read a file&apos;s contents to work out which platform it is for, but it
        cannot promise that a file is safe. Check checksums when a project publishes them. To report a link that points to harmful content, email{" "}
        <a href={`mailto:${CONTACT_EMAIL}`}>{CONTACT_EMAIL}</a>.
      </p>

      <h2 id="warranty">Is there a warranty?</h2>
      <p>
        No. Yatko is provided &ldquo;as is&rdquo;, without warranty of any kind, and may change or
        stop at any time. To the extent the law allows, the maintainer is not liable for losses
        from using it. The source code is available under the{" "}
        <a href={`${GITHUB_REPO_URL}/blob/main/LICENSE`} target="_blank" rel="noopener noreferrer">
          MIT License
        </a>
        .
      </p>

      <h2 id="changes">Can these terms change?</h2>
      <p>
        Yes. Changes are posted on this page with a new &ldquo;Last updated&rdquo; date. Questions
        go to <a href={`mailto:${CONTACT_EMAIL}`}>{CONTACT_EMAIL}</a>.
      </p>
    </ContentPage>
  );
}
