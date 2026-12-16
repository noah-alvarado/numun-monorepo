import type { ImageMetadata } from "astro";

// Decap links media as /uploads/<path> (cms/config.yml public_folder). Raster
// images under content/uploads can be handed to astro:assets for resizing
// and WebP; they're imported lazily so the build only emits the ones a page
// uses. GIFs (possibly animated) and SVGs stay as plain files.
const loaders = import.meta.glob<ImageMetadata>(
  "../../../content/uploads/**/*.{jpg,jpeg,png,webp,JPG,JPEG,PNG,WEBP}",
  { import: "default" },
);

const byPublicPath = new Map<string, () => Promise<ImageMetadata>>();
for (const [file, load] of Object.entries(loaders)) {
  const at = file.indexOf("/content/uploads/");
  byPublicPath.set(file.slice(at + "/content".length), load);
}

// resolveUpload returns the bundled image for a CMS path like
// /uploads/images/foo.jpg, or undefined for anything else (remote URLs, SVGs,
// files not in the repo).
export async function resolveUpload(
  src: string,
): Promise<ImageMetadata | undefined> {
  let path: string;
  try {
    path = decodeURI(src.split(/[?#]/)[0]);
  } catch {
    return undefined;
  }
  const load = byPublicPath.get(path);
  return load ? await load() : undefined;
}
