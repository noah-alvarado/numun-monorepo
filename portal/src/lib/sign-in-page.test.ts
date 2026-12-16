import { describe, expect, it } from "vitest";

import { robotsTxt, signInPage } from "@/lib/sign-in-page";

const shell = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="robots" content="noindex, nofollow" />
    <title>NUMUN Portal</title>
    <script type="module" crossorigin src="/assets/index-abc123.js"></script>
  </head>
  <body><div id="root"></div></body>
</html>`;

describe("signInPage", () => {
  it("makes the prod sign-in page indexable", () => {
    const html = signInPage(shell, {
      indexable: true,
      canonical: "https://portal.numun.org/sign-in",
    });
    expect(html).not.toContain('name="robots"');
    expect(html).toContain("<title>Sign in · NUMUN Portal</title>");
    expect(html).toContain('<meta name="description" content="Sign in to');
    expect(html).toContain(
      '<link rel="canonical" href="https://portal.numun.org/sign-in" />',
    );
    expect(html).toContain('src="/assets/index-abc123.js"');
  });

  it("keeps non-prod sign-in pages out of search", () => {
    const html = signInPage(shell, { indexable: false });
    expect(html).toContain(
      '<meta name="robots" content="noindex, nofollow" />',
    );
    expect(html).toContain("<title>Sign in · NUMUN Portal</title>");
    expect(html).not.toContain('rel="canonical"');
  });

  it("fails the build if the shell changes shape", () => {
    expect(() =>
      signInPage(shell.replace(/\s*<meta name="robots"[^>]*>/, ""), {
        indexable: true,
      }),
    ).toThrow();
  });
});

describe("robotsTxt", () => {
  it("opens prod and blocks everything else", () => {
    expect(robotsTxt(true)).toBe("User-agent: *\nAllow: /\n");
    expect(robotsTxt(false)).toBe("User-agent: *\nDisallow: /\n");
  });
});
