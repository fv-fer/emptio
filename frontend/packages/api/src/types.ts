/** Shapes observed in the Go services' internal models — no invented endpoints. */

export interface AuthUser {
  id: string;
  email?: string;
  name?: string;
  account_type: "person" | "business";
  created_at?: string;
  /** E.164-ish phone the seller published (null/absent when never set). */
  phone?: string | null;
  /** Always false today: there is no SMS provider in this stack, so the
   *  settings page says "nije potvrđen" instead of faking a checkmark. */
  phone_verified?: boolean;
  /** Whether buyers may see the phone on the seller's listings (default true).
   *  Honoured server-side: with false, GET /sellers/{id} returns no phone key
   *  at all, so no client bug can leak a hidden number. */
  show_phone?: boolean;
  /** False for a Google/Facebook-only account (which sets its first password
   *  in settings rather than confirming the old one). */
  has_password?: boolean;
  provider_links?: ProviderLink[];
  /** Whether the address has been confirmed. False only for an e-mail signup
   *  that has not opened its link (a provider signup is verified by the
   *  provider), and the two writes that attract abuse — publishing a listing and
   *  messaging a seller — are refused until it is true. */
  email_verified?: boolean;
  /** An address change waiting for its own confirmation, so settings can say so
   *  instead of pretending the change happened. */
  pending_email?: string;
}

/** One connected sign-in provider, as shown in "Povezani računi". The e-mail
 *  is the provider's own address, stored so the row can say WHICH account is
 *  connected — it is display/audit data, never a login key. */
export interface ProviderLink {
  provider: "google" | "facebook";
  email?: string;
  linked_at?: string;
}

export interface Tokens {
  access_token: string;
  refresh_token: string;
}

/** One confirmed sale as its seller sees it (GET /api/v1/me/sales). */
export interface ConfirmedSale {
  listing_id: string;
  title: string;
  buyer_id: string;
  confirmed_at: string;
}

/** How many listings the seller may still take down by hand this month. The
 *  rule exists so that "ukloni" is not the reflex and "prodano" is. */
export interface RemovalQuota {
  limit: number;
  used: number;
  remaining: number;
  window_days: number;
  resets_at: string;
}

/** The public seller profile behind the seller card
 *  (GET /api/v1/sellers/{id}). `phone` is absent unless the seller publishes
 *  it, and e-mail is never part of this payload. */
export interface SellerProfile {
  id: string;
  name?: string;
  /** The number of DISTINCT people who have confirmed buying from this seller
   *  — five sales to two people is two, not five. */
  verified_sales?: number;
  member_since?: string;
  phone?: string;
}

/** One duration tier from GET /api/v1/listings/durations — the server is the
 *  authority on what it accepts, so the sell page cannot drift from it. */
