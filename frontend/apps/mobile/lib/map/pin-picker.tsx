/**
 * Sell-flow location picker for native — the mirror of the web's
 * `components/pin-picker-map.tsx`, sharing its copy, its geometry and its
 * interaction contract (docs/plans/listing-pins.md):
 *
 *  - the approximate-area ring stays visible as the frame of reference;
 *  - the pin can be dragged at any moment, and tapping the map also places it;
 *  - a suggestion may *propose* a point but never moves a point the seller
 *    placed themselves (the screen owns that rule, this component reports taps
 *    and drops).
 *
 * The marker is a `PointAnnotation` (the native draggable primitive, checked in
 * `@maplibre/maplibre-react-native` 10.4.2 to be implemented on both Android and
 * iOS) carrying the same glyph the web rasterizes. That glyph is always the one
 * gold pin — whether the point is the seller's own or still the location
 * centroid is said by the caption below the map, not by the marker.
 */

import { useMemo } from "react";
import { Image, Pressable, Text, View } from "react-native";
import {
  Camera, FillLayer, LineLayer, PointAnnotation, ShapeSource, type Expression,
} from "@maplibre/maplibre-react-native";
import { boundsFor, circleFeature, distanceM, PIN_SIZE, type MapFeatureCollection } from "@emptio/geo";
import {
  SELL_PIN_HINT, SELL_PIN_LABEL, SELL_PIN_OUTSIDE_AREA, SELL_PIN_RESET,
  SELL_PIN_STATE_APPROX, SELL_PIN_STATE_APPROX_HINT, SELL_PIN_STATE_EXACT,
  SELL_PIN_STATE_EXACT_HINT,
} from "@emptio/i18n";
import { MAP_AREA_RING, MAP_DETAIL_FIT_PADDING, fitBoundsStop, fitPointsStop } from "./config";
import { MapAttribution, MapCanvas } from "./map-canvas";
import { MAP_PIN_IMAGES } from "./pins";

/** A point the seller placed (or accepted from a suggestion). */
export interface PickedPin {
  lat: number;
  lon: number;
}

interface Props {
  /** Suggested point: the centroid of the location the seller picked. */
  lat: number;
  lon: number;
  /** Approximate-area radius in km; null → no ring (country-level location). */
  radiusKm: number | null;
  /** The seller's point, or null while the listing stays approximate. */
  pin: PickedPin | null;
  onPinChange: (pin: PickedPin) => void;
  onPinReset: () => void;
  height?: number;
}

const AREA_FILTER: Expression = ["==", ["get", "kind"], "area"];

export function PinPicker({ lat, lon, radiusKm, pin, onPinChange, onPinReset, height = 220 }: Props) {
  const at = pin ?? { lat, lon };

  const ring: MapFeatureCollection = useMemo(
    () => ({ type: "FeatureCollection", features: [circleFeature(lat, lon, (radiusKm ?? 0) * 1000)] }),
    [lat, lon, radiusKm],
  );

  // Framed once per chosen location — the same behaviour as the web picker, and
  // deliberately not re-framed while the seller drags (the camera must not fight
  // the finger).
  const cameraStop = useMemo(() => {
    const bounds = radiusKm != null ? boundsFor(lat, lon, radiusKm) : null;
    return bounds ? fitBoundsStop(bounds, MAP_DETAIL_FIT_PADDING) : fitPointsStop([{ lat, lon }]);
  }, [lat, lon, radiusKm]);

  const outside = pin != null && radiusKm != null && distanceM(lat, lon, pin.lat, pin.lon) > radiusKm * 1000;

  return (
    <View className="gap-2">
      <View className="flex-row items-baseline justify-between gap-3">
        <Text className="text-sm font-semibold text-fg">{SELL_PIN_LABEL}</Text>
        <Text className="flex-1 text-right text-xs text-muted">{SELL_PIN_HINT}</Text>
      </View>
      <View className="overflow-hidden rounded-lg border border-border">
        <MapCanvas
          style={{ height }}
          onPress={(feature) => {
            // Native only calls this when no touchable source was hit, so a tap
            // on the pin itself never doubles as a map tap.
            if (feature.geometry.type !== "Point") return;
            const [tapLon, tapLat] = feature.geometry.coordinates as [number, number];
            onPinChange({ lat: tapLat, lon: tapLon });
          }}
        >
          <Camera {...cameraStop} />
          <ShapeSource id="sell-area" shape={ring}>
            <FillLayer
              id="sell-area-fill"
              filter={AREA_FILTER}
              style={{ fillColor: MAP_AREA_RING.color, fillOpacity: MAP_AREA_RING.fillOpacity }}
            />
            <LineLayer
              id="sell-area-line"
              filter={AREA_FILTER}
              style={{
                lineColor: MAP_AREA_RING.color,
                lineWidth: MAP_AREA_RING.lineWidth,
                lineOpacity: MAP_AREA_RING.lineOpacity,
              }}
            />
          </ShapeSource>
          <PointAnnotation
            id="sell-pin"
            coordinate={[at.lon, at.lat]}
            draggable
            onDragEnd={(event) => {
              const [dropLon, dropLat] = event.geometry.coordinates as [number, number];
              onPinChange({ lat: dropLat, lon: dropLon });
            }}
          >
            <Image
              source={MAP_PIN_IMAGES.pin}
              style={{ width: PIN_SIZE.width, height: PIN_SIZE.height }}
            />
          </PointAnnotation>
        </MapCanvas>
        <MapAttribution className="bottom-1 right-2" />
      </View>
      <View className="flex-row items-center justify-between gap-3">
        <View className="flex-1">
          <Text className="text-sm font-semibold text-fg">
            {pin ? SELL_PIN_STATE_EXACT : SELL_PIN_STATE_APPROX}
          </Text>
          <Text className="text-xs text-muted">
            {pin ? SELL_PIN_STATE_EXACT_HINT : SELL_PIN_STATE_APPROX_HINT}
          </Text>
        </View>
        {pin ? (
          <Pressable accessibilityRole="button" onPress={onPinReset}>
            <Text className="font-semibold text-accent">{SELL_PIN_RESET}</Text>
          </Pressable>
        ) : null}
      </View>
      {outside ? <Text className="text-xs text-danger">{SELL_PIN_OUTSIDE_AREA}</Text> : null}
    </View>
  );
}
