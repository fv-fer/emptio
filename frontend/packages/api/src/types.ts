/** Shapes observed in the Go services' internal models — no invented endpoints. */

export interface AuthUser {
  id: string;
  email?: string;
  name?: string;
  account_type: "person" | "business";
  created_at?: string;
}

export interface Tokens {
  access_token: string;
  refresh_token: string;
}

export interface Category {
  id: string;
  name: string;
  parent_id: string | null;
}

export interface AttributeField {
  key: string;
  label: string;
  type: string; // "text" | "select" | "number" …
  required: boolean;
  values?: string[];
  searchable?: boolean;
  /** Curated "show for search" flag — only attributes with in_search=true
   *  appear in the search widget / results sidebar for this category. */
  in_search?: boolean;
}

export interface LocationNode {
  id: string;
  name: string;
  parent_id: string | null;
  type?: string; // "county" | "city" | "neighbourhood"
  lat?: number;
  lon?: number;
}

export interface MediaAsset {
  id: string;
  status: string;
  /** Public media URL for listings (gateway-served bytes). */
  url: string;
  /** Processed variant URLs as returned by media-service (web/thumb/hd). */
  urls?: { thumb?: string; web?: string; hd?: string };
  /** Legacy alias of urls, kept for older cached shapes. */
  variants?: { thumb?: string; web?: string; hd?: string };
}

export interface Listing {
  id: string;
  title: string;
  description?: string;
  price_cents?: number;
  condition?: string;
  category_id: string;
  category_name?: string;
  location_id?: string;
  location_name?: string;
  /** The location row's type ("country"|"county"|"city"|"neighbourhood") —
   *  map views size the approximate-area circle from it. */
  location_type?: string;
  /** Seller-entered street line (free text, display-only; empty when unset).
   *  Never geocoded: the map point comes from pin_source below, not this text. */
  street?: string;
  seller_id?: string;
  status?: "active" | "sold" | "archived";
  attributes?: Record<string, string>;
  // Display-only key/label/value triples for listing cards, enriched by the
  // search consumer from the category's curated card_attrs schema. unit is
  // the display unit (e.g. "km", "GB"); empty when the attribute has none.
  card_attrs?: { key: string; label: string; value: string; unit?: string }[];
  /** View counter maintained by the search consumer (user.viewed events);
   *  the results page defaults to sorting by it, descending. */
  views?: number;
  image_urls?: string[];
  lat?: number;
  lon?: number;
  /** How lat/lon were resolved: "location" = the deterministic per-listing
   *  spread around the location row's centroid (approximate, and what the maps
   *  label as such); "seller" = the point the seller placed on the sell page;
   *  "street" = resolved from the street name. */
  pin_source?: PinSource;
  /** Meilisearch geo object present on search hits (map pins). */
  _geo?: { lat: number; lng: number };
  created_at?: string;
  updated_at?: string;
}

/** Provenance of a listing's map point — see Listing.pin_source. */
export type PinSource = "seller" | "street" | "location";

/** One street suggested by the sell page's autocomplete
 *  (`GET /api/v1/locations/{id}/streets`). Derived from OpenStreetMap and
 *  scoped to the chosen city; `lat`/`lon` are the street's own point, which the
 *  picker offers as the pin position. */
export interface Street {
  id: string;
  city_id: string;
  name: string;
  lat: number;
  lon: number;
  /** How many OSM way pieces were merged into this street — a popularity proxy
   *  the ranking uses, and a hint that the name is a real, mapped street. */
  segment_count: number;
}

/** The two conditions the API accepts. */
export type ListingCondition = "new" | "used";

/** Body for creating or updating a listing. Typed rather than a loose record so
 *  the compiler catches the required quartet — the mobile sell screen shipped
 *  without location_id, which the API rejects with a 400. `pin_lat` + `pin_lon`
 *  are optional and must be sent together; omitting both means "no exact point"
 *  (the API then spreads the location centroid, and an update clears any
 *  existing pin). */
export interface ListingWrite {
  title: string;
  price_cents: number;
  category_id: string;
  location_id: string;
  description?: string;
  condition?: ListingCondition;
  street?: string;
  attributes?: Record<string, string>;
  image_urls?: string[];
  pin_lat?: number;
  pin_lon?: number;
  pin_source?: PinSource;
}

export interface RecommendationPage {
  items: Listing[];
  next_cursor: string;
  pool: string;
}

export interface Conversation {
  id: string;
  listing_id?: string;
  buyer_id?: string;
  seller_id?: string;
  participants?: string[];
  last_message_at?: string;
}

export interface ChatAttachment {
  id: string;
  type?: string; // image | video
  keys?: Record<string, string>; // MinIO object keys, presigned on demand
  content_type?: string;
}

export interface Message {
  id: string;
  conversation_id: string;
  sender_id: string;
  /** The service names the payload field `text` (HTTP + WS frames). */
  text: string;
  body?: string; // legacy alias, kept for older cached shapes
  attachment?: ChatAttachment;
  created_at: string;
}

/**
 * Query parameters read by the gateway's search handler (services/search-service).
 * `page`/`per_page` are the legacy paged variant; `cursor`/`limit` the newer one.
 */
export interface SearchQuery {
  q?: string;
  category_id?: string;
  category_ids?: string;
  condition?: string;
  price_min?: number;
  price_max?: number;
  location_id?: string;
  location_ids?: string;
  lat?: number;
  lon?: number;
  radius_km?: number;
  cursor?: string;
  limit?: number;
  page?: number;
  per_page?: number;
  /** Any other key passes through to GET /api/v1/search — the backend reads
   *  attr_<key>_eq|min|max (category attribute filters) and ignores unknowns. */
  [key: string]: string | number | undefined;
}

export interface RecommendationQuery {
  cursor?: string;
  /** handler caps this at 50 */
  limit?: number;
}

// ── vehicle catalog (listings DB, seeded from seed/*.enc) ────────────────────
// Public endpoints: GET /categories/{id}/manufacturers,
// GET /categories/{categoryId}/manufacturers/{manufacturerId}/models,
// GET /models/{id}/engines.

export interface VehicleManufacturer {
  id: number;
  name: string;
  group_name?: string;
  /** Whether this make ships a curated model list within the category
   *  (false for brand-only picker categories, e.g. televisions). */
  has_models?: boolean;
}

/** A model within ONE category — a manufacturer can span several categories
 *  (Apple → phones + laptops), so model lists are always resolved per
 *  category and every row carries its category_id. */
export interface VehicleModel {
  id: number;
  category_id?: string;
  manufacturer_id: number;
  name: string;
  year_start?: number | null;
  year_end?: number | null;
}

/** One engine row of a model. The typed fields are named exactly like the
 *  category_attributes keys (fuel/gearbox/drive_type hold the Croatian enum
 *  strings, normalized at seed time), so the sell page can copy a row
 *  straight into listing attributes. null = not known/not mappable. */
export interface VehicleEngine {
  id: number;
  model_id: number;
  /** display: e.g. "1.8L CVT FWD (140 HP)" */
  label: string;
  /** display line, e.g. "Corolla Sedan (2022)" — grouped in the picker */
  generation: string;
  fuel?: string | null;
  gearbox?: string | null;
  drive_type?: string | null;
  engine_size_cm3?: number | null;
  power_hp?: number | null;
  cylinders_count?: number | null;
  consumption_l100?: number | null;
  torque_nm?: number | null;
}
