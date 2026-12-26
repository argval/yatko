import { ContentPage, contentMetadata } from "@/components/content-page";
import { JsonLd } from "@/components/json-ld";
import { SITE_URL } from "@/lib/site";

const TITLE = "How to make a download link for a GitHub repository";
const PUBLISHED = "2026-12-11";
const UPDATED = "2026-12-26";

export const metadata = contentMetadata(
  TITLE,
  "Make a direct download link for any GitHub repository: a source code ZIP link, a latest-release file link, or one Yatko link that picks the right file for each OS.",
  "/guides/github-download-link",
);

const TOC = [
  { id: "zip", label: "How do I link to a repository's source code ZIP?" },
  { id: "release", label: "How do I link to the latest release file?" },
  { id: "any-os", label: "How do I make one link for every OS?" },
  { id: "compare", label: "Which download link should I use?" },
] as const;

export default function GithubDownloadLinkGuide() {
  return (
    <ContentPage title={TITLE} updated={UPDATED} toc={TOC}>
      <JsonLd
        data={{
          "@context": "https://schema.org",
          "@type": "TechArticle",
          headline: TITLE,
          url: `${SITE_URL}/guides/github-download-link`,
          datePublished: PUBLISHED,
          dateModified: UPDATED,
          author: { "@id": `${SITE_URL}/#organization` },
          publisher: { "@id": `${SITE_URL}/#organization` },
        }}
      />

      <p>
        A download link for a GitHub repository is a URL that leads to a file without a search
        through GitHub&apos;s pages. There are three kinds: a source code ZIP link
        (<code>github.com/owner/repo/archive/refs/heads/main.zip</code>), a link to one file in
        the latest release (<code>github.com/owner/repo/releases/latest/download/file.zip</code>),
        and a Yatko link (<code>yatko.app/owner/repo</code>) that opens a download page with the
        release file for the visitor&apos;s operating system and CPU. All three are free and need no account.
      </p>

      <h2 id="zip">How do I link to a repository&apos;s source code ZIP?</h2>
      <p>
        Use <code>https://github.com/{"{owner}"}/{"{repo}"}/archive/refs/heads/{"{branch}"}.zip</code>.
        For example, <code>github.com/sharkdp/bat/archive/refs/heads/master.zip</code> downloads
        the <code>master</code> branch of bat. For a tag, use{" "}
        <code>/archive/refs/tags/v0.24.0.zip</code>. If you do not know the default branch name,
        use <code>yatko.app/code/{"{owner}"}/{"{repo}"}</code>: it redirects to the default
        branch ZIP, and <code>?tag=v0.24.0</code> pins a release. A source ZIP contains code, not
        a ready-to-run program.
      </p>

      <h2 id="release">How do I link to the latest release file?</h2>
      <p>
        Use <code>https://github.com/{"{owner}"}/{"{repo}"}/releases/latest/download/{"{file name}"}</code>.
        GitHub redirects this to the newest release that has a file with that exact name. It
        breaks when the file name includes a version number, such as{" "}
        <code>bat-v0.24.0-x86_64-apple-darwin.tar.gz</code>, because the name changes every
        release. It also needs a separate link for each OS and CPU.
      </p>

      <h2 id="any-os">How do I make one link for every OS?</h2>
      <p>
        Replace <code>github.com</code> with <code>yatko.app</code>:{" "}
        <code>yatko.app/sharkdp/bat</code> opens a page with a download button for the
        visitor&apos;s OS and CPU, from the latest release. Version numbers in file names do not
        matter.
      </p>
      <p>
        To skip the page, use <code>yatko.app/dl/sharkdp/bat</code>. It sends a Windows visitor to
        the Windows file and a Linux visitor to the Linux file. Macs are different: Mac browsers do
        not say if the CPU is Apple Silicon or Intel, so this link often opens the GitHub release
        page instead. For Mac users, link to <code>yatko.app/sharkdp/bat</code>, which can detect
        the chip. You can also make one link per chip: add{" "}
        <code>?platform=macos&amp;arch=arm64</code> for Apple Silicon or{" "}
        <code>?platform=macos&amp;arch=amd64</code> for Intel.
      </p>
      <p>
        Scripts can call{" "}
        <code>yatko.app/api/link/sharkdp/bat?platform=linux&amp;arch=arm64</code> to get the file
        URL as JSON.
      </p>

      <h2 id="compare">Which download link should I use?</h2>
      <table>
        <thead>
          <tr>
            <th scope="col">You want</th>
            <th scope="col">Link</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>The source code</td>
            <td>
              <code>github.com/owner/repo/archive/refs/heads/main.zip</code> or{" "}
              <code>yatko.app/code/owner/repo</code>
            </td>
          </tr>
          <tr>
            <td>One fixed release file</td>
            <td>
              <code>github.com/owner/repo/releases/latest/download/file</code>
            </td>
          </tr>
          <tr>
            <td>A download page for any OS</td>
            <td>
              <code>yatko.app/owner/repo</code>
            </td>
          </tr>
          <tr>
            <td>A direct link for Windows and Linux visitors</td>
            <td>
              <code>yatko.app/dl/owner/repo</code>
            </td>
          </tr>
        </tbody>
      </table>
    </ContentPage>
  );
}
