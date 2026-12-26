import assert from "node:assert/strict";
import { rm } from "node:fs/promises";
import { createInterface } from "node:readline";
import { Readable } from "node:stream";
import { fileURLToPath } from "node:url";

const frontendDir = fileURLToPath(new URL("../", import.meta.url));
const nextCli = "node_modules/next/dist/bin/next";
const owner = "release-smoke";
const release = {
  tag_name: "v1.2.3-smoke",
  name: "Smoke test release",
  body: "",
  published_at: "2026-01-01T00:00:00Z",
  prerelease: false,
  assets: [{
    name: "app-linux-x86_64.tar.gz",
    browser_download_url: "https://example.invalid/app-linux-x86_64.tar.gz",
    size: 2048,
    download_count: 1,
  }],
};

let outage = false;
let backendCalls = 0;

// Serve stable releases and failure responses without calling GitHub or Vercel.
const backend = Bun.serve({
  hostname: "127.0.0.1",
  port: 0,
  fetch(request) {
    const path = new URL(request.url).pathname;
    if (path.startsWith("//")) {
      // Mirror Vercel's edge router, which canonicalizes leading "//" with 308.
      return new Response(null, { status: 308, headers: { Location: path.replace(/^\/+/, "/") } });
    }
    backendCalls++;
    if (outage) return new Response(null, { status: 503 });
    switch (path) {
      case `/api/release/${owner}/healthy`:
        return Response.json(release);
      case `/api/readme/${owner}/healthy`:
        return Response.json({ readme: "" });
      case `/api/release/${owner}/empty-assets`:
        return Response.json({ ...release, assets: [] });
      case `/api/release/${owner}/unavailable`:
        return new Response(null, { status: 503 });
      default:
        return Response.json({ reason: "no_releases" }, { status: 404 });
    }
  },
});

const env = {
  ...process.env,
  // Vercel service bindings inject BACKEND_URL with a trailing slash.
  BACKEND_URL: `${backend.url.origin}/`,
  NEXT_TELEMETRY_DISABLED: "1",
};

// Next logs the port assigned by the OS when it starts on port zero.
function frontendOrigin(server) {
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => reject(new Error("Next.js did not start within 20 seconds")), 20_000);
    const lines = createInterface({ input: Readable.fromWeb(server.stdout) });
    lines.on("line", (line) => {
      console.log(line);
      const address = line.match(/Local:\s+(http:\/\/127\.0\.0\.1:\d+)/)?.[1];
      if (address) {
        clearTimeout(timeout);
        resolve(address);
      }
    });
    server.exited.then((code) => {
      clearTimeout(timeout);
      reject(new Error(`Next.js exited with code ${code}`));
    }, reject);
  });
}

async function startFrontend() {
  frontend = Bun.spawn(["node", nextCli, "start", "--hostname", "127.0.0.1", "--port", "0"], {
    cwd: frontendDir, env, stdout: "pipe", stderr: "inherit",
  });
  return frontendOrigin(frontend);
}

async function stopFrontend() {
  frontend?.kill();
  await frontend?.exited;
}

function get(url) {
  return fetch(url, { redirect: "error", signal: AbortSignal.timeout(20_000) });
}

let frontend;
try {
  const build = Bun.spawn(["node", nextCli, "build"], {
    cwd: frontendDir, env, stdout: "inherit", stderr: "inherit",
  });
  assert.equal(await build.exited, 0, "Next.js build failed");

  let origin = await startFrontend();
  const probes = [
    { path: `${owner}/unavailable`, status: 500, text: "Couldn&#x27;t load this page" },
    { path: `${owner}/no-release`, status: 404, text: "No releases yet" },
    { path: `p/${owner}/healthy/v0-typo`, status: 404, text: "Release not found" },
    { path: `${owner}/empty-assets`, status: 200, text: release.tag_name },
    { path: `${owner}/healthy`, status: 200, text: release.tag_name, hasRelease: true },
  ];

  for (const { path, status, text, hasRelease = false } of probes) {
    const response = await get(`${origin}/${path}`);
    assert.equal(response.status, status, `${path} status`);
    const html = await response.text();
    // The App Router can send a 500 shell and render the retry card on hydration.
    const errorShell = html.includes('id="__next_error__"');
    if (status === 500 && errorShell) {
      const fallback = await get(`${origin}/500`);
      assert.equal(fallback.status, 500);
      assert.ok((await fallback.text()).includes(text), "static 500 should show the retry card");
    } else {
      assert.ok(html.includes(text), `${path} should render ${text}`);
    }
    assert.equal(html.includes(`data-yatko-release="${path}"`), hasRelease, `${path} release signal`);
    assert.equal(/<meta name="robots" content="noindex"/.test(html), status === 404 || errorShell, `${path} noindex`);
    console.log(`Passed /${path}`);
  }

  const callsBefore = backendCalls;
  for (const path of ["wp-content/setup.php", "bad_owner/repo"]) {
    assert.equal((await get(`${origin}/${path}`)).status, 404, `${path} status`);
  }
  assert.equal(backendCalls, callsBefore, "impossible repos must not reach the backend");
  console.log("Passed scanner paths");

  // Next 16.5 persists the generation time across restarts. Age only the
  // smoke fixture so the next request must regenerate it during the outage.
  await stopFrontend();
  const pages = new Bun.Glob(`.next/server/**/p/${owner}/healthy.meta`);
  for await (const path of pages.scan({ cwd: frontendDir, absolute: true })) {
    const meta = await Bun.file(path).json();
    meta.routeCacheLastModified = Date.now() - 2 * 60 * 60 * 1000;
    await Bun.write(path, JSON.stringify(meta));
  }
  await rm(new URL("../.next/cache/fetch-cache", import.meta.url), { recursive: true, force: true });
  outage = true;
  origin = await startFrontend();
  await Bun.sleep(1_100);
  const callsBeforeOutage = backendCalls;
  for (let visit = 0; visit < 3; visit++) {
    const response = await get(`${origin}/${owner}/healthy`);
    assert.equal(response.status, 200, "cached page during an outage");
    assert.ok((await response.text()).includes(`data-yatko-release="${owner}/healthy"`), "outage must not replace a good page");
    await Bun.sleep(500);
  }
  assert.ok(backendCalls > callsBeforeOutage, "the outage check must attempt a regeneration");
  console.log("Passed backend outage");
} finally {
  await stopFrontend();
  backend.stop(true);
}
