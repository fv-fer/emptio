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

export type ListingStatus = "pending" | "active" | "sold" | "removed";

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
}

export interface LocationNode {
  id: string;
  name: string;
  parent_id: string | null;
  lat?: number;
  lon?: number;
}

export interface MediaAsset {
  id: string;
  status: string;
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
  seller_id?: string;
  status?: ListingStatus;
  attributes?: Record<string, string>;
  image_urls?: string[];
  lat?: number;
  lon?: number;
  created_at?: string;
  updated_at?: string;
}

export interface RecommendationPage {
  items: Listing[];
  next_cursor: string;
  pool: string;
}

export interface SearchPage {
  items: Listing[];
  total: number;
}

export interface Conversation {
  id: string;
  listing_id?: string;
  buyer_id?: string;
  seller_id?: string;
  participants?: string[];
  last_message_at?: string;
}

export interface Message {
  id: string;
  conversation_id: string;
  sender_id: string;
  /** The service names the payload field `text` (HTTP + WS frames). */
  text: string;
  body?: string; // legacy alias, kept for older cached shapes
  created_at: string;
}

export interface TrustSuggestion {
  category_id?: string;
  reason?: string;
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
}

export interface RecommendationQuery {
  cursor?: string;
  /** handler caps this at 50 */
  limit?: number;
}
