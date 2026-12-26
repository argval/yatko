/** Integration: the search form reacts to slow, failed and missing results. */
import { afterEach, beforeEach, expect, test } from "bun:test";
import { Window } from "happy-dom";
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { AppRouterContext } from "next/dist/shared/lib/app-router-context.shared-runtime";
import { HomeSearchForm } from "./home-search";

const browserGlobals = ["window", "document", "navigator", "location", "HTMLElement", "Element", "Node", "IS_REACT_ACT_ENVIRONMENT", "fetch"] as const;
let savedGlobals: [string, PropertyDescriptor | undefined][];
let windowRef: Window;
let root: Root;
let opened: string[];
let prefetched: string[];
let reply: (query: string) => Promise<Response>;

const zed = { owner: "zed-industries", repo: "zed", description: "", stars: 1, avatar_url: "" };
const wait = (ms: number) => act(async () => { await new Promise((r) => setTimeout(r, ms)); });
const text = () => windowRef.document.body.textContent;
const input = () => windowRef.document.querySelector("input")!;

/** React loads before the fake DOM exists and then misses its events, so call the handlers. */
async function fire(handler: "onChange" | "onKeyDown", event: object) {
  const key = Object.keys(input()).find((name) => name.startsWith("__reactProps$"))!;
  const props = (input() as unknown as Record<string, Record<string, (e: unknown) => void>>)[key]!;
  await act(async () => props[handler]!(event));
}
const type = (value: string) => fire("onChange", { target: { value } });
const press = (key: string) => fire("onKeyDown", { key, preventDefault() {} });

beforeEach(async () => {
  savedGlobals = browserGlobals.map((key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)]);
  windowRef = new Window({ url: "https://yatko.app/" });
  opened = [];
  prefetched = [];
  reply = async () => Response.json({ items: [zed] });
  Object.assign(globalThis, {
    window: windowRef, document: windowRef.document, navigator: windowRef.navigator, location: windowRef.location,
    HTMLElement: windowRef.HTMLElement, Element: windowRef.Element, Node: windowRef.Node, IS_REACT_ACT_ENVIRONMENT: true,
    fetch: (url: string) => reply(new URL(url, "https://yatko.app").searchParams.get("q")!),
  });
  const container = windowRef.document.createElement("div");
  windowRef.document.body.appendChild(container);
  root = createRoot(container as unknown as HTMLElement);
  const router = { prefetch: (href: string) => prefetched.push(href) };
  await act(async () => root.render(
    createElement(AppRouterContext.Provider, { value: router as never },
      createElement(HomeSearchForm, { onNavigate: (owner, repo) => opened.push(`${owner}/${repo}`), onStartNavigating: () => {} })),
  ));
});

afterEach(async () => {
  await act(async () => root.unmount());
  windowRef.close();
  for (const [key, descriptor] of savedGlobals) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor);
    else Reflect.deleteProperty(globalThis, key);
  }
});

test("Enter on a keyword opens the first result", async () => {
  await type("zed");
  expect(text()).toContain("Searching…");
  await wait(130);
  await press("Enter");
  expect(opened).toEqual(["zed-industries/zed"]);
});

test("a rate limit is shown, and Go on a short input explains itself", async () => {
  reply = async () => Response.json({ error: "x" }, { status: 429 });
  await type("zed");
  await wait(130);
  expect(text()).toContain("Too many searches");
  await press("Enter");
  expect(opened).toEqual([]);
  await type("z");
  await press("Enter");
  expect(text()).toContain("Type at least 2 characters");
});

test("a reply that arrives after Escape keeps the list closed", async () => {
  let release = (_: Response) => {};
  reply = () => new Promise((resolve) => { release = resolve; });
  await type("zed");
  await wait(130);
  await press("Escape");
  await act(async () => release(Response.json({ items: [zed] })));
  expect(input().getAttribute("aria-expanded")).toBe("false");
  expect(text()).not.toContain("zed-industries");
});

test("a typed path is prefetched once, after typing stops", async () => {
  for (const value of ["acme/t", "acme/to", "acme/tool"]) await type(value);
  await wait(300);
  expect(prefetched).toEqual([]);
  await wait(150);
  expect(prefetched).toEqual(["/acme/tool"]);
});
