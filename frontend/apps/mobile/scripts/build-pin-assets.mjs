#!/usr/bin/env node
/**
 * Render the native pin glyph from the shared markup.
 *
 * The web builds its pin at runtime: `@emptio/geo`'s `pinSvg()` → SVG → 2×
 * canvas → `map.addImage()`. Native has no canvas, so this script rasterizes
 * the *same* SVG with resvg (the renderer Martin uses for sprites too) into
 * `assets/pins/pin@2x.png` — 72×80 for a 36×40 logical pin, byte-for-byte the
 * geometry the browser produces.
 *
 * Run after touching `packages/geo/src/map-style.ts`:
 *
 *     pnpm --filter @emptio/mobile pins:build
 *
 * Importing a `.ts` file straight from Node is intentional: Node 22 strips
 * types on import, so the glyph has exactly one definition in the repo.
 */

import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { Resvg } from "@resvg/resvg-js";
import { PIN_SIZE, PIN_VARIANT, pinSvg } from "../../../packages/geo/src/map-style.ts";

/** Matches `addSvgIcon`'s canvas in apps/web/components/map-base.ts. */
const PIXEL_RATIO = 2;

const outDir = resolve(dirname(fileURLToPath(import.meta.url)), "../assets/pins");
await mkdir(outDir, { recursive: true });

/**
 * Both densities are written: Metro resolves `require("../assets/pins/pin.png")`
 * and picks the `@2x` file on a 2× device (that is the whole point of the
 * suffix), so the base file must exist for the require to resolve at all —
 * requiring `pin@2x.png` directly fails to bundle.
 *
 * `PIN_VARIANT.id` is the file name, so the id the layers reference and the
 * asset on disk cannot drift apart.
 */
for (const ratio of [1, PIXEL_RATIO]) {
  const rendered = new Resvg(pinSvg(PIN_VARIANT.fill), { fitTo: { mode: "zoom", value: ratio } }).render();
  const { width, height } = rendered;
  const expected = { width: PIN_SIZE.width * ratio, height: PIN_SIZE.height * ratio };
  if (width !== expected.width || height !== expected.height) {
    throw new Error(`${PIN_VARIANT.id}: rendered ${width}×${height}, expected ${expected.width}×${expected.height}`);
  }
  const name = ratio === 1 ? `${PIN_VARIANT.id}.png` : `${PIN_VARIANT.id}@${ratio}x.png`;
  const png = rendered.asPng();
  await writeFile(resolve(outDir, name), png);
  console.log(`${name}  ${width}×${height}  ${png.length} B`);
}
