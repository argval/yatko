import Head from "next/head";
import { LoadError } from "@/components/load-error";
import { themeScript } from "@/lib/theme-script";

/**
 * Static page for every HTTP 500. A release page that fails before it was ever
 * cached ends here, because app/error.tsx does not run for static generation.
 * The App Router has no way to customise this page.
 */
export default function ServerError() {
  return (
    <>
      <Head>
        <title>Couldn&apos;t load this page · Yatko</title>
        <script dangerouslySetInnerHTML={{ __html: themeScript }} />
      </Head>
      <div className="min-h-screen flex flex-col">
        <LoadError />
      </div>
    </>
  );
}
