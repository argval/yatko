import { expect, test } from "bun:test";
import { versionOptions } from "./version-selector";

const release = (tag_name: string, prerelease = false) => ({ tag_name, prerelease, name: "", published_at: "" });
const tags = (...args: Parameters<typeof versionOptions>) => versionOptions(...args).map((r) => r.tag_name);

test("adds a current tag that is older than the listed releases", () => {
  expect(tags([release("v3"), release("v2")], "v1", false)).toEqual(["v3", "v2", "v1"]);
  expect(tags([release("v3"), release("v2")], "v2", false)).toEqual(["v3", "v2"]);
});

test("hides pre-releases unless the current release is one", () => {
  const releases = [release("v4-rc", true), release("v3")];
  expect(tags(releases, "v3", false)).toEqual(["v3"]);
  expect(tags(releases, "v4-rc", true)).toEqual(["v4-rc", "v3"]);
});
