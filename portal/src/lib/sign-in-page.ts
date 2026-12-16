// Builds the /sign-in copy of the app shell. Every other route serves
// index.html, which is noindex; in prod this copy drops that so the sign-in
// page can show in search. vite.config.ts writes it at build time.

const description =
  "Sign in to the NUMUN portal to register your delegation, manage your delegates and keep up with the conference.";

export function signInPage(
  indexHtml: string,
  opts: { indexable: boolean; canonical?: string },
): string {
  const robots = /\s*<meta name="robots"[^>]*>/;
  if (
    !robots.test(indexHtml) ||
    !indexHtml.includes("<title>NUMUN Portal</title>")
  ) {
    throw new Error(
      "portal index.html no longer has the expected <title> and robots meta",
    );
  }
  const head = [
    "<title>Sign in · NUMUN Portal</title>",
    `<meta name="description" content="${description}" />`,
    ...(opts.canonical
      ? [`<link rel="canonical" href="${opts.canonical}" />`]
      : []),
  ].join("\n    ");
  const html = indexHtml.replace("<title>NUMUN Portal</title>", head);
  return opts.indexable ? html.replace(robots, "") : html;
}

export function robotsTxt(indexable: boolean): string {
  return indexable
    ? "User-agent: *\nAllow: /\n"
    : "User-agent: *\nDisallow: /\n";
}
