import Link from "next/link";
import { ContentPage, contentMetadata, formatDate } from "@/components/content-page";
import { JsonLd } from "@/components/json-ld";
import { CONTACT_EMAIL, CONTENT_UPDATED, SITE_URL, TWITTER_URL } from "@/lib/site";

export const metadata = contentMetadata(
  "About",
  "What Yatko (yatko.app) does, who it is for, where it works, what it costs, and how its download links and API compare to GitHub release pages.",
  "/about",
);

const TOC = [
  { id: "what", label: "What does Yatko do?" },
  { id: "who", label: "Who is Yatko for?" },
  { id: "where", label: "Where does Yatko work?" },
  { id: "cost", label: "How much does Yatko cost?" },
  { id: "compare", label: "How does Yatko compare to GitHub links?" },
  { id: "api", label: "What are the Yatko URLs and API?" },
  { id: "team", label: "Who runs Yatko?" },
] as const;

const ROUTES = [
  ["/{owner}/{repo}", "Landing page with a download button for the visitor's platform"],
  ["/dl/{owner}/{repo}", "302 redirect to the matching release file, or to the GitHub release page if no match is certain"],
  ["/dl/{owner}/{repo}/{tag}", "Same, for a specific release tag"],
  ["/code/{owner}/{repo}", "Source code ZIP of the default branch (?tag= pins a release)"],
  ["/api/link/{owner}/{repo}", "JSON with the chosen file's URL, name, size, platform and arch"],
  ["/api/releases/{owner}/{repo}", "JSON list of recent releases (tag, date, pre-release flag)"],
] as const;

export default function AboutPage() {
  return (
    <ContentPage title="About Yatko" toc={TOC}>
      <JsonLd
        data={{
          "@context": "https://schema.org",
          "@type": "AboutPage",
          url: `${SITE_URL}/about`,
          name: "About Yatko",
          dateModified: CONTENT_UPDATED,
          about: { "@id": `${SITE_URL}/#organization` },
        }}
      />

      <h2 id="what">What does Yatko do?</h2>
      <p>
        Yatko (yatko.app) gives every public GitHub repository a permanent download link that
        picks the right release file for each visitor. You replace <code>github.com</code> with{" "}
        <code>yatko.app</code> in a repository URL, so <code>github.com/sharkdp/bat</code> becomes{" "}
        <code>yatko.app/sharkdp/bat</code>. Yatko reads the latest GitHub release, detects the
        visitor&apos;s operating system (Windows, macOS, Linux) and CPU architecture (x64, ARM64,
        ARM, x86), and sends them to the matching file. The download itself always comes from
        GitHub Releases; Yatko does not host or change any file.
      </p>

      <h2 id="who">Who is Yatko for?</h2>
      <p>
        Yatko is for two groups. <strong>Open-source maintainers</strong> use it to put one
        download link or a &ldquo;Get it on Yatko&rdquo; badge in a README or website instead of
        a release page with 15 or more files. <strong>Users</strong> use it to get the right
        binary for their computer without reading file names such as{" "}
        <code>x86_64-unknown-linux-musl</code>. Scripts and CI pipelines use the JSON API to
        resolve the newest file for a given platform.
      </p>

      <h2 id="where">Where does Yatko work?</h2>
      <p>
        Yatko works worldwide. It runs on Vercel in three regions (Washington, D.C., USA; London,
        UK; Singapore) and works with any public repository on github.com. It does not support
        private repositories, GitLab, or other hosts.
      </p>

      <h2 id="cost">How much does Yatko cost?</h2>
      <p>
        Yatko is free, as of {formatDate(CONTENT_UPDATED)}. There is no paid plan, no account and
        no sign-up. A fair-use limit per IP address protects the service from abuse. The source
        code is MIT-licensed. See the{" "}
        <Link href="/terms">terms</Link>.
      </p>

      <h2 id="compare">How does Yatko compare to GitHub links?</h2>
      <table>
        <thead>
          <tr>
            <th scope="col">Feature</th>
            <th scope="col">Yatko link</th>
            <th scope="col">GitHub releases page</th>
            <th scope="col">GitHub /releases/latest/download/&lt;file&gt;</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <th scope="row">Picks file by OS and CPU</th>
            <td>Yes</td>
            <td>No, user chooses</td>
            <td>No, one fixed file</td>
          </tr>
          <tr>
            <th scope="row">Works when file names change each version</th>
            <td>Yes</td>
            <td>Yes</td>
            <td>No</td>
          </tr>
          <tr>
            <th scope="row">One link for all platforms</th>
            <td>Yes</td>
            <td>Yes</td>
            <td>No, one link per file</td>
          </tr>
          <tr>
            <th scope="row">JSON API for scripts</th>
            <td>Yes</td>
            <td>GitHub REST API (rate-limited)</td>
            <td>No</td>
          </tr>
          <tr>
            <th scope="row">Cost</th>
            <td>Free</td>
            <td>Free</td>
            <td>Free</td>
          </tr>
        </tbody>
      </table>

      <h2 id="api">What are the Yatko URLs and API?</h2>
      <p>
        All routes take the same <code>owner/repo</code> path as GitHub. <code>/dl</code> and{" "}
        <code>/api/link</code> accept <code>?platform=</code> (windows, macos, linux),{" "}
        <code>?arch=</code> (amd64, arm64, arm, 386), <code>?prefer=</code> (deb, rpm, appimage,
        msi, dmg and more) and <code>?libc=</code> (musl, gnu, static). Without them, browsers are
        detected from the User-Agent, and curl, wget and CI default to Linux x64.
      </p>
      <table>
        <thead>
          <tr>
            <th scope="col">URL</th>
            <th scope="col">What it returns</th>
          </tr>
        </thead>
        <tbody>
          {ROUTES.map(([route, what]) => (
            <tr key={route}>
              <td>
                <code>{route}</code>
              </td>
              <td>{what}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p>
        Example: <code>curl -s &quot;https://yatko.app/api/link/sharkdp/bat?platform=linux&amp;arch=arm64&quot;</code>{" "}
        returns JSON with <code>url</code>, <code>filename</code>, <code>size</code>,{" "}
        <code>platform</code>, <code>arch</code> and <code>version</code>. An unknown route returns
        HTTP 404 as <code>application/problem+json</code> (RFC 9457) with a stable{" "}
        <code>code</code>, a <code>docs</code> link to this section and a <code>request_id</code>.
      </p>

      <h2 id="team">Who runs Yatko?</h2>
      <p>
        Yatko is an independent open-source project by <a href={TWITTER_URL} target="_blank" rel="noopener noreferrer">@argvalue</a>.
        It is not affiliated with GitHub, Inc. To reach the maintainer, email{" "}
        <a href={`mailto:${CONTACT_EMAIL}`}>{CONTACT_EMAIL}</a> or see the{" "}
        <Link href="/contact">contact page</Link>.
      </p>
    </ContentPage>
  );
}