export interface DurationOption {
  /** 30 | 60 | 90, or 0 for unlimited. */
  days: number;
  /** 0 while every tier is free (payments are a later phase). */
  price_cents: number;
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
  /** The buyer the seller named when marking it sold (absent = "somebody
   *  else"). Naming is a claim, not proof: only `sale_confirmed_at` — set by
   *  that buyer's own confirmation — counts towards the seller's record. */
  sold_to_user_id?: string | null;
  sale_confirmed_at?: string | null;
  /** The STORED state. Six values: pause (seller's holiday) and suspended
   *  (moderator's review) are different things, and `archived` is retired —
   *  it is kept in the union only so an old cached payload cannot break the
   *  type (the server never sends it any more). */
  status?: ListingStatus;
  /** What the SERVER says the listing is right now, derived per read: an
   *  `active` row whose deadline has passed reads as `expired` before any
   *  sweeper has run. Clients format this and never decide visibility — a
   *  device with a wrong clock cannot make an expired ad look live. */
  state?: ListingState;
  /** The tier the seller chose: 30 | 60 | 90, or 0 for unlimited. */
  duration_days?: number;
  /** When the seller's duration runs out (null = unlimited). */
  expires_at?: string | null;
  /** When advertising stops: equal to expires_at while active, and
   *  sold_at + 24 h once the listing sells. */
  visible_until?: string | null;
  /** End of a seller's holiday pause — the listing returns by itself. */
  paused_until?: string | null;
  /** When an ACCEPTED hold on this listing ends, or null when nobody holds it.
   *  It is a deadline compared at read time, so a hold ends at the right second
   *  with every worker down — and the card's "Rezervirano" badge is drawn from
   *  it (and from `state`). */
  reserved_until?: string | null;
  /** How many holds/asks this listing carries. Only the SELLER's own read
   *  (/me/listings) carries it: "Moji oglasi" shows a "Rezervacije (2)" badge
   *  so a seller with something to answer knows where to look. */
  reservation_count?: number;
  sold_at?: string | null;
  /** Start of a moderator's review. A suspension has NO end date: only an
   *  approve or a reject changes it, which is why the UI shows "na pregledu
   *  od {date}" and offers the seller no action. */
  suspended_at?: string | null;
  suspension_reason?: string | null;
  /** Whole days left on the listing's own duration, rounded up; null for an
   *  unlimited listing. The server computes it — see `state`. */
  days_left?: number | null;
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

/** Why somebody reported a listing: the four values the database accepts. The
 *  wire value stays English; the label is translated in @emptio/i18n. */
export type ReportReason = "fraud" | "counterfeit" | "prohibited" | "other";

/** One report on a listing. `note` is the reporter's own words, empty when they
 *  wrote nothing; `report_count` is the listing's total after this report, which
 *  is the number a moderator sorts by. */
export interface ListingReport {
  id: string;
  listing_id: string;
  reporter_id: string;
  reason: ReportReason;
  note: string;
  report_count: number;
  created_at: string;
}

/** What a listing is, as the SERVER derives it per read.
 *
 *  Six of these are stored states; `reserved` is the seventh and the only
 *  derived-only one — an accepted hold is a DEADLINE (`reserved_until`), not a
 *  status, so it ends by itself the second it passes, with no job involved. The
 *  pair a reader must not confuse stays the same: `paused` is the seller's
 *  holiday (it comes back by itself), `suspended` is a moderator's review (it
 *  comes back only when somebody decides). */
export type ListingState =
  | "active" | "sold" | "expired" | "paused" | "suspended" | "removed" | "reserved";

/** The STORED status: everything above except the derived `reserved`, plus the
 *  retired `archived` symbol that only an old cached payload can carry. */
export type ListingStatus =
  | "active" | "sold" | "expired" | "paused" | "suspended" | "removed" | "archived";

/** One hold length a buyer may ask for (GET /api/v1/listings/reservation-options).
 *  `price_cents` is 0 while every hold is free; the day picker renders
 *  "Besplatno" from it rather than hard-coding a tier list of its own. */
export interface ReservationOption {
  days: number;
  price_cents: number;
}

/** Where a reservation is in its life. `requested` and `active` are the two
 *  live ones; the rest are terminal. */
export type ReservationStatus = "requested" | "active" | "declined" | "cancelled" | "ended";

/** One reservation row.
 *
 *  The two ids ARE here, and the rule that matters is about ROUTES rather than
 *  about fields: this shape reaches the seller (they must know who is asking
 *  before they can decide), the buyer's own row, and nobody else. The public
 *  read of a hold is ListingReservationState, which carries no ids at all — and
 *  the seller's inbox answers a stranger with a 404. */
export interface Reservation {
  id: string;
  listing_id: string;
  seller_id: string;
  buyer_id: string;
  days: number;
  status: ReservationStatus;
  /** Why a terminal row ended ("expired", "declined", "withdrawn", …). */
  reason?: string;
  source: "request" | "instant";
  price_cents: number;
  requested_at: string;
  decided_at?: string | null;
  /** NULL until the seller accepts: the clock starts at the acceptance. */
  ends_at?: string | null;
}

/** The caller's own outstanding ask, as the listing page needs it — their
 *  request and nothing about anybody else's. */
export interface ReservationRequest {
  id: string;
  status: ReservationStatus;
  days: number;
  ends_at?: string | null;
}

/** What GET /api/v1/listings/{id}/reservation answers: the listing's hold, as
 *  the CALLER sees it. `mine` is the one buyer who may still write. */
export interface ListingReservationState {
  state: ListingState;
  reserved_until?: string | null;
  mine: boolean;
  my_request?: ReservationRequest | null;
}

/** The seller's inbox for one listing: the hold that is running, and the asks
 *  waiting for an answer. */
export interface ReservationInbox {
  active?: Reservation | null;
  requests: Reservation[];
}

/** One row of the saved page: the ordinary listing payload plus when it was
 *  saved — which is the page's order. */
export interface SavedListing extends Listing {
  saved_at: string;
}

/** One page of saved listings. `next_cursor` is opaque: echo it back. */
export interface SavedPage {
  items: SavedListing[];
  next_cursor?: string;
}

/** One filled heart: which listing, and what state it is in (a saved listing
 *  does not stop being saved when it sells — it greys out instead). */
export interface SavedID {
  id: string;
  state: ListingState;
}

/** How many people saved one listing: the number beside the heart.
 *
 *  PUBLIC, unlike SavedID above — who saved a listing is nobody's business, how
 *  many people did is the listing's own standing, and it is the same number for
 *  every reader (which is why the route it comes from carries no token). */
export interface SaveCount {
  id: string;
  saves: number;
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
  /** Duration tier (30 | 60 | 90, 0 = unlimited). Absent means the server's
   *  default of 30 days; an explicit 0 is a real choice, not a missing key. */
  duration_days?: number;
}

/** The only fields a published listing still accepts (PATCH
 *  /api/v1/listings/{id}). Changing anything else — the title, the category,
 *  the photos — is bait-and-switch on somebody who already viewed the ad, so
 *  the server answers 409; re-sending an identical value is a no-op. */
export interface ListingEdit {
  price_cents?: number;
  description?: string;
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
  /** The buyer the seller named when marking it sold (absent = "somebody
   *  else"). Naming is a claim, not proof: only `sale_confirmed_at` — set by
   *  that buyer's own confirmation — counts towards the seller's record. */
  sold_to_user_id?: string | null;
  sale_confirmed_at?: string | null;
  participants?: string[];
  created_at?: string;
  /** The newest message, as the list read returns it — the row's preview. */
  last_message?: Message;
  /** When the thread last MOVED: its newest message, or its creation when
   *  nobody has written yet. This is what the list is ordered by (newest
   *  activity first) and therefore half of the keyset cursor: page two is asked
   *  for "before this activity time", not "before this creation time". */
  last_message_at?: string;
  /** Messages in this conversation the CALLER has not read: the other person's,
   *  newer than the caller's read marker. Comes with the list read. */
  unread_count?: number;
}

/** The answer GET /api/v1/conversations/unread gives the nav badge. */
export interface UnreadTotal {
  total: number;
  by_conversation: Record<string, number>;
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
  /** `sale_confirmation` marks the message a seller sends when they mark a
   *  listing sold and name the buyer: the chat renders a "confirm this sale"
   *  button on it, and only that buyer may press it. */
  kind?: "text" | "sale_confirmation";
  /** The listing a `sale_confirmation` message is about. */
  listing_id?: string;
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

/** Notification kinds a person can switch. "auth" is transactional — a
 *  verification link has no switch, because it is the only way to confirm an
 *  address or set a password. */
export type NotificationKind = "search_alert" | "reservation" | "saved_listing" | "marketing";
export type NotificationChannel = "email" | "push" | "sms";

/** One switch. Absent means enabled. */
export interface NotificationPref {
  kind: NotificationKind | string;
  channel: NotificationChannel | string;
  enabled: boolean;
}

/** The live category suggestion the sell wizard asks for once a photo exists.
 *  `source` is the honest part: "vision" means a model looked at the
 *  photograph, "heuristic" means it was a keyword match on the title. */
export interface CategorySuggestion {
  /** The photo the suggestion is about — what an acceptance refers to. */
  id?: string;
  suggested_category: string;
  confidence: number;
  source: "heuristic" | "vision" | string;
  model?: string;
  alternatives?: { id: string; score: number }[];
  /** Where the category sits in the taxonomy ("Sport, hobi … > Bicikli"). */
  path?: string;
}

/** The filter set a saved search ("remind me") keeps — exactly the /search
 *  params, in the API's units (money in EUR), so saving a search is saving the
 *  URL somebody was looking at. */
export interface SearchFilters {
  location_id?: string;
  location_ids?: string[];
  category_id?: string;
  category_ids?: string[];
  condition?: string;
  price_min?: number;
  price_max?: number;
  lat?: number;
  lon?: number;
  radius_km?: number;
  /** Category attribute filters: attr_<key>_eq / _min / _max in the URL, split
   *  into these three maps on the way to the server. */
  attr_min?: Record<string, number>;
  attr_max?: Record<string, number>;
  attr_eq?: Record<string, string>;
}

/** One "remind me" row. `alerts_paused` is "stop the letters but keep the
 *  search"; deleting is the other thing a person can mean. */
export interface SavedSearch {
  id: string;
  name: string;
  q: string;
  filters: SearchFilters;
  alerts_paused: boolean;
  last_checked_at: string;
  alerts_today: number;
  created_at: string;
}

/** One entry of the search box's memory. `label` is generated from the filters
 *  by the same code that names a saved search. */
export interface RecentSearch {
  q: string;
  filters: SearchFilters;
  label: string;
  at: string;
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
