# Sprite SVGs for the self-hosted map style (docs/plans/maps-selfhost.md).

Vendored from the MIT-licensed [OpenFreeMap styles
repo](https://github.com/hyperknot/openfreemap-styles) (which itself mixes
OSM Bright's icons with MapTiler/OSM Liberty icon sources):

- `styles/liberty/svgs/svgs_iconset` + `svgs_not_in_iconset`
- `styles/bright/icons_unique`

They are the same SVG set OpenFreeMap's public `ofm_f384` spritesheet is
built from (see `sprites/create_sprites.sh` upstream). Martin generates the
sprite sheets on the fly from this directory and serves them at
`/sprite/ofm` — see `maps/config/martin.yml`.

Regenerate the vendored set (e.g. after an upstream style upgrade):

```bash
git clone --depth 1 https://github.com/hyperknot/openfreemap-styles.git /tmp/ofm-styles
rm maps/sprites/*.svg
cp /tmp/ofm-styles/styles/liberty/svgs/svgs_iconset/*.svg \
   /tmp/ofm-styles/styles/liberty/svgs/svgs_not_in_iconset/*.svg \
   /tmp/ofm-styles/styles/bright/icons_unique/*.svg maps/sprites/
```
