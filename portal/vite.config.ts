// Vitest config lives alongside vite config; importing defineConfig from
// "vitest/config" (instead of "vite") makes TypeScript accept the `test`
// block while preserving the underlying Vite UserConfig shape.
import { defineConfig } from "vitest/config";
import type { Plugin } from "vite";
import solid from "vite-plugin-solid";
import tailwindcss from "@tailwindcss/vite";
import { sentryVitePlugin } from "@sentry/vite-plugin";
import { readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { fileURLToPath, URL } from "node:url";

import { robotsTxt, signInPage } from "./src/lib/sign-in-page";

// Set only by the deploy workflow (portal.yml). Without it, builds keep plain
// public source maps and never talk to Sentry. See docs/runbooks/sentry-setup.md.
const uploadSourceMaps = !!process.env.SENTRY_AUTH_TOKEN;

// The dev and preview servers proxy API paths to the plain-HTTP Go API
// (`make dev-api`, LOCAL_HTTP=true), putting it on the portal's origin: that
// server sends no CORS headers — API Gateway adds those in prod.
const apiProxy = { "^/(numun\\.v1\\.|v1/)": "http://localhost:3000" };

// Every route serves index.html, which is noindex. The build also writes
// sign-in.html (portal.yml uploads it as the S3 key `sign-in`), which in prod
// leaves the noindex out so the sign-in page can show in search, plus a
// robots.txt that blocks crawlers outside prod.
function searchPages(): Plugin {
  const indexable = process.env.VITE_ENV_NAME === "prod";
  const site = process.env.VITE_SITE_BASE_URL;
  let outDir = "dist";
  return {
    name: "numun-search-pages",
    apply: "build",
    configResolved(config) {
      outDir = resolve(config.root, config.build.outDir);
    },
    async closeBundle() {
      const html = await readFile(resolve(outDir, "index.html"), "utf8");
      const canonical = site
        ? `https://portal.${new URL(site).host}/sign-in`
        : undefined;
      await writeFile(
        resolve(outDir, "sign-in.html"),
        signInPage(html, { indexable, canonical }),
      );
      await writeFile(resolve(outDir, "robots.txt"), robotsTxt(indexable));
    },
  };
}

export default defineConfig({
  plugins: [
    solid(),
    tailwindcss(),
    searchPages(),
    // Must stay last so it sees the final bundle.
    uploadSourceMaps &&
      sentryVitePlugin({
        org: "numun",
        project: "numun-frontend",
        authToken: process.env.SENTRY_AUTH_TOKEN,
        release: {
          name: process.env.VITE_RELEASE_VERSION,
          // Shallow CI checkout; suspect commits come from the GitHub code mapping.
          setCommits: false,
        },
        // Maps go to Sentry only, not to the public bucket.
        sourcemaps: { filesToDeleteAfterUpload: ["./dist/**/*.map"] },
        telemetry: false,
        // A Sentry outage shouldn't block a deploy; it only costs symbolication.
        errorHandler: (err) =>
          console.warn("::warning::Sentry source map upload failed:", err),
      }),
  ],
  // amazon-cognito-identity-js pulls in buffer@4, which reads Node's `global` at module init.
  define: {
    global: "globalThis",
  },
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: apiProxy,
  },
  // `vite preview` serves the e2e build (see /e2e).
  preview: {
    port: 4173,
    strictPort: true,
    proxy: apiProxy,
  },
  build: {
    target: "es2022",
    // "hidden" omits the sourceMappingURL comment for maps deleted after upload.
    sourcemap: uploadSourceMaps ? "hidden" : true,
  },
  test: {
    // No DOM tests in v1 — keep the environment "node" so vitest doesn't
    // demand jsdom/happy-dom as peer deps. Switch to "jsdom" when a
    // component test lands.
    environment: "node",
  },
});
