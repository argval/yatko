import { ImageResponse } from "next/og";
import { outfitFontOption } from "@/lib/og-font";
import { getRepoMeta, reportOptionalFailure } from "./backend";

export const size = { width: 1200, height: 630 };
export const contentType = "image/png";
export const alt = "Yatko download page preview";
/** Match release-page ISR (literal required for Next segment config). */
export const revalidate = 3600;

/** Enables on-demand ISR. No seeds: images built without a backend lack repo data. */
export function generateStaticParams() {
  return [];
}

const TITLE_WIDTH = 930;

/** Shrinks long names to fit one line. Below 28px the name wraps instead. */
function titleFontSize(name: string): number {
  const averageGlyphWidth = 0.58;
  return Math.max(28, Math.min(64, Math.floor(TITLE_WIDTH / (name.length * averageGlyphWidth))));
}

type Props = { params: Promise<{ owner: string; repo: string }> };

export default async function Image({ params }: Props) {
  const { owner, repo } = await params;
  const repoMeta = await getRepoMeta(owner, repo).catch(async (error: unknown) => {
    await reportOptionalFailure(error);
    return null;
  });
  const description = repoMeta?.description;
  const avatarUrl = repoMeta?.avatar_url;
  const tagline =
    description && description.length > 140
      ? description.slice(0, 140).trimEnd() + "…"
      : description || "Download the latest release";

  return new ImageResponse(
    (
      <div
        style={{
          width: "100%",
          height: "100%",
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          justifyContent: "center",
          background: "#09090b",
          color: "#fafafa",
          fontFamily: "Outfit",
          padding: "0 80px",
        }}
      >
        <div style={{ display: "flex", fontSize: 28, color: "#a1a1aa", marginBottom: 28 }}>yatko.app</div>
        <div style={{ display: "flex", alignItems: "center", gap: 24 }}>
          {avatarUrl && (
            // eslint-disable-next-line @next/next/no-img-element
            <img src={avatarUrl} width={80} height={80} style={{ borderRadius: 18 }} />
          )}
          <div
            style={{
              display: "flex",
              flexWrap: "wrap",
              maxWidth: TITLE_WIDTH,
              fontSize: titleFontSize(`${owner}/${repo}`),
              fontWeight: 600,
              wordBreak: "break-all",
            }}
          >
            <span style={{ color: "#a1a1aa" }}>{owner}/</span>
            <span>{repo}</span>
          </div>
        </div>
        <div style={{ display: "flex", fontSize: 26, color: "#a1a1aa", marginTop: 28, maxWidth: 900, textAlign: "center" }}>
          {tagline}
        </div>
      </div>
    ),
    {
      ...size,
      fonts: [outfitFontOption],
    },
  );
}
