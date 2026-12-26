import type { AppProps } from "next/app";
import "../app/globals.css";

/** Only pages/500.tsx uses the Pages Router. This gives it the site styles. */
export default function PagesApp({ Component, pageProps }: AppProps) {
  return <Component {...pageProps} />;
}
