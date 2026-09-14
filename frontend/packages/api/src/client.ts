import type {
  AttributeField, AuthUser, Category, ChatAttachment, ConfirmedSale,
  Conversation, DurationOption, Listing, ListingEdit, ListingReport,
  ListingState, ListingWrite, LocationNode, MediaAsset, Message, ReportReason,
  RecommendationPage, RecommendationQuery, RemovalQuota, SearchQuery,
  SellerProfile, Street, Tokens, UnreadTotal, VehicleEngine, VehicleManufacturer,
  VehicleModel,
} from "./types";

export interface GatewayOptions {
  baseUrl: string;
  /** Returns the current access token, when signed in. */
  accessToken?: () => string | null | Promise<string | null>;
  refresh?: () => Promise<Tokens | null>;
  fetchImpl?: typeof fetch;
}

type Query = Record<string, string | number | boolean | undefined>;

/** Non-OK gateway response; carries the HTTP status for status-based handling,
 *  plus the server's own sentence when it sent one. Some conflicts have to
 *  explain themselves to the person reading the screen (an edit that touches a
 *  field a published listing no longer accepts), and that sentence is written
 *  by the service, in Croatian, precisely so the UI can show it verbatim. */
export class ApiError extends Error {
  constructor(message: string, readonly status?: number, readonly serverMessage?: string) {
    super(message);
    this.name = "ApiError";
  }
}

/** Pull `{"code","message"}` out of an error body; undefined when the body is
 *  not the service error contract (a proxy error page, an empty 502, …). */
function serverMessageOf(raw: string): string | undefined {
  if (!raw) return undefined;
  try {
    const parsed = JSON.parse(raw) as { message?: unknown };
    return typeof parsed.message === "string" && parsed.message ? parsed.message : undefined;
  } catch {
    return undefined;
  }
}

/** How many times a refused read is repeated, and how long it waits in between.
 *  The waits grow, and the gateway's own `Retry-After` wins when it sent one;
 *  the total is capped at a few seconds, because a page that waits a minute for
 *  a request it can live without has stopped being a page. */
const RATE_LIMIT_ATTEMPTS = 4;
const RATE_LIMIT_BACKOFF_MS = [400, 900, 1800, 2600];

