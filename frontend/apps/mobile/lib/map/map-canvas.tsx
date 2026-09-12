/**
 * The two native maps (`/map` browse + the listing-detail location card) share
 * one bootstrap: resolve the self-hosted style for this device (config.ts),
 * register the pin glyphs, and show a placeholder until the style document is
 * in. Everything else — camera, sources, layers — stays declarative in the
 * screens, which is the main structural difference from the web: MapLibre
 * React Native adds features when the style is ready, so there is no
 * `waitForStyleLoad` / `addLayer` dance.
 */

import { useEffect, useState, type ComponentProps, type ReactNode } from "react";
import { ActivityIndicator, Text, View } from "react-native";
import { Images, MapView } from "@maplibre/maplibre-react-native";
import { MAP_COLORS } from "@emptio/geo";
import { MAP_ATTRIBUTION } from "@emptio/i18n";
import { loadMapStyle, type MapStyleSource } from "./config";
import { MAP_PIN_IMAGES } from "./pins";

type NativeMapProps = ComponentProps<typeof MapView>;

interface MapCanvasProps {
  /** Same style the placeholder uses while the style document loads. */
  style?: NativeMapProps["style"];
  /** Fired for taps that no `<ShapeSource onPress>` claimed (including empty
   *  map) — native only calls it when no touchable source was hit. */
  onPress?: NativeMapProps["onPress"];
  children?: ReactNode;
}

/**
 * A MapLibre map that renders the shared self-hosted style, with the pin
 * glyphs registered. The native chrome the web does not have (logo, compass,
 * attribution button) is off: the browser shows neither a logo nor a compass,
 * and the credit is drawn by `MapAttribution` so all three platforms show the
 * same single line.
 */
export function MapCanvas({ style, onPress, children }: MapCanvasProps) {
  const [mapStyle, setMapStyle] = useState<MapStyleSource | null>(null);

  useEffect(() => {
    let alive = true;
    void loadMapStyle().then((resolved) => {
      if (alive) setMapStyle(resolved);
    });
    return () => {
      alive = false;
    };
  }, []);

  if (mapStyle === null) {
    return (
      <View style={style} className="items-center justify-center bg-fg-soft">
        <ActivityIndicator color={MAP_COLORS.accent} />
      </View>
    );
  }

  return (
    <MapView
      style={style}
      mapStyle={mapStyle}
      onPress={onPress}
      attributionEnabled={false}
      logoEnabled={false}
      compassEnabled={false}
    >
      {/* Before the layers that reference them. */}
      <Images images={MAP_PIN_IMAGES} />
      {children}
    </MapView>
  );
}

/**
 * The visible tile/data credit, in the same corner and wording as the web's
 * `AttributionControl({ compact: true, customAttribution })`. Absolutely
 * positioned — the parent supplies the offsets, since the browse screen has to
 * lift it above the open mini card.
 */
export function MapAttribution({ className }: { className?: string }) {
  return (
    <View pointerEvents="none" className={"absolute " + (className ?? "bottom-2 right-3")}>
      <Text className="rounded bg-surface px-1.5 py-0.5 text-[10px] text-muted">
        {MAP_ATTRIBUTION}
      </Text>
    </View>
  );
}
