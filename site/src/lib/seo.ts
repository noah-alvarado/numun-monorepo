// Search-engine policy. Only the production build (SITE_INDEXABLE=true, set
// by .github/workflows/site.yml for prod) is open to search engines; test, PR
// previews and local builds are blocked in robots.txt and marked noindex.

export function robotsTxt(opts: { indexable: boolean; site: URL }): string {
  const lines = opts.indexable
    ? [
        "User-agent: *",
        "Allow: /",
        "",
        `Sitemap: ${new URL("/sitemap-index.xml", opts.site)}`,
      ]
    : [
        "# Not the production site (numun.org).",
        "User-agent: *",
        "Disallow: /",
      ];
  return lines.join("\n") + "\n";
}

// The <meta name="robots"> value for a page, or undefined for none.
export function robotsMeta(opts: {
  indexable: boolean;
  noindex?: boolean;
}): string | undefined {
  if (!opts.indexable) return "noindex, nofollow";
  return opts.noindex ? "noindex" : undefined;
}

export function absoluteUrl(pathOrUrl: string, site: URL): string {
  return new URL(pathOrUrl, site).toString();
}

// JSON-LD for a <script type="application/ld+json">; "<" is escaped so CMS
// text can't close the script element.
export function jsonLd(data: unknown): string {
  return JSON.stringify(data).replace(/</g, "\\u003c");
}
