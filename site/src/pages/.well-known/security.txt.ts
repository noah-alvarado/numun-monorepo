import type { APIRoute } from "astro";

// RFC 9116 security contact. Expires is stamped at build time, and the site
// rebuilds on every content or code change, so it stays in the future.
export const GET: APIRoute = ({ site }) => {
  const expires = new Date(Date.now() + 364 * 24 * 60 * 60 * 1000);
  const lines = [
    "Contact: mailto:security@numun.org",
    `Expires: ${expires.toISOString()}`,
    "Preferred-Languages: en",
    `Canonical: ${new URL("/.well-known/security.txt", site)}`,
  ];
  return new Response(lines.join("\n") + "\n", {
    headers: { "Content-Type": "text/plain; charset=utf-8" },
  });
};
