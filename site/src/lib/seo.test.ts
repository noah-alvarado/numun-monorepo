import { describe, expect, it } from "vitest";

import { absoluteUrl, jsonLd, robotsMeta, robotsTxt } from "./seo";

const site = new URL("https://numun.org");

describe("robotsTxt", () => {
  it("opens production and points at the sitemap", () => {
    expect(robotsTxt({ indexable: true, site })).toBe(
      "User-agent: *\nAllow: /\n\nSitemap: https://numun.org/sitemap-index.xml\n",
    );
  });

  it("blocks everything else", () => {
    const txt = robotsTxt({
      indexable: false,
      site: new URL("https://test.numun.org"),
    });
    expect(txt).toContain("User-agent: *\nDisallow: /\n");
    expect(txt).not.toContain("Sitemap:");
  });
});

describe("robotsMeta", () => {
  it("marks every non-production page noindex", () => {
    expect(robotsMeta({ indexable: false })).toBe("noindex, nofollow");
    expect(robotsMeta({ indexable: false, noindex: true })).toBe(
      "noindex, nofollow",
    );
  });

  it("leaves production pages alone unless they opt out", () => {
    expect(robotsMeta({ indexable: true })).toBeUndefined();
    expect(robotsMeta({ indexable: true, noindex: true })).toBe("noindex");
  });
});

describe("absoluteUrl", () => {
  it("resolves upload paths against the site", () => {
    expect(absoluteUrl("/uploads/images/og-default.jpg", site)).toBe(
      "https://numun.org/uploads/images/og-default.jpg",
    );
    expect(absoluteUrl("https://cdn.example/x.jpg", site)).toBe(
      "https://cdn.example/x.jpg",
    );
  });
});

describe("jsonLd", () => {
  it("can't close the script element", () => {
    const out = jsonLd({ name: "</script><script>alert(1)</script>" });
    expect(out).not.toContain("</script>");
    expect(JSON.parse(out).name).toBe("</script><script>alert(1)</script>");
  });
});
