import { useEffect, useMemo, useRef, useState } from "react";
import { Alert, Button, Pressable, ScrollView, Text, TextInput, View } from "react-native";
import type { Category, ListingCondition, LocationNode, PinSource, Street } from "@emptio/api";
import { radiusKmFor } from "@emptio/geo";
import { gw } from "@/src/api";
import { PinPicker, type PickedPin } from "@/lib/map";
import {
  AD_PUBLISHED_ALERT, CITY_LABEL, CONDITION_LABELS, MEDIA_PIPELINE_NOTE,
  NEIGHBOURHOOD_LABEL, NEIGHBOURHOOD_OPTIONAL, POST_AN_AD_TITLE, PRICE_IN_EUR_PLACEHOLDER,
  PUBLISH_AD_BUTTON, PUBLISH_FAILED_ALERT, SELL_COUNTY_LABEL, SELL_DESC_PLACEHOLDER,
  SELL_PICK_CATEGORY_TITLE, SELL_STREET_NO_MATCH, SELL_STREET_SUGGEST_HINT,
  SELECT_CITY_PLACEHOLDER, STREET_LABEL, STREET_PLACEHOLDER, UNKNOWN_ERROR_FALLBACK,
  WHAT_ARE_YOU_SELLING_PLACEHOLDER,
} from "@emptio/i18n";

/**
 * Sell flow — the native counterpart of the web wizard's location and basics
 * steps (docs/plans/listing-pins.md). It collects what the API requires plus the
 * exact-location contract the web already implements:
 *
 *  - county → city → neighbourhood, then an optional street line that is free
 *    text with suggestions from the OSM street table of the chosen city;
 *  - a pin the seller can drag or tap into place at any moment, where accepting
 *    a street suggestion only *proposes* a point (never moving one the seller
 *    placed themselves);
 *  - `pin_source` travels with the payload ("seller" | "street"), and omitting
 *    the pin keeps the listing approximate.
 *
 * What it deliberately does not have yet: the photo picker (a tracked TODO on
 * this screen since it shipped) and the category drill-down of the web wizard —
 * mobile lists root categories. Both are unrelated to pinning.
 */
