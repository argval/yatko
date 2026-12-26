import { expect, test } from "bun:test";
import { encodeTag, releasePath, tagFromParams } from "./tag-path";

test("encodes special characters but keeps slashes", () => {
  expect(encodeTag("@changesets/cli@2.29.0")).toBe("%40changesets/cli%402.29.0");
  expect(encodeTag("v1+build")).toBe("v1%2Bbuild");
});

test("page links survive the round trip through Next's encoded params", () => {
  for (const tag of ["v1.0.0", "@scope/pkg@1.0.0", "v1+build", "pkg/v1", "100%", "a%25b", "v1#2"]) {
    const segments = releasePath("o", "r", tag).split("/").slice(4);
    expect(tagFromParams(segments)).toBe(tag);
  }
});

test("reads typed URLs, encoded slashes and malformed escapes", () => {
  expect(tagFromParams(undefined)).toBeUndefined();
  expect(tagFromParams(["pkg%2Fv1"])).toBe("pkg/v1");
  expect(tagFromParams(["%40scope", "pkg%401.0.0"])).toBe("@scope/pkg@1.0.0");
  expect(tagFromParams(["100%"])).toBe("100%");
});
