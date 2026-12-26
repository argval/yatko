import Head from "next/head";
import { LoadError } from "@/components/load-error";
import { themeScript } from "@/lib/theme-script";

/**
 * Static fallback for requests served by the Pages Router. App Router
 * release pages can render the same card in their error boundary.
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