export default function Sell() {
  const [cats, setCats] = useState<Category[]>([]);
  const [counties, setCounties] = useState<LocationNode[]>([]);
  const [cities, setCities] = useState<LocationNode[]>([]);
  const [hoods, setHoods] = useState<LocationNode[]>([]);

  const [categoryId, setCategoryId] = useState<string>();
  const [county, setCounty] = useState("");
  const [city, setCity] = useState("");
  const [hood, setHood] = useState("");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [price, setPrice] = useState("");
  const [condition, setCondition] = useState<ListingCondition>("used");
  const [street, setStreet] = useState("");
  const [suggestions, setSuggestions] = useState<Street[]>([]);
  const [suggestEmpty, setSuggestEmpty] = useState(false);
  const [pin, setPin] = useState<(PickedPin & { source: PinSource }) | null>(null);
  const [publishing, setPublishing] = useState(false);
  const suggestSeq = useRef(0);

  useEffect(() => {
    gw.categories().then(setCats).catch(() => setCats([]));
    gw.counties().then(setCounties).catch(() => setCounties([]));
    gw.locations().then(setCities).catch(() => setCities([]));
  }, []);

  const cityOptions = useMemo(
    () => (county ? cities.filter((c) => c.parent_id === county) : []),
    [cities, county],
  );
  // The chosen location's own row: the pin picker needs its centroid and type,
  // and the ring is sized from the type exactly like the web's.
  const locRow = hoods.find((h) => h.id === hood) ?? cities.find((c) => c.id === city);
  const pinRadiusKm = radiusKmFor(locRow?.type, locRow?.id);

  /** Any location change drops the street text and the pin with it: both belong
   *  to the location they were chosen for (the web wizard does the same). */
  function pickCounty(id: string) {
    setCounty(id);
    setCity("");
    setHood("");
    setHoods([]);
    setStreet("");
    setPin(null);
  }

  function pickCity(id: string) {
    setCity(id);
    setHood("");
    setStreet("");
    setPin(null);
    gw.locations(id).then(setHoods).catch(() => setHoods([]));
  }

  // Street suggestions, debounced and scoped to the city. A miss is normal:
  // the seller keeps their text and drags the pin.
  useEffect(() => {
    const q = street.trim();
    if (!city || q.length < 2) {
      setSuggestions([]);
      setSuggestEmpty(false);
      return;
    }
    const seq = ++suggestSeq.current;
    const timer = setTimeout(() => {
      gw.streets(city, q, 6)
        .then((list) => {
          if (seq !== suggestSeq.current) return;
          setSuggestions(list);
          setSuggestEmpty(list.length === 0);
        })
        .catch(() => {
          if (seq !== suggestSeq.current) return;
          setSuggestions([]);
          setSuggestEmpty(false);
        });
    }, 200);
    return () => clearTimeout(timer);
  }, [street, city]);

  function pickStreet(s: Street) {
    setStreet(s.name);
    setSuggestions([]);
    setSuggestEmpty(false);
    // A suggestion proposes a position; it never overrides the seller's own.
    setPin((prev) => (prev?.source === "seller" ? prev : { lat: s.lat, lon: s.lon, source: "street" }));
  }

  const canPublish = Boolean(title.trim() && categoryId && city && Number(price) > 0);

  async function publish() {
    if (!categoryId || !city || !canPublish) return;
    setPublishing(true);
    try {
      const created = await gw.createListing({
        title,
        description,
        price_cents: Math.round(Number(price) * 100),
        condition,
        category_id: categoryId,
        location_id: hood || city,
        attributes: {},
        image_urls: [],
        ...(street.trim() ? { street: street.trim() } : {}),
        ...(pin ? { pin_lat: pin.lat, pin_lon: pin.lon, pin_source: pin.source } : {}),
      });
      Alert.alert(AD_PUBLISHED_ALERT, created.id);
      setTitle("");
      setDescription("");
      setPrice("");
      setStreet("");
      setPin(null);
    } catch (e) {
      Alert.alert(PUBLISH_FAILED_ALERT, e instanceof Error ? e.message : UNKNOWN_ERROR_FALLBACK);
    } finally {
      setPublishing(false);
    }
  }

  return (
    <ScrollView contentContainerClassName="gap-4 p-4">
      <Text className="font-display text-2xl font-extrabold text-fg">{POST_AN_AD_TITLE}</Text>

      <TextInput value={title} onChangeText={setTitle} placeholder={WHAT_ARE_YOU_SELLING_PLACEHOLDER}
                 placeholderTextColor="#5c646f"
                 className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />
      <TextInput value={description} onChangeText={setDescription} placeholder={SELL_DESC_PLACEHOLDER}
                 placeholderTextColor="#5c646f" multiline
                 className="min-h-[80px] rounded-lg border border-border bg-surface px-4 py-3 text-fg" />

      <Text className="text-sm font-semibold text-fg">{SELL_PICK_CATEGORY_TITLE}</Text>
      <View className="flex-row flex-wrap gap-2">
        {cats.map((c) => (
          <Chip key={c.id} label={c.name} active={categoryId === c.id} onPress={() => setCategoryId(c.id)} />
        ))}
      </View>

      <Text className="text-sm font-semibold text-fg">{SELL_COUNTY_LABEL}</Text>
      <View className="flex-row flex-wrap gap-2">
        {counties.map((c) => (
          <Chip key={c.id} label={c.name} active={county === c.id} onPress={() => pickCounty(c.id)} />
        ))}
      </View>

      {county ? (
        <>
          <Text className="text-sm font-semibold text-fg">{CITY_LABEL}</Text>
          <View className="flex-row flex-wrap gap-2">
            {cityOptions.length === 0 ? (
              <Text className="text-xs text-muted">{SELECT_CITY_PLACEHOLDER}</Text>
            ) : (
              cityOptions.map((c) => (
                <Chip key={c.id} label={c.name} active={city === c.id} onPress={() => pickCity(c.id)} />
              ))
            )}
          </View>
        </>
      ) : null}

      {hoods.length > 0 ? (
        <>
          <Text className="text-sm font-semibold text-fg">{NEIGHBOURHOOD_LABEL}</Text>
          <View className="flex-row flex-wrap gap-2">
            <Chip label={NEIGHBOURHOOD_OPTIONAL} active={hood === ""} onPress={() => { setHood(""); setPin(null); }} />
            {hoods.map((h) => (
              <Chip key={h.id} label={h.name} active={hood === h.id}
                    onPress={() => { setHood(h.id); setPin(null); }} />
            ))}
          </View>
        </>
      ) : null}

      {city ? (
        <View className="gap-2">
          <Text className="text-sm font-semibold text-fg">{STREET_LABEL}</Text>
          <TextInput value={street} onChangeText={setStreet} placeholder={STREET_PLACEHOLDER}
                     placeholderTextColor="#5c646f" autoComplete="off" maxLength={120}
                     className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />
          {suggestions.map((s) => (
            <Pressable key={s.id} accessibilityRole="button" onPress={() => pickStreet(s)}
                       className="rounded-lg border border-border bg-surface px-3 py-2">
              <Text className="text-fg">{s.name}</Text>
            </Pressable>
          ))}
          {suggestions.length > 0 ? (
            <Text className="text-xs text-muted">{SELL_STREET_SUGGEST_HINT}</Text>
          ) : suggestEmpty ? (
            <Text className="text-xs text-muted">{SELL_STREET_NO_MATCH}</Text>
          ) : null}
        </View>
      ) : null}

      {locRow?.lat != null && locRow?.lon != null ? (
        <PinPicker
          lat={locRow.lat}
          lon={locRow.lon}
          radiusKm={pinRadiusKm}
          pin={pin}
          onPinChange={(p) => setPin({ ...p, source: "seller" })}
          onPinReset={() => setPin(null)}
        />
      ) : null}

      <TextInput value={price} onChangeText={setPrice} placeholder={PRICE_IN_EUR_PLACEHOLDER}
                 placeholderTextColor="#5c646f" keyboardType="decimal-pad"
                 className="rounded-lg border border-border bg-surface px-4 py-3 text-fg" />

      <View className="flex-row gap-2">
        {(["new", "used"] as const).map((c) => (
          <Chip key={c} label={CONDITION_LABELS[c]} active={condition === c} onPress={() => setCondition(c)} />
        ))}
      </View>

      <Button title={PUBLISH_AD_BUTTON} color="#0c72cb" disabled={!canPublish || publishing}
              onPress={() => void publish()} />
      <Text className="text-xs text-muted">{MEDIA_PIPELINE_NOTE}</Text>
    </ScrollView>
  );
}

/** One selectable chip — the native stand-in for the web's `<select>`s. */
function Chip({ label, active, onPress }: { label: string; active: boolean; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="button" accessibilityState={{ selected: active }} onPress={onPress}
               className={"rounded-full border px-3 py-1.5 " + (active ? "border-sun-deep bg-sun-soft" : "border-border")}>
      <Text className={"text-sm " + (active ? "text-fg" : "text-muted")}>{label}</Text>
    </Pressable>
  );
}
