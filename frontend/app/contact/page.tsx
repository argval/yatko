import { ContentPage, contentMetadata } from "@/components/content-page";
import { JsonLd } from "@/components/json-ld";
import { CONTACT_EMAIL, CONTENT_UPDATED, GITHUB_REPO_URL, SITE_URL, TWITTER_URL } from "@/lib/site";

export const metadata = contentMetadata(
  "Contact",
  `How to contact Yatko (yatko.app): email ${CONTACT_EMAIL}, report bugs on GitHub, or message @argvalue on X.`,
  "/contact",
);

export default function ContactPage() {
  return (
    <ContentPage title="Contact Yatko">
      <JsonLd
        data={{
          "@context": "https://schema.org",
          "@type": "ContactPage",
          url: `${SITE_URL}/contact`,
          name: "Contact Yatko",
          dateModified: CONTENT_UPDATED,
          about: { "@id": `${SITE_URL}/#organization` },
        }}
      />

      <h2 id="email">How do I contact Yatko?</h2>
      <p>
        Email the Yatko maintainer at <a href={`mailto:${CONTACT_EMAIL}`}>{CONTACT_EMAIL}</a>.
        This address handles questions, privacy requests, takedown requests and partnership
        enquiries. Yatko is run by one person, so replies can take a few days.
      </p>

      <h2 id="bugs">How do I report a wrong download or a bug?</h2>
      <p>
        Open an issue at{" "}
        <a href={`${GITHUB_REPO_URL}/issues/new`} target="_blank" rel="noopener noreferrer">
          github.com/argval/yatko/issues
        </a>
        . Include the Yatko link, your operating system and CPU (for example &ldquo;macOS on Apple
        Silicon&rdquo;) and the file you expected. GitHub issues are public, so leave out personal
        details.
      </p>

      <h2 id="social">Is Yatko on social media?</h2>
      <p>
        Yes. Updates are posted on X at{" "}
        <a href={TWITTER_URL} target="_blank" rel="noopener noreferrer">
          @argvalue
        </a>
        , and direct messages are open there.
      </p>
    </ContentPage>
  );
}
