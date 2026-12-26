import { expect, test } from "bun:test";
import { contentMetadata } from "./content-page";

test("contentMetadata sets the canonical URL and social card images", () => {
  const meta = contentMetadata("About", "What Yatko does.", "/about");

  expect(meta.alternates?.canonical).toBe("/about");
  expect(meta.openGraph).toMatchObject({ url: "/about", images: ["/opengraph-image"] });
  expect(meta.twitter).toMatchObject({ images: ["/twitter-image"] });
});