function retryAfterMs(res: Response, attempt: number): number {
  const header = Number(res.headers.get("retry-after"));
  if (Number.isFinite(header) && header > 0) return Math.min(header * 1000, 3000);
  return RATE_LIMIT_BACKOFF_MS[attempt] ?? RATE_LIMIT_BACKOFF_MS[RATE_LIMIT_BACKOFF_MS.length - 1];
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

  private async request<T>(path: string, init?: RequestInit & { retry?: boolean; rateLimitAttempt?: number }): Promise<T> {
    const headers = new Headers(init?.headers);
    const token = await this.opts.accessToken?.();
    if (token) headers.set("Authorization", "Bearer " + token);
    if (init?.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");
    const method = (init?.method ?? "GET").toUpperCase();

    const res = await this.impl(this.base + path, { ...init, headers });
    if (res.status === 401 && init?.retry !== false && (await this.opts.refresh?.())) {
      return this.request<T>(path, { ...init, retry: false });
    }
    // 429 is the gateway's per-IP limiter, and a page load IS a burst of reads
    // from one address — the badge, the thread, the ad it is about, the seller's
    // card — so one of them can be refused while its neighbours go through. A
    // refusal is not an answer: nothing was handled, and dropping it is what
    // leaves a chat showing a hash instead of a name, or a list that is suddenly
    // empty. GET is safe to repeat; a write is not, and is not repeated here even
    // though the gateway refuses before forwarding — that reasoning belongs to
    // the gateway, not to this client.
    const attempt = init?.rateLimitAttempt ?? 0;
    if (res.status === 429 && attempt < RATE_LIMIT_ATTEMPTS && (method === "GET" || method === "HEAD")) {
      await new Promise((r) => setTimeout(r, retryAfterMs(res, attempt)));
      return this.request<T>(path, { ...init, rateLimitAttempt: attempt + 1 });
    }
    if (!res.ok) {
      const body = await res.text().catch(() => "");
      throw new ApiError(
        "gateway " + res.status + " on " + path + (body ? ": " + body.slice(0, 200) : ""),
        res.status,
        serverMessageOf(body),
      );
    }
    if (res.status === 204) return undefined as T;
    const ct = res.headers.get("content-type") ?? "";
    // Read first, parse second — because a 2xx may legitimately have NO body.
    // forgot-password answers 202 with nothing to say, and both the gateway and
    // the service stamp Content-Type: application/json on it anyway, so
    // `res.json()` on that emptiness throws "Unexpected end of JSON input" and
    // the caller reports a failed request for one that succeeded. That is
    // exactly how "send a reset link" came to look broken while the letter was
    // already in the mail.
    const raw = await res.text();
    if (raw === "") return undefined as T;
    return (ct.includes("json") ? JSON.parse(raw) : raw) as T;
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

  /** Settings: display name, phone and the "show my number" switch. Omitted
   *  keys are left alone (the service decodes pointers), and an empty phone
   *  string clears the number. */
  updateMe(body: { name?: string; phone?: string; show_phone?: boolean }) {
    return this.request<AuthUser>("/api/v1/auth/me", { method: "PATCH", body: JSON.stringify(body) });
  }

  /** Sets a password. `current_password` is required only when one already
   *  exists — a Google/Facebook-only account sets its FIRST password here. */
  changePassword(body: { current_password?: string; new_password: string }) {
    return this.request<void>("/api/v1/auth/password", { method: "POST", body: JSON.stringify(body) });
  }

  /** Connects a provider to THIS account. The provider access token comes from
   *  the provider's own SDK (see lib/providers.ts); the service verifies it and
   *  refuses with 409 when that identity already belongs to somebody else —
   *  explicit linking never merges two accounts. */
  linkProvider(provider: "google" | "facebook", accessToken: string) {
    return this.request<AuthUser>("/api/v1/auth/providers/" + provider + "/link", {
      method: "POST",
      body: JSON.stringify({ access_token: accessToken }),
    });
  }

  /** Disconnects a provider. The service refuses with 409 when it is the last
   *  way in (no password, no other provider) — otherwise one misclick locks
   *  the owner out of their own account. */
  unlinkProvider(provider: "google" | "facebook") {
    return this.request<AuthUser>("/api/v1/auth/providers/" + provider, { method: "DELETE" });
  }

  /** Signs in with a provider access token ("Continue with Google"). The
   *  provider travels in the body — the route is POST /api/v1/auth/oauth. */
  oauthLogin(provider: "google" | "facebook", accessToken: string) {
    return this.request<{ user: AuthUser; tokens: Tokens }>("/api/v1/auth/oauth", {
      method: "POST",
      body: JSON.stringify({ provider, access_token: accessToken }),
    });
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
  // Each row carries its derived `state`, its deadlines and `days_left`.
  myListings() {
    return this.request<Listing[]>("/api/v1/me/listings");
  }

  /** The duration tiers the server accepts. The sell page renders these
   *  instead of hard-coding its own list, so the two cannot drift. */
  durations() {
    return this.request<{ durations: DurationOption[] }>("/api/v1/listings/durations")
      .then((r) => r.durations ?? []);
  }

  /** The only edit a published listing accepts: price and description. The
   *  server answers 409 with a Croatian sentence for anything else, which the
   *  dialog shows verbatim — see `editListing`'s caller. */
  editListing(id: string, edit: ListingEdit) {
    return this.request<Listing>("/api/v1/listings/" + id, {
      method: "PATCH",
      body: JSON.stringify(edit),
    });
  }

  /** A seller's own state change. `sold`, `removed` and a resume
   *  (`status: "active"`) take no extra argument; `paused` requires `days`
   *  (1, 3 or 7). `expired` and `suspended` are rejected by the server for
   *  everyone: a deadline expires a listing, and suspension is a moderator's
   *  decision on an admin-only route. */
  setListingStatus(id: string, status: ListingState, days?: number) {
    return this.request<Listing>("/api/v1/listings/" + id + "/status", {
      method: "PATCH",
      body: JSON.stringify(days == null ? { status } : { status, days }),
    });
  }

  /** Marks a listing sold. `buyerId` names the person who bought it (picked
   *  from the people who messaged the seller); omitting it means "sold to
   *  somebody else", which is a first-class answer, not a lesser one.
   *
   *  Naming somebody is a claim: only that buyer can CONFIRM the sale, and only
   *  confirmations count towards the seller's verified-sale total. */
  saleListing(id: string, buyerId?: string) {
    return this.request<Listing>("/api/v1/listings/" + id + "/sale", {
      method: "POST",
      body: JSON.stringify(buyerId ? { buyer_id: buyerId } : {}),
    });
  }

  /** The named buyer confirms the transaction (from the chat). Only ever
   *  accepted from them — anybody else gets 403 — and only once. */
  confirmSale(id: string) {
    return this.request<Listing>("/api/v1/listings/" + id + "/confirm-sale", { method: "POST" });
  }

  /** The caller's confirmed sales newer than `since` — the read behind the
   *  confetti: the seller waits on their account page, the buyer confirms, and
   *  the next poll brings the news. */
  mySales(since?: string) {
    return this.request<{ sales: ConfirmedSale[] }>(
      "/api/v1/me/sales" + GatewayClient.qs({ since }),
    ).then((r) => r.sales ?? []);
  }

  /** Take-downs left this month (5 per 30 days). Shown beside the remove
   *  button so the limit is visible instead of a surprise 409. */
  removalQuota() {
    return this.request<RemovalQuota>("/api/v1/me/removal-quota");
  }

  /** "Objavi ponovno": republish an EXPIRED listing with a fresh duration
   *  (its own tier when omitted). `removed` is final — the server answers 409,
   *  and the UI does not offer the button. */
  renewListing(id: string, durationDays?: number) {
    return this.request<Listing>("/api/v1/listings/" + id + "/renew", {
      method: "POST",
      body: JSON.stringify(durationDays == null ? {} : { duration_days: durationDays }),
    });
  }

  /** A seller's ADVERTISED listings — the read behind /seller/{id}. It is the
   *  ordinary public browse narrowed to one person, so the same visibility rule
   *  applies: an expired, paused or removed ad of theirs is not here either. */
  sellerListings(sellerId: string, limit = 48) {
    return this.request<Listing[]>(
      "/api/v1/listings" + GatewayClient.qs({ seller_id: sellerId, limit }),
    );
  }

  /** The public seller card: what the listing page shows about the person, and
   *  what /seller/{id} renders as its header. Deliberately needs no session —
   *  a stranger must be able to call about the ad — and the phone is absent
   *  unless the seller publishes it. The e-mail is never part of this payload. */
  sellerProfile(id: string) {
    return this.request<SellerProfile>("/api/v1/sellers/" + encodeURIComponent(id));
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
  /** One page of conversations, newest first. `before` is the keyset cursor from
   *  the previous page (a conversation's created_at + id), so paging to the tenth
   *  page costs what the first costs. */
  conversations(before?: { createdAt: string; id: string }, limit = 50) {
    const params = new URLSearchParams({ limit: String(limit) });
    if (before) {
      params.set("before_created_at", before.createdAt);
      params.set("before_id", before.id);
    }
    return this.request<Conversation[]>("/api/v1/conversations?" + params.toString());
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

  /** The message a seller sends when they name the buyer: it carries the
   *  listing id and the `sale_confirmation` kind, which is what makes the chat
   *  draw the confirm button for that buyer instead of plain text. */
  sendSaleConfirmation(conversationId: string, listingId: string, text: string) {
    return this.request<Message>("/api/v1/conversations/" + conversationId + "/messages", {
      method: "POST",
      body: JSON.stringify({ text, kind: "sale_confirmation", listing_id: listingId }),
    });
  }

  /** How many messages are waiting, in total and per conversation — what the
   *  nav badge polls. Cheap on the server (one indexed query). */
  unreadCounts() {
    return this.request<UnreadTotal>("/api/v1/conversations/unread");
  }

  /** "I have read this thread." Idempotent, and monotonic on the server: a
   *  duplicate or late call can never un-read a message. */
  markConversationRead(conversationId: string) {
    return this.request<{ unread_count: number }>(
      "/api/v1/conversations/" + conversationId + "/read", { method: "POST", body: "{}" });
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

  // ── e-mail you can trust ── verification, resets, changing the address

  /** Spend the link that was mailed to the address. Public: the token in the
   *  letter is the credential, and the reader may well be signed out. */
  verifyEmail(token: string) {
    return this.request<AuthUser>("/api/v1/auth/verify-email", {
      method: "POST", body: JSON.stringify({ token }),
    });
  }

  /** Ask for another verification link. Authenticated, because the address being
   *  mailed is the caller's own; answers 202 whether or not a letter went out. */
  resendVerification() {
    return this.request<void>("/api/v1/auth/verify-email/resend", { method: "POST", body: "{}" });
  }

  /** "I forgot my password." ALWAYS answers 202, whether or not the address has
   *  an account — the whole point is that an outsider cannot tell. */
  forgotPassword(email: string) {
    return this.request<void>("/api/v1/auth/password/forgot", {
      method: "POST", body: JSON.stringify({ email }),
    });
  }

  /** Set a new password from the mailed link. Does not sign the person in: they
   *  sign in with the new password, which is how they get a token that carries
   *  the new token version. */
  resetPassword(token: string, password: string) {
    return this.request<{ ok: boolean }>("/api/v1/auth/password/reset", {
      method: "POST", body: JSON.stringify({ token, password }),
    });
  }

  /** Ask to move the account to a new address. The request requires the current
   *  password when there is one, and NOTHING changes until the link mailed to
   *  the new address is opened. */
  requestEmailChange(newEmail: string, password: string) {
    return this.request<AuthUser>("/api/v1/auth/email", {
      method: "PATCH", body: JSON.stringify({ new_email: newEmail, password }),
    });
  }

  /** Spend the link mailed to the new address. */
  confirmEmailChange(token: string) {
    return this.request<AuthUser>("/api/v1/auth/email/confirm", {
      method: "POST", body: JSON.stringify({ token }),
    });
  }

  /** Report a listing. `note` is optional; the four reasons are the values the
   *  service accepts. A second report for the same listing answers 409, and
   *  reporting your own listing is refused — both are the service's sentences,
   *  which the dialog shows as they arrive. */
  reportListing(id: string, reason: ReportReason, note?: string) {
    return this.request<ListingReport>("/api/v1/listings/" + id + "/reports", {
      method: "POST",
      body: JSON.stringify(note ? { reason, note } : { reason }),
    });
  }

  /** Has the signed-in caller already reported this listing? One boolean, read
   *  by the page to show "Prijavljeno" instead of a button whose only answer
   *  would be 409. Its own route on purpose: the listing read is a server-side
   *  call with no viewer token. */
  myReport(id: string) {
    return this.request<{ reported: boolean }>("/api/v1/listings/" + id + "/report");
  }

  /** A listing's reports, newest first — a MODERATOR's read (the gateway gates
   *  it to admins). The rows quote the people who filed them. */
  listingReports(id: string) {
    return this.request<ListingReport[]>("/api/v1/listings/" + id + "/reports");
  }
}

export function price(cents?: number, currency = "$", postfix = false): string {
  if (cents == null) return "na upit";
  const v = (cents / 100).toLocaleString("en-US");
  return postfix ? v + " " + currency : currency + v;
}
