import type {
  AttributeField, AuthUser, Category, ChatAttachment, Conversation, Listing,
  ListingWrite, LocationNode, MediaAsset, Message, RecommendationPage,
  RecommendationQuery, SearchQuery, Street, Tokens, VehicleEngine,
  VehicleManufacturer, VehicleModel,
} from "./types";

export interface GatewayOptions {
  baseUrl: string;
  /** Returns the current access token, when signed in. */
  accessToken?: () => string | null | Promise<string | null>;
  refresh?: () => Promise<Tokens | null>;
  fetchImpl?: typeof fetch;
}

type Query = Record<string, string | number | boolean | undefined>;

/** Non-OK gateway response; carries the HTTP status for status-based handling. */
export class ApiError extends Error {
  constructor(message: string, readonly status?: number) {
    super(message);
    this.name = "ApiError";
  }
}

export class GatewayClient {
  private readonly base: string;
  private readonly impl: typeof fetch;

  constructor(private readonly opts: GatewayOptions) {
    this.base = opts.baseUrl.replace(/\/$/, "");
    // bind: a bare browser `fetch` called as a method throws Illegal invocation.
    this.impl = opts.fetchImpl ?? fetch.bind(globalThis);
  }

  wsUrl(token: string): string {
    return this.base.replace(/^http/, "ws") + "/api/v1/ws?token=" + encodeURIComponent(token);
  }

