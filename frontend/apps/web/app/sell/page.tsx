"use client";

import { Fragment, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import type { AttributeField, Category, CategorySuggestion, DurationOption, Listing, ListingCondition, LocationNode, PinSource, Street, VehicleEngine, VehicleManufacturer, VehicleModel } from "@emptio/api";
import { ApiError } from "@emptio/api";
import { price as formatPrice } from "@emptio/api";
import { radiusKmFor } from "@emptio/geo";
import { BACK_GLYPH, categoryGlyph } from "@/components/category-glyph";
import { ColorChips } from "@/components/color-field";
import { PinPickerMap, type PickedPin } from "@/components/pin-picker-map";
import { gwClient } from "@/lib/gateway";
import {
  BACK_BUTTON, CITY_LABEL, CONDITION_LABELS,
  CONTINUE_BUTTON, CURRENCY_SYMBOL, HOME_BACK,
  MANUFACTURER_LABEL, NEIGHBOURHOOD_LABEL, NEIGHBOURHOOD_OPTIONAL, POST_AN_AD_TITLE,
  PRICE_EXAMPLE_PLACEHOLDER, PRICE_LABEL, PUBLISH_AD_BUTTON, PUBLISH_ANOTHER,
  PUBLISHING_STATUS,
  RETRY_UPLOAD_LINK, REVIEW_CATEGORY_LABEL, REVIEW_PHOTOS_READY_LABEL,
  REVIEW_PRICE_LABEL, REVIEW_STREET_LABEL, REVIEW_TITLE_LABEL, SELECT_CITY_PLACEHOLDER,
  SELECT_PLACEHOLDER, SELL_ATTR_EMPTY_HINT, SELL_ATTR_EMPTY_TITLE,
  SELL_ATTR_GROUP_BASIC, SELL_ATTR_GROUP_ENGINE, SELL_ATTR_GROUP_EQUIPMENT,
  SELL_ATTR_GROUP_EXTERIOR, SELL_ATTR_GROUP_HISTORY, SELL_ATTR_GROUP_OTHER,
  SELL_ATTR_GROUP_SAFETY, SELL_ATTR_GROUP_TECH, SELL_ATTR_GROUP_TYPE,
  SELL_COUNTY_LABEL, SELL_COUNTY_PLACEHOLDER,
  SELL_COVER_CHIP, SELL_DESC_LABEL, SELL_DESC_PLACEHOLDER, SELL_DROPZONE_SUB,
  SELL_DROPZONE_TITLE, SELL_GATE_CATEGORY, SELL_GATE_DETAILS, SELL_GATE_LOCATION,
  SELL_GATE_TITLE, SELL_ITEM_DETAILS_HINT, SELL_ITEM_DETAILS_TITLE,
  SELL_LOCATION_HINT, SELL_LOCATION_TITLE, SELL_PHOTO_COUNT_PREFIX,
  SELL_PHOTOS_HINT, SELL_PHOTOS_LABEL, SELL_PHOTOS_REORDER_HINT, SELL_PICK_CATEGORY_HINT,
  SELL_PICK_CATEGORY_TITLE, SELL_CATEGORY_CHANGE, SELL_PIN_ARIA, SELL_PIN_LABEL,
  SELL_PIN_STATE_APPROX, SELL_REQUIRED_LEGEND, SELL_REVIEW_HINT,
  SELL_STREET_NO_MATCH, SELL_STREET_SUGGEST_ARIA, SELL_STREET_SUGGEST_HINT,
  SELL_REVIEW_TITLE, SELL_STEPS,
  SELL_SUGGEST_LABEL, SELL_SUGGEST_FROM_PHOTO, SELL_SUGGEST_CHANGE, SELL_SUGGEST_DISMISS,
  daysLabel, DURATION_COMING_SOON, DURATION_FREE, DURATION_HEADING,
  DURATION_LABEL_UNLIMITED, REVIEW_DURATION_LABEL,
  SELL_TITLE_ERROR, SELL_TITLE_HINT, SELL_TITLE_LABEL, SELL_TITLE_PLACEHOLDER,
  SOMETHING_WENT_WRONG, STREET_LABEL, STREET_PLACEHOLDER, VEHICLE_ENGINE_LABEL,
  VEHICLE_MODEL_FREE_PLACEHOLDER, VEHICLE_MODEL_LABEL, VEHICLE_OTHER_LABEL,
  VEHICLE_PICKER_HINT, VIEW_LISTING, YOUR_AD_IS_LIVE,
} from "@emptio/i18n";

const STEPS = SELL_STEPS;
const GATES = [SELL_GATE_TITLE, SELL_GATE_CATEGORY, SELL_GATE_DETAILS, SELL_GATE_LOCATION, null] as const;

/** Sentinel value of the trailing "Ostalo" entry in the manufacturer/model
 *  selects (real catalog rows carry numeric ids, so this can never clash). */
const OTHER_PICK = "other";

// Topic sections for category attribute schemas with many fields (vehicles,
// real estate, boats …). Each attribute key belongs to exactly one section
// (first match wins); anything not listed falls into the trailing "Ostalo"
// bucket, so future schema additions never get lost. Sections render in this
// order and keep the backend's order inside, so related fields sit together
// instead of a flat alphabetical list.
const ATTR_GROUPS: { title: string; keys: string[] }[] = [
  { title: SELL_ATTR_GROUP_BASIC, keys: ["brand", "model", "year", "mileage_km", "registration_until", "transaction_type", "energy_certificate"] },
  { title: SELL_ATTR_GROUP_ENGINE, keys: ["fuel", "gearbox", "drive_type", "engine_size_cm3", "power_hp", "torque_nm", "cylinders_count", "consumption_l100", "co2_g_km", "emission_class", "boat_engine_type", "engine_hours", "starter_type"] },
  { title: SELL_ATTR_GROUP_TYPE, keys: ["body_type", "doors_count", "seats_count", "moto_type", "moto_drive", "boat_type", "camper_type", "trailer_type", "house_type", "rooms", "floor", "floors_total", "bedrooms_count", "bathrooms_count", "standing_places", "berths_count", "cabins_count", "length_m", "draft_m", "cargo_volume_m3", "payload_kg", "weight_kg", "tank_liters", "seat_height_mm", "max_guests", "stars", "axle_count", "orientation", "area_m2", "yard_area_m2", "sea_distance_m"] },
  { title: SELL_ATTR_GROUP_EXTERIOR, keys: ["color", "is_metallic", "roof_type", "roof_rails", "alloy_wheels", "tinted_windows", "headlights", "fog_lights", "towing_hitch", "parking_sensors", "hull_material", "fifth_wheel", "braked", "low_floor", "sliding_door", "refrigerated"] },
  { title: SELL_ATTR_GROUP_EQUIPMENT, keys: ["upholstery", "climate_control", "seat_heating", "steering_wheel_heating", "electric_seats", "ventilated_seats", "heated_seats", "multifunction_steering", "keyless_go", "electric_windows", "stand_heating", "handlebar_heating", "luggage_included", "sleeper_cab", "independent_heating", "has_bathroom", "has_heating", "has_toilet", "heating", "has_elevator", "has_balcony", "parking_included", "has_parking", "furnished", "has_kitchen", "has_bbq", "has_pool", "has_air_con", "has_alarm", "garage", "sea_view", "pets_allowed"] },
  { title: SELL_ATTR_GROUP_SAFETY, keys: ["isofix", "stability_control", "airbags_count", "blind_spot_monitor", "lane_assist", "rain_sensor", "emergency_brake_assist", "fatigue_warning", "abs_type", "traction_control", "quickshifter", "wheelie_control", "crash_bars", "brake_system"] },
  { title: SELL_ATTR_GROUP_TECH, keys: ["has_navigation", "has_bluetooth", "has_carplay", "cruise_control", "has_internet", "has_wifi"] },
  { title: SELL_ATTR_GROUP_HISTORY, keys: ["owner_count", "service_book", "first_owner", "tires_included", "has_warranty", "used_as_taxi", "accepts_exchange", "accident_free", "ready_to_drive", "is_new_build", "year_built"] },
];

const ATTR_GROUP_OTHER = { title: SELL_ATTR_GROUP_OTHER, keys: [] as string[] };

/** Splits a big attribute schema (>12 fields) into topic sections. */
function groupAttrs(defs: AttributeField[]): { title: string; items: AttributeField[] }[] {
  const buckets = new Map<string, AttributeField[]>();
  for (const a of defs) {
    const group = ATTR_GROUPS.find((g) => g.keys.includes(a.key)) ?? ATTR_GROUP_OTHER;
    let items = buckets.get(group.title);
    if (!items) buckets.set(group.title, (items = []));
    items.push(a);
  }
  const order = [...ATTR_GROUPS.map((g) => g.title), ATTR_GROUP_OTHER.title];
  return order
    .map((title) => ({ title, items: buckets.get(title) ?? [] }))
    .filter((g) => g.items.length > 0);
}

interface Photo { id: string; url?: string; status: "uploading" | "ready" | "failed"; pct: number; preview?: string; file?: File }

export default function SellPage() {
  const [step, setStep] = useState(0);

  // ── the category suggestion (docs/plans/…-and-vision.md §5) ──────────────
  // Asked for ONCE per wizard, in the background, as soon as there is a photo
  // and a title: the model on the other machine is a suggestion machine, and
  // nothing here waits for it. `manualPick` is the rule that it PRE-SELECTS and
  // never overrides — once somebody chooses a category by hand, the chip is
  // gone for this session.
  const [suggestion, setSuggestion] = useState<CategorySuggestion | null>(null);
  // The answer, readable from the effect below without depending on state (a
  // dependency on `suggestion` would re-run the effect on every render).
  const suggestionRef = useRef<CategorySuggestion | null>(null);
  // "" (nothing asked), "photo-only" (the first ask went out before a title
  // existed) or "with-title" (asked with the words too). The middle state is
  // what allows exactly one more ask.
  const suggestAsked = useRef<"" | "photo-only" | "with-title">("");
  const categorySuggestSeq = useRef(0);
  const manualPick = useRef(false);
  const suggestionApplied = useRef(false);
  const suggestionAccepted = useRef(false);
  const [title, setTitle] = useState("");
  const [titleTouched, setTitleTouched] = useState(false);
  const [description, setDescription] = useState("");
  const [photos, setPhotos] = useState<Photo[]>([]);
  // Drag-to-reorder state for the photo grid: the dragged photo's id + a
  // render-sync ref (state lags a frame, so pointer moves reorder from the
  // ref to stay consistent between events).
  const [dragId, setDragId] = useState<string | null>(null);
  const photosRef = useRef<Photo[]>([]);
  const pgridRef = useRef<HTMLDivElement | null>(null);
  photosRef.current = photos;
  const [cats, setCats] = useState<Category[]>([]);
  // Category drill-down state: `browse` holds the ancestors of the level
  // currently shown ([] = top-level tiles); `path` (the selected chain,
  // leaf last) is set ONLY when a leaf category is picked.
  const [browse, setBrowse] = useState<Category[]>([]);
  const [path, setPath] = useState<Category[]>([]);
  const [attrs, setAttrs] = useState<AttributeField[]>([]);
  const [attrValues, setAttrValues] = useState<Record<string, string>>({});
  const [cities, setCities] = useState<LocationNode[]>([]);
  const [hoods, setHoods] = useState<LocationNode[]>([]);
  // Location step mirrors the search hierarchy: county → city →
  // neighbourhood (all cities load flat; they are filtered by parent_id).
  const [counties, setCounties] = useState<LocationNode[]>([]);
  const [county, setCounty] = useState("");
  const [city, setCity] = useState("");
  const [hood, setHood] = useState("");
  // Optional free-text street line ("Ulica (neobavezno)") — display-only,
  // never geocoded: it does not move the pin (docs/plans/listing-pins.md).
  const [street, setStreet] = useState("");
  // The seller's own point, placed on the map (drag or click). Null = the
  // listing stays approximate and the API spreads its location centroid.
  // `source` records how it got there: "seller" once the seller placed it
  // themselves, "street" when they accepted a suggestion — and a suggestion
  // never overrides a seller-placed point (docs/plans/listing-pins.md).
  const [pin, setPin] = useState<(PickedPin & { source: PinSource }) | null>(null);
  // Street autocomplete state: the field stays free text, suggestions are the
  // OSM street table of the chosen city.
  const [suggestions, setSuggestions] = useState<Street[]>([]);
  const [suggestOpen, setSuggestOpen] = useState(false);
  const [activeSuggest, setActiveSuggest] = useState(-1);
  const [suggestEmpty, setSuggestEmpty] = useState(false);

  // Debounced street suggestions (docs/plans/listing-pins.md, P2). Scoped to the
  // chosen city; anything shorter than two characters is not worth asking for
  // (the API answers with an empty list anyway). A missing suggestion is a
  // normal outcome, never an error: the seller types what they want and drags
  // the pin.
  useEffect(() => {
    const q = street.trim();
    if (!city || q.length < 2) {
      setSuggestions([]);
      setSuggestOpen(false);
      setSuggestEmpty(false);
      return;
    }
    const seq = ++suggestSeq.current;
    const timer = setTimeout(() => {
      gwClient()
        .streets(city, q, 6)
        .then((list) => {
          if (seq !== suggestSeq.current) return;
          setSuggestions(list);
          setSuggestEmpty(list.length === 0);
          setSuggestOpen(list.length > 0);
          setActiveSuggest(-1);
        })
        .catch(() => {
          if (seq !== suggestSeq.current) return;
          setSuggestions([]);
          setSuggestOpen(false);
          setSuggestEmpty(false);
        });
    }, 200);
    return () => clearTimeout(timer);
  }, [street, city]);

  /** Accepting a suggestion fills the canonical street name and PROPOSES a
   *  position — it never overrides a point the seller placed themselves. */
  function pickStreet(s: Street) {
    setStreet(s.name);
    setSuggestions([]);
    setSuggestOpen(false);
    setSuggestEmpty(false);
    setActiveSuggest(-1);
    setPin((prev) =>
      prev?.source === "seller" ? prev : { lat: s.lat, lon: s.lon, source: "street" },
    );
  }

  function onStreetKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Escape") {
      setSuggestOpen(false);
      setActiveSuggest(-1);
      return;
    }
    if (suggestions.length === 0) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSuggestOpen(true);
      setActiveSuggest((i) => Math.min(i + 1, suggestions.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActiveSuggest((i) => Math.max(i - 1, 0));
    } else if (e.key === "Enter" && suggestOpen && activeSuggest >= 0) {
      e.preventDefault();
      pickStreet(suggestions[activeSuggest]);
    }
  }
  // Manufacturer → model catalog cascade (with an engine step for vehicles).
  // Visible when the chosen category has manufacturers; picking fills
  // brand/model (and, for vehicles, the normalized engine spec attributes)
  // into attrValues.
  const [vehMakes, setVehMakes] = useState<VehicleManufacturer[]>([]);
  const [vehModels, setVehModels] = useState<VehicleModel[]>([]);
  const [vehEngines, setVehEngines] = useState<VehicleEngine[]>([]);
  const [vehCategoryId, setVehCategoryId] = useState("");
  const [vehMake, setVehMake] = useState("");
  const [vehModel, setVehModel] = useState("");
  const [vehEngine, setVehEngine] = useState("");
  const [price, setPrice] = useState("");
  const [condition, setCondition] = useState<ListingCondition>("new");
  // Duration tier: 30 | 60 | 90 | 0 (unlimited). 30 is the default because
  // payments come later — the tier is recorded now so a paid renewal needs no
  // data migration, and the server is the authority on what it accepts.
  const [duration, setDuration] = useState(30);
  const [durations, setDurations] = useState<DurationOption[]>([]);
  const [publishing, setPublishing] = useState(false);
  // The service's own sentence, not a boolean: the three ways publishing is
  // refused here (an unconfirmed address, a bad attribute, my own quota) have
  // three different answers, and "nešto je pošlo po zlu" tells nobody which.
  const [publishError, setPublishError] = useState<string | null>(null);
  const [published, setPublished] = useState<Listing | null>(null);

  const gw = useMemo(gwClient, []);

  // The tiers come from GET /listings/durations, not from a list written here:
  // the server is the authority on what it accepts, so the two cannot drift
  // (a tier the UI offered and the API rejected would be a dead option).
  useEffect(() => {
    let alive = true;
    gw.durations()
      .then((d) => { if (alive && d.length > 0) setDurations(d); })
      .catch(() => { /* leave the list empty — the default tier still publishes */ });
    return () => { alive = false; };
  }, [gw]);

  // Monotonic request counter: stale category/location responses (a slow
  // fetch resolving after the user moved on) must not overwrite newer ones.
  const reqSeq = useRef(0);
  // Separate sequence for the street lookups: a slow suggestion response must
  // never overwrite a newer one (or a newer category/location fetch).
  const suggestSeq = useRef(0);
  // Attribute keys currently filled by the catalog cascade; clearing the
  // cascade (or re-picking) removes exactly these before applying new fills.
  const autoKeys = useRef<string[]>([]);
  // The category picker panel — pinned into view when the drill changes level.
  const catPanel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    gw.categories().then(setCats).catch(() => setCats([]));
    gw.counties().then(setCounties).catch(() => setCounties([]));
    gw.locations().then(setCities).catch(() => setCities([]));
  }, []);

  async function addPhoto() {
    const input = document.createElement("input");
    input.type = "file";
    input.accept = "image/*";
    input.onchange = async () => {
      const file = input.files?.[0];
      if (!file) return;
      const id = crypto.randomUUID();
      const preview = URL.createObjectURL(file);
      setPhotos((p) => [...p, { id, status: "uploading", pct: 10, preview, file }]);
      try {
        const asset = await gw.uploadMedia(file, file.name);
        setPhotos((p) => p.map((x) => (x.id === id ? { ...x, status: "ready", pct: 100, id: asset.id, url: asset.url } : x)));
      } catch {
        setPhotos((p) => p.map((x) => (x.id === id ? { ...x, status: "failed" } : x)));
      }
    };
    input.click();
  }

  function removePhoto(p: Photo) {
    setPhotos((all) => all.filter((x) => x.id !== p.id));
  }

  /** Starts a grid drag on a ready photo (never from a tool button). The cell
   * captures the pointer, so every move/up lands here even outside it. */
  function startPhotoDrag(e: React.PointerEvent, p: Photo) {
    if (p.status !== "ready") return;
    const target = e.target as HTMLElement;
    if (target.closest("button")) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    setDragId(p.id);
  }

  /** Slides the dragged photo to the slot under the pointer (hovered cells
   * shift out of the way), so the first slot always holds the cover. */
  function movePhotoDrag(e: React.PointerEvent) {
    if (!dragId || !pgridRef.current) return;
    const list = photosRef.current;
    const from = list.findIndex((x) => x.id === dragId);
    if (from < 0) return;
    const under = document.elementsFromPoint(e.clientX, e.clientY)
      .find((el) => el instanceof HTMLElement && el.classList.contains("pcell"));
    if (!under || !pgridRef.current.contains(under)) return;
    const to = Array.prototype.indexOf.call(pgridRef.current.children, under);
    if (to < 0 || to === from) return;
    const next = [...list];
    const [item] = next.splice(from, 1);
    next.splice(to, 0, item);
    photosRef.current = next;
    setPhotos(next);
  }

  function endPhotoDrag() {
    setDragId(null);
  }

  function retryPhoto(p: Photo) {
    if (!p.file) return; // seeded placeholder has no file to re-upload
    setPhotos((all) => all.map((x) => (x.id === p.id ? { ...x, status: "uploading", pct: 20 } : x)));
    gw.uploadMedia(p.file, p.file.name).then((asset) => {
      setPhotos((all) => all.map((x) => (x.id === p.id ? { ...x, status: "ready", pct: 100, id: asset.id, url: asset.url } : x)));
    }).catch(() => {
      setPhotos((all) => all.map((x) => (x.id === p.id ? { ...x, status: "failed" } : x)));
    });
  }

  const roots = cats.filter((c) => !c.parent_id);
  const childrenOf = (id?: string) => cats.filter((c) => c.parent_id === id);

  /** Resets the vehicle cascade whenever the category changes. */
  function resetVehicle() {
    setVehMakes([]);
    setVehModels([]);
    setVehEngines([]);
    setVehMake("");
    setVehModel("");
    setVehEngine("");
    autoKeys.current = [];
  }

  /** Fetches the manufacturers mapped to a leaf category (public endpoint). */
  async function loadVehicleMakes(categoryId: string, seq: number) {
    setVehCategoryId(categoryId);
    try {
      const ms = await gw.categoryManufacturers(categoryId);
      if (seq === reqSeq.current) setVehMakes(ms);
    } catch {
      if (seq === reqSeq.current) setVehMakes([]);
    }
  }

  /** Whether the category opens into deeper levels. */
  const hasKids = (c: Category) => childrenOf(c.id).length > 0;

  /** Drills one level down (or picks, for a leaf). Every call here is a
   *  person's own move, which is what retires the suggestion chip. */
  function open(cat: Category) {
    manualPick.current = true;
    if (hasKids(cat)) {
      setPath([]); // leaving the current branch clears the pick
      setBrowse((b) => [...b, cat]);
    } else {
      void selectLeaf(cat);
    }
  }

  /** Back to the previous level while browsing. */
  function backLevel() {
    setPath([]);
    setBrowse((b) => b.slice(0, -1));
  }

  /** Jumps to the level under the i-th breadcrumb (roots when i < 0). */
  function jumpTo(i: number) {
    const chain = path.length > 0 ? path : browse;
    setPath([]);
    setBrowse(chain.slice(0, i + 1));
  }

  /** Picks a leaf category: fetches its make list FIRST (the cascade pair
   *  layout and its claim on the Model field must be known before the
   *  attribute grid renders, so nothing shifts once it is on screen), then
   *  the attribute schema. */
  async function selectLeaf(cat: Category) {
    await selectChain([...browse, cat]);
  }

  /** The same, for a whole chain — which is what a SUGGESTION is: a leaf whose
   *  ancestors have to be put back on the breadcrumbs. */
  async function selectChain(chain: Category[]) {
    const leaf = chain[chain.length - 1];
    if (!leaf) return;
    const seq = ++reqSeq.current;
    resetVehicle();
    setBrowse(chain.slice(0, -1));
    setPath(chain);
    setAttrValues({});
    await loadVehicleMakes(leaf.id, seq);
    try {
      const defs = await gw.categoryAttributes(leaf.id);
      if (seq === reqSeq.current) setAttrs(defs);
    } catch {
      if (seq === reqSeq.current) setAttrs([]);
    }
  }

  /** The ancestry of a category id, from the flat list the page already has. */
  function chainFor(id: string): Category[] {
    const byId = new Map(cats.map((c) => [c.id, c]));
    const chain: Category[] = [];
    for (let cur = byId.get(id); cur; cur = cur.parent_id ? byId.get(cur.parent_id) : undefined) {
      chain.unshift(cur);
      if (chain.length > 8) break; // a cycle in the data: stop
    }
    return chain;
  }

  // When the drill moves to another level, pin the picker to the viewport.
  useEffect(() => {
    if (step === 1) catPanel.current?.scrollIntoView({ block: "start" });
  }, [step, browse]);

  /** Asks for a category suggestion as soon as there is anything to ask about:
   *  a photo (the model looks at it) or a title (the keywords).
   *
   *  At most twice per wizard — the first ask may go out before the seller has
   *  typed a title, and the words deserve one more chance once they exist. Both
   *  asks are cheap: with a photo, the second is answered from the server's
   *  (media, taxonomy) cache. Never blocking, and its failure is silence: the
   *  model PC is allowed to be off, and a seller must not see anything about
   *  it. */
  useEffect(() => {
    const photo = photos.find((p) => p.status === "ready") ?? null;
    const words = title.trim();
    if (!photo && !words) return;
    if (!cats.length) return;
    const already = suggestAsked.current;
    // At most one retry, and only to add a title the first ask did not have —
    // and only when that first ask had nothing to say. A confident answer about
    // the photo is already the answer.
    if (already && !(already === "photo-only" && words && !suggestionRef.current)) return;
    suggestAsked.current = words ? "with-title" : "photo-only";
    const seq = ++categorySuggestSeq.current;
    gw.suggestCategory(words, photo?.id)
      .then((answer) => {
        if (seq !== categorySuggestSeq.current || !answer.suggested_category) return;
        suggestionRef.current = answer;
        setSuggestion(answer);
      })
      .catch(() => { /* no suggestion this time — the picker is right there */ });
  }, [photos, title, cats.length, gw]);

  /** The suggestion PRE-SELECTS, once, and only when the person has not chosen
   *  anything: a suggestion that overrides a choice is a bug, not a feature. */
  useEffect(() => {
    if (step !== 1 || !suggestion || suggestionApplied.current || manualPick.current) return;
    if (path.length > 0) return;
    const chain = chainFor(suggestion.suggested_category);
    if (chain.length === 0) {
      // An id that is not in the taxonomy this page loaded (a category removed
      // between the suggestion and now): show nothing rather than invent one.
      setSuggestion(null);
      return;
    }
    suggestionApplied.current = true;
    void selectChain(chain);
  }, [step, suggestion, path.length, cats]);

  /** "Promijeni": dismiss it and start over, by hand. */
  function dismissSuggestion() {
    setSuggestion(null);
    setPath([]);
    setBrowse([]);
  }

  /** County pick resets the city/neighbourhood chain below it. */
  function pickCounty(id: string) {
    setCounty(id);
    setCity("");
    setHood("");
    setHoods([]);
    setStreet("");
    setPin(null);
  }

  async function pickCity(id: string) {
    const seq = ++reqSeq.current;
    setCity(id); setHood("");
    setStreet("");
    setPin(null);
    try {
      const kids = await gw.locations(id);
      if (seq === reqSeq.current) setHoods(kids);
    } catch { if (seq === reqSeq.current) setHoods([]); }
  }

  /** Drops the values the cascade auto-filled (before a new pick is applied). */
  function clearAutoFill() {
    if (autoKeys.current.length === 0) return;
    setAttrValues((prev) => {
      const next = { ...prev };
      for (const k of autoKeys.current) delete next[k];
      return next;
    });
    autoKeys.current = [];
  }

  /** Copies the picked catalog rows into attrValues. brand/model always come
   *  from the picks; when an engine row is given its columns are copied too.
   *  Column names are named exactly like the category_attributes keys
   *  (fuel/gearbox/drive_type already hold the Croatian enum strings,
   *  normalized at seed time). Keys absent from the category schema are
   *  skipped. The names are passed in explicitly (not read from state) so
   *  fills can happen in the same event as the pick: a model pick fills
   *  brand/model (phones, laptops); a make pick with no model catalog fills
   *  just brand (brand-only categories); an engine pick adds the spec
   *  columns (cars). */
  function applyCascadeFill(e: VehicleEngine | null, makeName?: string, modelName?: string) {
    const defKeys = new Set(attrs.map((a) => a.key));
    const fill: Record<string, string> = {};
    const put = (key: string, v: string | number | null | undefined) => {
      if (v !== undefined && v !== null && String(v) !== "" && defKeys.has(key)) fill[key] = String(v);
    };
    put("brand", makeName);
    put("model", modelName);
    if (e) {
      put("fuel", e.fuel ?? null);
      put("gearbox", e.gearbox ?? null);
      put("drive_type", e.drive_type ?? null);
      put("engine_size_cm3", e.engine_size_cm3 ?? null);
      put("power_hp", e.power_hp ?? null);
      put("torque_nm", e.torque_nm ?? null);
      put("cylinders_count", e.cylinders_count ?? null);
      put("consumption_l100", e.consumption_l100 ?? null);
    }
    clearAutoFill();
    autoKeys.current = Object.keys(fill);
    setAttrValues((prev) => ({ ...prev, ...fill }));
  }

  const makeName = (id: string) => vehMakes.find((m) => String(m.id) === id)?.name;
  const modelName = (id: string) => vehModels.find((m) => String(m.id) === id)?.name;

  async function pickVehMake(id: string) {
    const seq = ++reqSeq.current;
    setVehMake(id);
    setVehModel("");
    setVehEngine("");
    setVehEngines([]);
    setVehModels([]);
    clearAutoFill();
    // A changed make invalidates any previously chosen or typed model.
    setAttrValues((prev) => {
      const next = { ...prev };
      delete next["model"];
      return next;
    });
    if (!id) return;
    if (id === OTHER_PICK) {
      // "Ostalo": the make is not in the catalog — no model lookup; the
      // Model field turns into free text (the brand stays "Ostalo").
      applyCascadeFill(null, VEHICLE_OTHER_LABEL);
      return;
    }
    try {
      // Models are category-scoped (a manufacturer can span categories).
      const ms = await gw.manufacturerModels(vehCategoryId, id);
      if (seq !== reqSeq.current) return;
      setVehModels(ms);
      // Brand-only categories (televisions, tools, ...) have no model
      // catalog: fill the brand attribute straight from the make pick.
      if (ms.length === 0) applyCascadeFill(null, makeName(id));
    } catch {
      if (seq === reqSeq.current) {
        setVehModels([]);
        applyCascadeFill(null, makeName(id));
      }
    }
  }

  async function pickVehModel(id: string) {
    const seq = ++reqSeq.current;
    setVehModel(id);
    setVehEngine("");
    setVehEngines([]);
    clearAutoFill();
    if (!id) return;
    if (id === OTHER_PICK) {
      // "Ostalo" model: the pick itself is the value ("Ostalo"), no engine
      // lookup — the field stays a select with the choice shown.
      applyCascadeFill(null, makeName(vehMake), VEHICLE_OTHER_LABEL);
      return;
    }
    try {
      const es = await gw.modelEngines(id);
      if (seq !== reqSeq.current) return;
      setVehEngines(es);
      // Vehicles: spec fill happens when an engine row is picked. Every
      // other catalog (phones, laptops, ...) has no engines — fill the
      // brand/model attributes straight from the pick.
      if (es.length === 0) applyCascadeFill(null, makeName(vehMake), modelName(id));
    } catch {
      if (seq === reqSeq.current) {
        setVehEngines([]);
        applyCascadeFill(null, makeName(vehMake), modelName(id));
      }
    }
  }

  function pickVehEngine(id: string) {
    setVehEngine(id);
    const e = vehEngines.find((x) => String(x.id) === id);
    if (e) applyCascadeFill(e, makeName(vehMake), modelName(vehModel));
    else clearAutoFill();
  }

  // Engines arrive ordered by generation (backend ORDER BY generation, id);
  // group them so the "line" (e.g. "Corolla Sedan (2022)") is visible as
  // optgroup labels without an extra picker step.
  const engineGroups = useMemo(() => {
    const groups: { generation: string; engines: VehicleEngine[] }[] = [];
    for (const e of vehEngines) {
      const last = groups[groups.length - 1];
      if (!last || last.generation !== e.generation) groups.push({ generation: e.generation, engines: [e] });
      else last.engines.push(e);
    }
    return groups;
  }, [vehEngines]);

  const leaf = path[path.length - 1];
  // Review/preview derivations: the resolved location row (neighbourhood first,
  // then its city) — its name for the caption and its centroid/type for the pin
  // picker (the ring is sized from the type exactly like the detail map's).
  const locRow = hoods.find((h) => h.id === hood) ?? cities.find((c) => c.id === city);
  const locName = locRow?.name ?? "";
  const pinRadiusKm = radiusKmFor(locRow?.type, locRow?.id);
  const streetValue = street.trim();
  const readyPhotos = photos.filter((p) => p.status === "ready");
  // The cover/thumbnail is the first *ready* photo (its array position) —
  // reordering by drag moves the chip along with it.
  const coverIdx = photos.findIndex((p) => p.status === "ready");
  // When the catalog cascade stands in for a required schema field (brand /
  // model selects write those attributes), the select labels carry the same
  // required mark as the plain fields.
  const brandReq = attrs.some((a) => a.key === "brand" && a.required);
  const modelReq = attrs.some((a) => a.key === "model" && a.required);
  // Location step: cities load flat and are filtered by the picked county.
  const cityOptions = county ? cities.filter((c) => c.parent_id === county) : [];
  // The catalog cascade manages brand/model where a manufacturer list
  // exists (the make/model selects write those attributes) — hide those
  // schema fields so they never render twice. A category is "model-capable"
  // when ANY of its makes ships a curated model list (has_models); there the
  // Model select is always shown next to Proizvođač (disabled until a make
  // is picked) and the free-text Model field never appears — picking a make
  // therefore never relocates the Model field. Brand-only categories
  // (motorcycles, …) have no model step: their free-text Model field stays
  // editable in the grid.
  const cascadeManaged = vehMakes.length > 0;
  const modelCapable = cascadeManaged && vehMakes.some((m) => m.has_models);
  const visibleAttrs = cascadeManaged
    ? attrs.filter((a) => a.key !== "brand" && (a.key !== "model" || !modelCapable))
    : attrs;
  // Big schemas (>12 fields) are rendered in topic sections.
  const attrGroups = visibleAttrs.length > 12 ? groupAttrs(visibleAttrs) : null;

  /** Yellow asterisk marking a required field (optional fields stay plain). */
  const reqMark = <span className="req-mark" aria-hidden="true">*</span>;

  /** Boolean attribute: compact checkbox chip (checked = "true", unchecked =
   *  not sent at all). Chips render in their own full-width row, separate
   *  from the labeled fields, so the two columns stay aligned. */
  function chipControl(a: AttributeField) {
    return (
      <label className={"ck" + (attrValues[a.key] === "true" ? " on" : "") + (a.required ? " req" : "")}>
        <input type="checkbox" checked={attrValues[a.key] === "true"}
               onChange={(e) => setAttrValues((prev) => {
                 const next = { ...prev };
                 if (e.target.checked) next[a.key] = "true";
                 else delete next[a.key];
                 return next;
               })} />
        <span className={"lbl" + (a.required ? " req" : "")}>{a.label}{a.required ? reqMark : null}</span>
      </label>
    );
  }

  /** Non-boolean attribute: label above + select/input below (two columns).
   *  Required fields get the "req" wrapper class — the input itself is rimmed
   *  in amber with a soft yellow underglow; the label only gains the star. */
  function fieldControl(a: AttributeField) {
    // Boja: swatch pills (colour dot + name) on a full-width row instead of
    // the plain select — clearing the pick omits the attribute entirely.
    if (a.key === "color" && a.values?.length) {
      return (
        <div className={"field color-field" + (a.required ? " req" : "")}>
          <label>{a.label}{a.required ? reqMark : null}</label>
          <ColorChips def={a} value={attrValues[a.key] ?? ""}
                      onPick={(v) => setAttrValues((prev) => {
                        const next = { ...prev };
                        if (v) next[a.key] = v;
                        else delete next[a.key];
                        return next;
                      })} />
        </div>
      );
    }
    return (
      <div className={"field" + (a.required ? " req" : "")}>
        <label htmlFor={"attr-" + a.key}>{a.label}{a.required ? reqMark : null}</label>
        {a.values?.length ? (
          <select className="select" id={"attr-" + a.key} value={attrValues[a.key] ?? ""}
                  onChange={(e) => setAttrValues({ ...attrValues, [a.key]: e.target.value })}>
            <option value="">{SELECT_PLACEHOLDER}</option>
            {a.values.map((v) => <option key={v}>{v}</option>)}
          </select>
        ) : a.type === "number" ? (
          <input className="input" id={"attr-" + a.key} type="number" value={attrValues[a.key] ?? ""}
                 onChange={(e) => setAttrValues({ ...attrValues, [a.key]: e.target.value })} />
        ) : (
          <input className="input" id={"attr-" + a.key} value={attrValues[a.key] ?? ""}
                 onChange={(e) => setAttrValues({ ...attrValues, [a.key]: e.target.value })} />
        )}
      </div>
    );
  }

  const canContinue = [
    title.trim().length >= 5 && readyPhotos.length > 0,
    Boolean(leaf),
    attrs.filter((a) => a.required).every((a) => attrValues[a.key]),
    Boolean(city) && Number(price) > 0,
    true,
  ][step];

  async function publish() {
    setPublishing(true);
    setPublishError(null);
    try {
      const created = await gw.createListing({
        title,
        description,
        price_cents: Math.round(Number(price) * 100),
        condition,
        category_id: leaf?.id,
        location_id: hood || city,
        attributes: attrValues,
        image_urls: readyPhotos.map((p) => p.url ?? p.id),
        // Street is optional: empty/absent = unset on the backend.
        ...(streetValue ? { street: streetValue } : {}),
        // The seller's own point ("seller"), or one proposed by a street
        // suggestion they accepted ("street"). Absent = the listing keeps its
        // approximate location and the API spreads the location centroid.
        ...(pin ? { pin_lat: pin.lat, pin_lon: pin.lon, pin_source: pin.source } : {}),
        // The chosen tier. The server recomputes the deadline from it.
        duration_days: duration,
      });
      setPublished(created);
    } catch (e) {
      setPublishError((e instanceof ApiError && e.serverMessage) || SOMETHING_WENT_WRONG);
    } finally {
      setPublishing(false);
    }
  }

  if (published) {
    return (
      <div className="published">
        <div className="published-card">
          <span className="published-badge" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.6"><path d="m5 12.5 4.5 4.5L19 7.5" /></svg>
          </span>
          <h1>{YOUR_AD_IS_LIVE}</h1>
          <p className="published-title">{published.title}</p>
          <p className="published-price num">{formatPrice(published.price_cents, CURRENCY_SYMBOL)}</p>
          <div className="published-actions">
            <a href={"/listing/" + published.id} className="btn btn-primary">{VIEW_LISTING}</a>
            <a href="/sell" className="btn btn-secondary">{PUBLISH_ANOTHER}</a>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="sell-wizard" style={{ maxWidth: 760, marginInline: "auto" }}>
      <h1>{POST_AN_AD_TITLE}</h1>

      <ol className="stepper" aria-label="Napredak">
        {STEPS.map((label, i) => (
          <li key={label} className={i === step ? "current" : i < step ? "done" : ""}>
            <span className="step-dot num">{i + 1}</span><span className="lbl">{label}</span>
          </li>
        ))}
      </ol>

      {step === 0 && (
        <div className="panel">
          <div className="field">
            <label htmlFor="title">{SELL_TITLE_LABEL}</label>
            <input className={"input" + (titleTouched && title.length < 5 ? " err" : "")} id="title" value={title}
                   onChange={(e) => setTitle(e.target.value)} onBlur={() => setTitleTouched(true)}
                   placeholder={SELL_TITLE_PLACEHOLDER} maxLength={80} autoComplete="off" />
            <span className={"err-msg" + (titleTouched && title.length < 5 ? " show" : "")}>{SELL_TITLE_ERROR}</span>
            <span className="hint">{SELL_TITLE_HINT}</span>
          </div>
          <h3 style={{ margin: "8px 0 2px" }}>{SELL_PHOTOS_LABEL}</h3>
          <p className="hint" style={{ margin: "0 0 14px" }}><span className="num">POST /media</span> · {SELL_PHOTOS_HINT}</p>
          <button className="dropzone" type="button" role="button" tabIndex={0} style={{ width: "100%" }} onClick={addPhoto}>
            <svg width="30" height="30" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.4" style={{ margin: "0 auto 10px" }}><rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" /></svg>
            <strong style={{ color: "var(--fg)", fontWeight: 500 }}>{SELL_DROPZONE_TITLE}</strong><br />
            {SELL_DROPZONE_SUB}
          </button>
          {photos.length > 0 && (
            <div className={"pgrid" + (dragId ? " drag-active" : "")} ref={pgridRef}>
              {photos.map((p, i) => (
                <div key={p.id} data-id={p.id}
                     className={"pcell" + (i === coverIdx && p.status === "ready" ? " cover" : "") + (p.status === "failed" ? " failed" : "") + (dragId === p.id ? " dragging" : "")}
                     onPointerDown={(e) => startPhotoDrag(e, p)}
                     onPointerMove={movePhotoDrag}
                     onPointerUp={endPhotoDrag}
                     onPointerCancel={endPhotoDrag}>
                  {p.preview ? <img src={p.preview} alt="" draggable={false} /> : (
                    <svg className="g" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.3"><rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" /></svg>
                  )}
                  {i === coverIdx && p.status === "ready" && <span className="pcover-chip">{SELL_COVER_CHIP}</span>}
                  {p.status === "uploading" && (
                    <>
                      <span className="ppct">{p.pct}%</span>
                      <span className="pbar" style={{ width: p.pct + "%" }} />
                    </>
                  )}
                  {p.status === "failed" && (
                    <button className="pretry" onClick={() => retryPhoto(p)}>{RETRY_UPLOAD_LINK}</button>
                  )}
                  {p.status === "ready" && (
                    <span className="ptools">
                      <button className="ptool" aria-label="Ukloni fotografiju" onClick={() => removePhoto(p)}>
                        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="M4 7h16M9 7V5h6v2M7 7l1 13h8l1-13" /></svg>
                      </button>
                    </span>
                  )}
                </div>
              ))}
            </div>
          )}
          <p className="photo-count" aria-live="polite">{SELL_PHOTO_COUNT_PREFIX}{readyPhotos.length}</p>
          {photos.length > 1 && (
            <p className="hint" style={{ marginTop: 4 }}>{SELL_PHOTOS_REORDER_HINT}</p>
          )}
        </div>
      )}

      {step === 1 && (
        <div className="panel" ref={catPanel}>
          <h3 style={{ marginBottom: 2 }}>{SELL_PICK_CATEGORY_TITLE}</h3>
          <p className="hint" style={{ margin: "0 0 16px" }}>{SELL_PICK_CATEGORY_HINT}</p>

          {/* The suggestion, when there is one. It is a chip and not a dialog:
              the picker below is already showing the answer, and this only
              explains WHY it is filled in — which is the honest thing to do
              when a photograph was involved. */}
          {suggestion && !manualPick.current && suggestionApplied.current && path.length > 0 ? (
            <div className="cat-suggest" role="status">
              <span className="cat-suggest-star" aria-hidden="true">✨</span>
              <span className="cat-suggest-text">
                {SELL_SUGGEST_LABEL}: <strong>{path[path.length - 1].name}</strong>
                {suggestion.source === "vision" ? <span className="meta"> · {SELL_SUGGEST_FROM_PHOTO}</span> : null}
              </span>
              <button type="button" className="change-link" onClick={dismissSuggestion}>{SELL_SUGGEST_CHANGE}</button>
              <button type="button" className="change-link cat-suggest-dismiss" onClick={() => { setSuggestion(null); manualPick.current = true; }}>
                {SELL_SUGGEST_DISMISS}
              </button>
            </div>
          ) : null}

          {(browse.length > 0 || path.length > 0) && (
            <div className="crumbs" aria-live="polite">
              {(path.length > 0 ? path : browse).map((c, i, chain) => (
                <span key={c.id} style={{ display: "inline-flex", alignItems: "center", gap: 7 }}>
                  {i > 0 && <span className="crumb-sep">›</span>}
                  {i < chain.length - 1 ? (
                    <button type="button" className="crumb crumb-btn" onClick={() => jumpTo(i)}>{c.name}</button>
                  ) : (
                    <span className={"crumb" + (path.length > 0 ? " leaf" : "")}>{c.name}</span>
                  )}
                </span>
              ))}
            </div>
          )}

          {path.length > 0 && (
            <div className="chosen-bar">
              <span className="chosen-ico" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.6"><path d="m5 12.5 4.5 4.5L19 7.5" /></svg>
              </span>
              <span className="chosen-name">{path.map((c) => c.name).join(" › ")}</span>
              <button type="button" className="change-link" onClick={() => { setPath([]); setBrowse([]); }}>{SELL_CATEGORY_CHANGE}</button>
            </div>
          )}

          {browse.length > 0 && (
            <div className="cat-drill-head">
              <button type="button" className="back-chip" onClick={backLevel}>{BACK_GLYPH}<span>{HOME_BACK}</span></button>
              <span className="level-mark">{categoryGlyph(browse[browse.length - 1].id)}</span>
              <h4 className="level-name">{browse[browse.length - 1].name}</h4>
            </div>
          )}

          <div className="cat-level">
            {(browse.length > 0 ? childrenOf(browse[browse.length - 1].id) : roots).map((c) => {
              const sel = path[path.length - 1]?.id === c.id;
              return (
                <button key={c.id} type="button" className="cat-item" aria-current={sel} onClick={() => open(c)}>
                  <span className="row-ico">{categoryGlyph(c.id)}</span>
                  <span className="grow">{c.name}</span>
                  {hasKids(c) ? (
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true"><path d="m9 6 6 6-6 6" /></svg>
                  ) : sel ? (
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m5 12.5 4.5 4.5L19 7.5" /></svg>
                  ) : null}
                </button>
              );
            })}
          </div>
        </div>
      )}

      {step === 2 && (
        <div className="panel">
          <h3 style={{ marginBottom: 2 }}>{SELL_ITEM_DETAILS_TITLE}</h3>
          <p className="hint" style={{ margin: "0 0 10px" }}>{SELL_ITEM_DETAILS_HINT}</p>
          {attrs.some((a) => a.required) && (
            <p className="hint req-legend"><span className="req-mark" aria-hidden="true">*</span>{SELL_REQUIRED_LEGEND}</p>
          )}
          {vehMakes.length > 0 && (
            <div className="cascade-box">
              <p className="hint" style={{ margin: "0 0 12px" }}>{VEHICLE_PICKER_HINT}</p>
              <div className="field-grid">
                <div className={"field" + (brandReq ? " req" : "")}>
                  <label htmlFor="veh-make">{MANUFACTURER_LABEL}{brandReq ? <span className="req-mark" aria-hidden="true">*</span> : null}</label>
                  <select className="select" id="veh-make" value={vehMake}
                          onChange={(e) => void pickVehMake(e.target.value)}>
                    <option value="">{SELECT_PLACEHOLDER}</option>
                    {vehMakes.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                    <option value={OTHER_PICK}>{VEHICLE_OTHER_LABEL}</option>
                  </select>
                </div>
                {modelCapable && (vehMake === OTHER_PICK ? (
                  // "Ostalo" manufacturer: no catalog model list exists for
                  // it, so the Model slot turns into free text (still right
                  // next to Proizvođač, same column, no layout shift).
                  <div className={"field" + (modelReq ? " req" : "")}>
                    <label htmlFor="veh-model">{VEHICLE_MODEL_LABEL}{modelReq ? <span className="req-mark" aria-hidden="true">*</span> : null}</label>
                    <input className="input" id="veh-model" value={attrValues["model"] ?? ""}
                           placeholder={VEHICLE_MODEL_FREE_PLACEHOLDER}
                           onChange={(e) => setAttrValues({ ...attrValues, model: e.target.value })} />
                  </div>
                ) : (
                  <div className={"field" + (modelReq ? " req" : "")}>
                    <label htmlFor="veh-model">{VEHICLE_MODEL_LABEL}{modelReq ? <span className="req-mark" aria-hidden="true">*</span> : null}</label>
                    <select className="select" id="veh-model" value={vehModel}
                            disabled={!vehMake || vehModels.length === 0}
                            onChange={(e) => void pickVehModel(e.target.value)}>
                      <option value="">{vehMake && vehModels.length > 0 ? SELECT_PLACEHOLDER : "\u2014"}</option>
                      {vehModels.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                      {vehModels.length > 0 && <option value={OTHER_PICK}>{VEHICLE_OTHER_LABEL}</option>}
                    </select>
                  </div>
                ))}
                {vehModel && vehEngines.length > 0 && (
                  <div className="field" style={{ gridColumn: "1 / -1" }}>
                    <label htmlFor="veh-engine">{VEHICLE_ENGINE_LABEL}</label>
                    <select className="select" id="veh-engine" value={vehEngine}
                            onChange={(e) => pickVehEngine(e.target.value)}>
                      <option value="">{SELECT_PLACEHOLDER}</option>
                      {engineGroups.map((g) => (
                        <optgroup key={g.generation || "none"} label={g.generation || "—"}>
                          {g.engines.map((e) => <option key={e.id} value={e.id}>{e.label}</option>)}
                        </optgroup>
                      ))}
                    </select>
                  </div>
                )}
              </div>
            </div>
          )}
          {visibleAttrs.length === 0 ? (
            <div className="panel" style={{ padding: "18px 20px", background: "var(--surface)", borderStyle: "dashed" }}>
              <strong style={{ fontWeight: 600 }}>{SELL_ATTR_EMPTY_TITLE}</strong>
              <p className="hint" style={{ margin: "4px 0 0" }}>{SELL_ATTR_EMPTY_HINT}</p>
            </div>
          ) : (
            <div className="field-grid">
              {(attrGroups ?? [{ title: "", items: visibleAttrs }]).map((g) => {
                const fields = g.items.filter((a) => a.type !== "boolean");
                const chips = g.items.filter((a) => a.type === "boolean");
                return (
                  <Fragment key={g.title || "attrs"}>
                    {attrGroups && attrGroups.length > 1 && <h4 className="attr-group">{g.title}</h4>}
                    {fields.map((a) => <Fragment key={a.key}>{fieldControl(a)}</Fragment>)}
                    {chips.length > 0 && (
                      <div className="ck-wrap">
                        {chips.map((a) => <Fragment key={a.key}>{chipControl(a)}</Fragment>)}
                      </div>
                    )}
                  </Fragment>
                );
              })}
            </div>
          )}
          <div className="field" style={{ marginTop: 20 }}>
            <label htmlFor="desc">{SELL_DESC_LABEL}</label>
            <textarea className="textarea" id="desc" value={description} onChange={(e) => setDescription(e.target.value)}
                      placeholder={SELL_DESC_PLACEHOLDER} maxLength={2000} />
            <span className="hint num" style={{ alignSelf: "flex-end" }}>{description.length} / 2000</span>
          </div>
        </div>
      )}

      {step === 3 && (
        <div className="panel">
          <h3 style={{ marginBottom: 2 }}>{SELL_LOCATION_TITLE}</h3>
          <p className="hint" style={{ margin: "0 0 18px" }}>{SELL_LOCATION_HINT}</p>
          <div className="field">
            <label htmlFor="county">{SELL_COUNTY_LABEL}</label>
            <select className="select" id="county" value={county} onChange={(e) => pickCounty(e.target.value)}>
              <option value="">{SELL_COUNTY_PLACEHOLDER}</option>
              {counties.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </div>
          <div className="field">
            <label htmlFor="city">{CITY_LABEL}</label>
            <select className="select" id="city" value={city} disabled={!county}
                    onChange={(e) => void pickCity(e.target.value)}>
              <option value="">{county ? SELECT_CITY_PLACEHOLDER : "—"}</option>
              {cityOptions.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </div>
          {hoods.length > 0 && (
            <div className="field">
              <label htmlFor="hood">{NEIGHBOURHOOD_LABEL}</label>
              <select className="select" id="hood" value={hood} onChange={(e) => { setHood(e.target.value); setPin(null); }}>
                <option value="">{NEIGHBOURHOOD_OPTIONAL}</option>
                {hoods.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
              </select>
            </div>
          )}
          {/* Optional street line — appears once a city is chosen. Free text
              with suggestions from the OSM street table of that city; picking
              one only *proposes* the pin, and typing something the table does
              not know is always allowed (the seller drags the pin instead). */}
          {city && (
            <div className="field">
              <label htmlFor="street">{STREET_LABEL}</label>
              <div className="combo">
                <input className="input" id="street" value={street}
                       onChange={(e) => setStreet(e.target.value)}
                       onKeyDown={onStreetKeyDown}
                       onFocus={() => { if (suggestions.length > 0) setSuggestOpen(true); }}
                       placeholder={STREET_PLACEHOLDER} maxLength={120}
                       autoComplete="off" role="combobox" aria-expanded={suggestOpen}
                       aria-autocomplete="list" aria-controls="street-suggestions"
                       aria-activedescendant={activeSuggest >= 0 ? `street-suggestion-${activeSuggest}` : undefined} />
                {suggestOpen && (
                  <ul className="combo-list" id="street-suggestions" role="listbox" aria-label={SELL_STREET_SUGGEST_ARIA}>
                    {suggestions.map((s, i) => (
                      <li key={s.id} id={`street-suggestion-${i}`} role="option" aria-selected={i === activeSuggest}
                          className={i === activeSuggest ? "combo-item is-active" : "combo-item"}
                          onMouseDown={(e) => { e.preventDefault(); pickStreet(s); }}>
                        {s.name}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
              {(suggestOpen || suggestEmpty) && (
                <span className="hint">{suggestOpen ? SELL_STREET_SUGGEST_HINT : SELL_STREET_NO_MATCH}</span>
              )}
            </div>
          )}
          {/* Exact-location picker: the area the listing belongs to, plus a pin
              the seller can drag or click into place at any moment. Absent for
              locations without coordinates (none in the seeded taxonomy). */}
          {locRow?.lat != null && locRow?.lon != null && (
            <div className="field" style={{ marginTop: 18 }}>
              <PinPickerMap
                lat={locRow.lat}
                lon={locRow.lon}
                radiusKm={pinRadiusKm}
                pin={pin}
                onPinChange={(p) => setPin({ ...p, source: "seller" })}
                onPinReset={() => setPin(null)}
                ariaLabel={SELL_PIN_ARIA}
              />
            </div>
          )}
          <div className="field">
            <label htmlFor="price">{PRICE_LABEL}</label>
            <input className="input num" id="price" type="number" min="0" step="any" value={price} onChange={(e) => setPrice(e.target.value)}
                   placeholder={PRICE_EXAMPLE_PLACEHOLDER} style={{ maxWidth: 180 }} />
          </div>
          <div className="seg" style={{ marginBottom: 18 }}>
            {(["new", "used"] as const).map((c) => (
              <label key={c}>
                <input type="radio" name="cond" checked={condition === c} onChange={() => setCondition(c)} />
                {CONDITION_LABELS[c]}
              </label>
            ))}
          </div>
        </div>
      )}

      {step === 4 && (
        <div className="panel">
          <h3 style={{ marginBottom: 2 }}>{SELL_REVIEW_TITLE}</h3>
          <p className="hint" style={{ margin: "0 0 18px" }}>{SELL_REVIEW_HINT}</p>
          <div className="rv-wrap">
            <div className="lcard">
              <div className="lcard-media ph">
                {readyPhotos[0]?.preview ? <img src={readyPhotos[0].preview} alt="" /> : (
                  <svg className="ph-glyph" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.2"><rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" /></svg>
                )}
              </div>
              <div className="lcard-body">
                <div className="price">{CURRENCY_SYMBOL}{price || "na upit"}</div>
                <div className="lcard-title">{title || "nije postavljeno"}</div>
                <div className="lcard-meta">
                  <span>{streetValue ? streetValue + " · " : ""}{locName}</span>
                  <span className="num">{readyPhotos.length}</span>
                </div>
              </div>
            </div>
            <dl>
              <div className="review-row"><dt>{REVIEW_TITLE_LABEL}</dt><dd>{title || "nije postavljeno"}</dd></div>
              <div className="review-row"><dt>{REVIEW_CATEGORY_LABEL}</dt><dd>{path.map((c) => c.name).join(" › ")}</dd></div>
              {streetValue && (
                <div className="review-row"><dt>{REVIEW_STREET_LABEL}</dt><dd>{streetValue}</dd></div>
              )}
              <div className="review-row"><dt>{REVIEW_PRICE_LABEL}</dt><dd>{CURRENCY_SYMBOL}{price || "na upit"} · {CONDITION_LABELS[condition]}</dd></div>
              <div className="review-row">
                <dt>{SELL_PIN_LABEL}</dt>
                <dd className="num">{pin ? `${pin.lat.toFixed(5)}, ${pin.lon.toFixed(5)}` : SELL_PIN_STATE_APPROX}</dd>
              </div>
              <div className="review-row"><dt>{REVIEW_PHOTOS_READY_LABEL}</dt><dd className="num">{readyPhotos.length}</dd></div>
              <div className="review-row">
                <dt>{REVIEW_DURATION_LABEL}</dt>
                <dd>{duration === 0 ? DURATION_LABEL_UNLIMITED : daysLabel(duration)} · {DURATION_FREE}</dd>
              </div>
            </dl>
          </div>

          {/* Trajanje oglasa: a decision made once, next to the publish button —
              not a sixth wizard step. Every tier is free until payments exist,
              and the fine print says so instead of showing a fake price. */}
          <div className="duration-card">
            <h3 style={{ marginBottom: 2 }}>{DURATION_HEADING}</h3>
            <p className="hint" style={{ margin: "0 0 12px" }}>{DURATION_COMING_SOON}</p>
            <div className="duration-options" role="radiogroup" aria-label={DURATION_HEADING}>
              {durations.map((d) => (
                <label key={d.days} className={"duration-option" + (duration === d.days ? " sel" : "")}>
                  <input
                    type="radio"
                    name="duration"
                    checked={duration === d.days}
                    onChange={() => setDuration(d.days)}
                  />
                  <span className="dur-days">{d.days === 0 ? DURATION_LABEL_UNLIMITED : daysLabel(d.days)}</span>
                  <span className="dur-price">{d.price_cents === 0 ? DURATION_FREE : formatPrice(d.price_cents, CURRENCY_SYMBOL)}</span>
                </label>
              ))}
            </div>
          </div>
        </div>
      )}

      <div className="row-between" style={{ marginTop: 20 }}>
        <button type="button" className="btn btn-secondary" disabled={step === 0} onClick={() => setStep(step - 1)}>{BACK_BUTTON}</button>
        <p className="hint gate-hint" role="status" style={{ flex: 1, textAlign: "right", marginRight: 8 }}>
          {GATES[step] ? (canContinue ? "" : GATES[step]) : ""}
        </p>
        {step < 4 ? (
          <button
            type="button"
            className="btn btn-primary"
            disabled={!canContinue}
            onClick={() => {
              // Leaving the category step with the suggested category still
              // chosen is "I kept it" — the one signal that says whether the
              // model helps. Reported once, and its failure is silent.
              if (step === 1 && suggestion && suggestion.id && suggestionApplied.current &&
                  !manualPick.current && !suggestionAccepted.current &&
                  path[path.length - 1]?.id === suggestion.suggested_category) {
                suggestionAccepted.current = true;
                gw.acceptSuggestion(suggestion.id).catch(() => undefined);
              }
              setStep(step + 1);
            }}
          >{CONTINUE_BUTTON}</button>
        ) : (
          <button type="button" className="btn btn-primary" disabled={!canContinue || publishing} onClick={() => void publish()}>
            {publishing ? PUBLISHING_STATUS : PUBLISH_AD_BUTTON}
          </button>
        )}
      </div>
      {publishError && (
        <p className="err-msg show" role="alert" style={{ marginTop: 12, textAlign: "center" }}>{publishError}</p>
      )}
    </div>
  );
}
