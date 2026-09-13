#!/usr/bin/env python3
"""Render the brand mark into the raster sizes Expo needs.

Expo cannot draw an SVG, so the mobile app needs real PNGs while the web app
generates its own icons from the same shape at build time (app/icon.tsx,
app/apple-icon.tsx via next/og — no binaries in the repository for the web side).
This script is what keeps the two in step: one geometry, drawn here at the sizes
Expo asks for, into apps/mobile/assets/.

    python3 frontend/scripts/brand_assets.py

It is deliberately dependency-light (Pillow, which the seed scripts already use
indirectly through Python) rather than pulling `sharp` into the monorepo for four
files. Re-run it if the mark changes.
"""
from pathlib import Path

from PIL import Image, ImageDraw

# The palette as plain hex, matching apps/web/lib/brand.ts and
# packages/tokens/css/tokens.css (which is OKLCH — unusable here).
SUN = (242, 215, 108)
INK = (23, 31, 46)
WHITE = (255, 255, 255)

OUT = Path(__file__).resolve().parents[1] / "apps" / "mobile" / "assets"


def rounded(size: int, radius_ratio: float, fill, outline=None, width: int = 0) -> Image.Image:
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    d.rounded_rectangle([0, 0, size - 1, size - 1], radius=int(size * radius_ratio),
                        fill=fill, outline=outline, width=width)
    return img


def tag(side: int) -> Image.Image:
    """The price tag: a rounded square turned 45°, outlined, with its hole.

    The same silhouette the SVG uses (a tag body with one clipped corner and a
    punched hole near it) — drawn rather than shipped as a path so there is no
    SVG renderer in the build.
    """
    body = int(side * 0.50)
    layer = Image.new("RGBA", (side * 2, side * 2), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    box = [side - body // 2, side - body // 2, side + body // 2, side + body // 2]
    d.rounded_rectangle(box, radius=int(body * 0.16), fill=WHITE,
                        outline=INK, width=max(2, int(side * 0.045)))
    hole = int(body * 0.16)
    cx, cy = side + int(body * 0.24), side - int(body * 0.24)
    d.ellipse([cx - hole, cy - hole, cx + hole, cy + hole], fill=INK)
    rotated = layer.rotate(45, resample=Image.BICUBIC, center=(side, side))
    return rotated.crop((side // 2, side // 2, side + side // 2, side + side // 2))


def mark(size: int, background: bool = True) -> Image.Image:
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    if background:
        img.alpha_composite(rounded(size, 0.22, SUN))
    img.alpha_composite(tag(size))
    return img


def write(img: Image.Image, name: str) -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    img.save(OUT / name)
    print(f"  {name}: {img.size[0]}x{img.size[1]}")


def main() -> None:
    print(f"writing brand assets into {OUT}")
    write(mark(1024), "icon.png")                     # app icon (iOS + Android)
    write(mark(1024, background=False), "adaptive-icon.png")  # Android foreground layer
    write(mark(1024), "splash.png")                   # splash, on the same yellow
    write(mark(48), "favicon.png")                    # expo web


if __name__ == "__main__":
    main()