  private async request<T>(path: string, init?: RequestInit & { retry?: boolean }): Promise<T> {
    const headers = new Headers(init?.headers);
    const token = await this.opts.accessToken?.();
    if (token) headers.set("Authorization", "Bearer " + token);
    if (init?.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");

    const res = await this.impl(this.base + path, { ...init, headers });
    if (res.status === 401 && init?.retry !== false && (await this.opts.refresh?.())) {
      return this.request<T>(path, { ...init, retry: false });
    }
    if (!res.ok) {
      const body = await res.text().catch(() => "");
      throw new ApiError("gateway " + res.status + " on " + path + (body ? ": " + body.slice(0, 200) : ""), res.status);
    }
    if (res.status === 204) return undefined as T;
    const ct = res.headers.get("content-type") ?? "";
    return ct.includes("json") ? ((await res.json()) as T) : ((await res.text()) as unknown as T);
  }

  // Interfaces (SearchQuery etc.) carry no implicit index signature, so the
  // query builder takes a plain object and stringifies what it finds.
  private static qs(q?: object): string {
    if (!q) return "";
    const usp = new URLSearchParams();
    for (const [k, v] of Object.entries(q)) {
      if (v !== undefined && v !== null && v !== "") usp.set(k, String(v));
    }
    const s = usp.toString();
    return s ? "?" + s : "";
  }

  // ── auth ── auth-service: internal/handler/http.go
  register(body: { email: string; password: string; name: string; account_type: "person" | "business" }) {
    return this.request<{ user: AuthUser; tokens: Tokens }>("/api/v1/auth/register", { method: "POST", body: JSON.stringify(body) });
  }
  login(email: string, password: string) {
    return this.request<{ user: AuthUser; tokens: Tokens }>("/api/v1/auth/login", { method: "POST", body: JSON.stringify({ email, password }) });
  }
  refresh(refreshToken: string) {
    return this.request<Tokens>("/api/v1/auth/refresh", { method: "POST", body: JSON.stringify({ refresh_token: refreshToken }) });
  }
  me() {
    return this.request<AuthUser>("/api/v1/auth/me");
  }

  // ── catalog / taxonomy ── (gateway wraps collections in named envelopes)
  categories() {
    return this.request<{ categories: Category[] }>("/api/v1/categories").then((r) => r.categories);
  }
  categoryAttributes(categoryId: string) {
    return this.request<{ attributes: AttributeField[] }>("/api/v1/categories/" + categoryId + "/attributes").then((r) => r.attributes);
  }
  locations(parentId?: string) {
    return parentId
      ? this.request<{ neighbourhoods: LocationNode[] }>("/api/v1/locations/" + parentId + "/children").then((r) => r.neighbourhoods)
      : this.request<{ cities: LocationNode[] }>("/api/v1/locations").then((r) => r.cities);
  }
  counties() {
    return this.request<{ counties: LocationNode[] }>("/api/v1/locations/counties").then((r) => r.counties);
  }

  // ── vehicle catalog ── listings (public; used by the sell-page cascade)
  categoryManufacturers(categoryId: string) {
    return this.request<{ manufacturers: VehicleManufacturer[] }>("/api/v1/categories/" + categoryId + "/manufacturers").then((r) => r.manufacturers);
  }
  // Models are scoped to the category: a manufacturer can span several
  // categories (Apple → phones + laptops).
  manufacturerModels(categoryId: string, manufacturerId: number | string) {
    return this.request<{ models: VehicleModel[] }>("/api/v1/categories/" + categoryId + "/manufacturers/" + manufacturerId + "/models").then((r) => r.models);
  }
  modelEngines(modelId: number | string) {
    return this.request<{ engines: VehicleEngine[] }>("/api/v1/models/" + modelId + "/engines").then((r) => r.engines);
  }

  // ── listings ──
  listing(id: string) {
    return this.request<Listing>("/api/v1/listings/" + id);
  }  createListing(body: ListingWrite) {
    return this.request<Listing>("/api/v1/listings", { method: "POST", body: JSON.stringify(body) });
  }

  /** Street suggestions for the sell page's autocomplete, scoped to a location
   *  (a city, or a neighbourhood that resolves to its city). Passing fewer than
   *  two characters returns an empty list rather than every street in the city. */
  streets(locationId: string, q: string, limit = 8) {
    return this.request<{ streets: Street[] }>(
      `/api/v1/locations/${encodeURIComponent(locationId)}/streets` + GatewayClient.qs({ q, limit }),
    ).then((r) => r.streets ?? []);
  }

  // ── discovery ── search-service (params verified against the Go handlers)
  // The gateway responds {"total","hits"}; expose it as {items,total} so both
  // apps can render listings uniformly.
  search(q?: SearchQuery) {
    return this.request<{ total: number; hits: Listing[] }>("/api/v1/search" + GatewayClient.qs(q))
      .then((r) => ({ items: r.hits, total: r.total }));
  }
  recommendations(q?: RecommendationQuery) {
    return this.request<RecommendationPage>("/api/v1/recommendations" + GatewayClient.qs(q));
  }
  viewed() {
    // Backend returns {"views": [listing ids]} — no listing bodies.
    return this.request<{ views: string[] }>("/api/v1/me/viewed").then((r) => r.views);
  }
  // Records a view of a listing (JWT). The backend counts each person at
  // most once, so repeat calls by the same user are safe no-ops.
  view(listingId: string) {
    return this.request<void>("/api/v1/listings/" + listingId + "/view", { method: "POST" });
  }
  // The caller's own listings (every status, newest first) with their
  // unique-view counters — the account-page "Moji oglasi" read (owner-only).
  myListings() {
    return this.request<Listing[]>("/api/v1/me/listings");
  }

  // ── media ── media-service (multipart; returns asset with webp variants)
  async uploadMedia(file: File | Blob, name = "upload"): Promise<MediaAsset> {
    const fd = new FormData();
    fd.append("file", file, name);
    const token = await this.opts.accessToken?.();
    const headers = new Headers();
    if (token) headers.set("Authorization", "Bearer " + token);
    const res = await this.impl(this.base + "/api/v1/media", { method: "POST", body: fd, headers });
    if (!res.ok) throw new ApiError("media upload failed: " + res.status, res.status);
    // media-service responds {media:{id,status,…}, urls:{thumb,web,hd}}.
    // Normalize to the client MediaAsset shape and expose the gateway-served
    // public URL listings accept in image_urls.
    const body = (await res.json()) as { media?: Partial<MediaAsset>; urls?: MediaAsset["urls"] } & Partial<MediaAsset>;
    const id = body.media?.id ?? body.id ?? "";
    const urls = body.urls ?? body.variants;
    return {
      id,
      status: body.media?.status ?? body.status ?? "processed",
      url: this.base + "/api/v1/media/" + id,
      urls,
    } as MediaAsset;
  }

  // ── messaging ── messaging-service (+ WS)
  conversations() {
    return this.request<Conversation[]>("/api/v1/conversations");
  }
  createConversation(body: { listing_id: string; seller_id: string }) {
    return this.request<Conversation>("/api/v1/conversations", { method: "POST", body: JSON.stringify(body) });
  }
  messages(conversationId: string, q?: Query) {
    // The service answers JSON null for an empty thread — normalize to [].
    return this.request<Message[] | null>("/api/v1/conversations/" + conversationId + "/messages" + GatewayClient.qs(q))
      .then((m) => m ?? []);
  }
  sendMessage(conversationId: string, text: string, attachmentId?: string) {
    // The service reads `text` (inboundFrame/HTTP contract), not `body`.
    return this.request<Message>("/api/v1/conversations/" + conversationId + "/messages", {
      method: "POST",
      body: JSON.stringify(attachmentId ? { text, attachment_id: attachmentId } : { text }),
    });
  }

  // ── chat attachments ── multipart upload + on-demand presigned URLs
  async uploadAttachment(conversationId: string, file: File | Blob, name = "photo"): Promise<ChatAttachment> {
    const fd = new FormData();
    fd.append("file", file, name);
    const token = await this.opts.accessToken?.();
    const headers = new Headers();
    if (token) headers.set("Authorization", "Bearer " + token);
    const res = await this.impl(this.base + "/api/v1/conversations/" + conversationId + "/attachments", {
      method: "POST", body: fd, headers,
    });
    if (!res.ok) throw new ApiError("attachment upload failed: " + res.status, res.status);
    return (await res.json()) as ChatAttachment;
  }
  // Raw bytes through the gateway: browsers cannot send JWT headers to the
  // presigned MinIO URL, so the chat UI fetches the object via /raw and uses
  // a blob URL in <img>.
  async attachmentBytes(conversationId: string, attachmentId: string, size = "thumb"): Promise<Blob> {
    const token = await this.opts.accessToken?.();
    const headers = new Headers();
    if (token) headers.set("Authorization", "Bearer " + token);
    const res = await this.impl(this.base + "/api/v1/conversations/" + conversationId + "/attachments/" + attachmentId + "/" + size + "/raw", { headers });
    if (!res.ok) throw new ApiError("attachment bytes: " + res.status, res.status);
    return res.blob();
  }
}

export function price(cents?: number, currency = "$", postfix = false): string {
  if (cents == null) return "na upit";
  const v = (cents / 100).toLocaleString("en-US");
  return postfix ? v + " " + currency : currency + v;
}
