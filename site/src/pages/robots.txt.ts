import type { APIRoute } from "astro";

import { robotsTxt } from "../lib/seo";

declare const __SITE_INDEXABLE__: boolean;

export const GET: APIRoute = ({ site }) =>
  new Response(robotsTxt({ indexable: __SITE_INDEXABLE__, site: site! }), {
    headers: { "Content-Type": "text/plain; charset=utf-8" },
  });
