import type { MetadataRoute } from "next";
import { BRAND_COLORS } from "@/lib/brand";
import { BRAND_NAME, BRAND_TAGLINE, META_DESCRIPTION } from "@emptio/i18n";

/** The web app manifest: what "Add to home screen" installs.
 *
 * The icons are the generated routes (app/icon.tsx and app/apple-icon.tsx), so a
 * rename changes the name here and nowhere else — there is no icon file to
 * forget. */
export default function manifest(): MetadataRoute.Manifest {
  return {
    name: `${BRAND_NAME} — ${BRAND_TAGLINE}`,
    short_name: BRAND_NAME,
    description: META_DESCRIPTION,
    start_url: "/",
    display: "standalone",
    background_color: BRAND_COLORS.paper,
    theme_color: BRAND_COLORS.sun,
    lang: "hr",
    icons: [
      { src: "/icon.svg", sizes: "any", type: "image/svg+xml" },
      { src: "/apple-icon", sizes: "180x180", type: "image/png" },
      { src: "/icon", sizes: "192x192", type: "image/png" },
    ],
  };
}
