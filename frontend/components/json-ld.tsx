import {
  CONTACT_EMAIL,
  CONTENT_UPDATED,
  SAME_AS,
  SITE_DESCRIPTION,
  SITE_DOMAIN,
  SITE_NAME,
  SITE_TAGLINE,
  SITE_URL,
} from "@/lib/site";

/** Organization + WebSite + SoftwareApplication graph for rich results. */
export function SiteJsonLd() {
  const jsonLd = {
    "@context": "https://schema.org",
    "@graph": [
      {
        "@type": "Organization",
        "@id": `${SITE_URL}/#organization`,
        name: SITE_NAME,
        alternateName: [SITE_DOMAIN, "Yatko App"],
        url: SITE_URL,
        logo: {
          "@type": "ImageObject",
          url: `${SITE_URL}/opengraph-image`,
        },
        description: SITE_DESCRIPTION,
        email: CONTACT_EMAIL,
        sameAs: SAME_AS,
        contactPoint: {
          "@type": "ContactPoint",
          contactType: "customer support",
          email: CONTACT_EMAIL,
          url: `${SITE_URL}/contact`,
          availableLanguage: "en",
        },
      },
      {
        "@type": "WebSite",
        "@id": `${SITE_URL}/#website`,
        url: SITE_URL,
        name: SITE_NAME,
        alternateName: [SITE_DOMAIN, "Yatko App"],
        description: SITE_DESCRIPTION,
        inLanguage: "en-US",
        dateModified: CONTENT_UPDATED,
        publisher: { "@id": `${SITE_URL}/#organization` },
      },
      {
        "@type": "SoftwareApplication",
        "@id": `${SITE_URL}/#app`,
        name: SITE_NAME,
        alternateName: SITE_DOMAIN,
        applicationCategory: "DeveloperApplication",
        operatingSystem: "Any",
        url: SITE_URL,
        description: SITE_DESCRIPTION,
        slogan: SITE_TAGLINE,
        offers: {
          "@type": "Offer",
          price: "0",
          priceCurrency: "USD",
        },
        author: { "@id": `${SITE_URL}/#organization` },
        isAccessibleForFree: true,
        dateModified: CONTENT_UPDATED,
      },
    ],
  };

  return <JsonLd data={jsonLd} />;
}

/** Renders schema.org structured data for search and answer engines.
 *  Escapes `<` so repo-controlled strings cannot close the script tag. */
export function JsonLd({ data }: { data: Record<string, unknown> }) {
  return (
    <script
      type="application/ld+json"
      dangerouslySetInnerHTML={{ __html: JSON.stringify(data).replace(/</g, "\\u003c") }}
    />
  );
}
