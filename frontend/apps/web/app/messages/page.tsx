"use client";

import { Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { useSearchParams } from "next/navigation";
import { ApiError } from "@emptio/api";
import type { ChatAttachment, Conversation, Listing, Message } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { currentUserId, getTokens } from "@/lib/auth";
import { announceRead } from "@/components/unread-badge";
import {
  CONVERSATION, LISTING_CHAT, MSG_ALL_CHATS, MSG_ATTACH_ARIA, MSG_BACK_ARIA,
  MSG_HEADING, MSG_RETRY, MSG_SEND_ARIA, MSG_SEND_FAILED, MSG_TODAY,
  MSG_TYPICALLY_REPLIES, MSG_WS_LIVE, MSG_YESTERDAY, NO_CONVERSATIONS_YET,
  LOAD_MORE, PICK_CONVERSATION_HINT, SALE_CONFIRMED, SALE_CONFIRMED_HINT,
  SALE_CONFIRM_BUTTON, SOMETHING_WENT_WRONG, WRITE_MESSAGE_PLACEHOLDER,
  formatDate, formatTime, unreadLabel,
} from "@emptio/i18n";

/** The buyer's side of a sale: a button on the message that asked them to
 *  confirm. Pressing it tells the LISTINGS service (the chat is only the place
 *  the question was asked); that service knows whether this person really is the
 *  named buyer, and only a confirmation from them counts towards the seller's
 *  record.
 *
 *  The seller's screen celebrates a confirmation when it ARRIVES — they are
 *  usually somewhere else, so theirs is the poll in SaleCelebration — while the
 *  buyer's celebrates it the second they press the button, because they are
 *  looking right at it. Both ends pop the same paper. */
/** ChatReservation sits under the thread's name; imported here rather than
 *  inlined because it carries the whole reservation flow (see the component). */
import { ChatReservation } from "@/components/chat-reservation";
import { Confetti } from "@/components/sale-celebration";

/** How long the paper stays in the tree. The animation is 2.5s, and the extra
 *  second and a half is for the pieces that start late. Taking it OUT matters:
 *  a receipt that kept its confetti mounted would replay it every time the
 *  reader switched threads and came back. */
const CELEBRATION_MS = 4000;

function SaleConfirmation({ listingId, mine }: { listingId: string; mine: boolean }) {
  const [state, setState] = useState<"idle" | "busy" | "done" | "error">("idle");
  const [celebrate, setCelebrate] = useState(false);

  useEffect(() => {
    if (!celebrate) return;
    const id = window.setTimeout(() => setCelebrate(false), CELEBRATION_MS);
    return () => window.clearTimeout(id);
  }, [celebrate]);

  async function confirm() {
    setState("busy");
    try {
      await gwClient().confirmSale(listingId);
      setState("done");
      // An event, not a state: the celebration is for the person who just did
      // the thing, once — never for a reload.
      setCelebrate(true);
    } catch {
      // Already confirmed (a second click, or another tab) lands here too, and
      // saying so is better than an error the buyer cannot act on.
      setState("error");
    }
  }

  if (mine) return null;

  if (state === "done") {
    return (
      <>
        {celebrate ? <Confetti /> : null}
        <span className="sale-confirmed">
          <strong>{SALE_CONFIRMED}</strong>
          <span className="meta">{SALE_CONFIRMED_HINT}</span>
        </span>
      </>
    );
  }
  return (
    <span className="sale-confirm-row">
      <button type="button" className="btn btn-xs btn-primary" disabled={state === "busy"} onClick={() => void confirm()}>
        {state === "busy" ? "…" : SALE_CONFIRM_BUTTON}
      </button>
      {state === "error" ? <span className="meta">{SALE_CONFIRMED}</span> : null}
    </span>
  );
}

/** One page of the chat list. The server caps a request at 200 and falls back to
 *  its own default of 50 for anything unreasonable, so this asks for exactly a
 *  page and treats a SHORT answer as the end of the list. */
const CONVERSATION_PAGE = 50;

export default function MessagesPage() {
  return <Suspense><MessagesInner /></Suspense>;
}

// Local thread state: a message is appended instantly (optimistic), then the
// REST response (or the WS echo) replaces the placeholder; a failure flips it
// to "failed" with a retry button.
interface LocalMsg extends Message {
  localId?: string;
  status?: "sending" | "sent" | "failed";
  file?: File;      // kept for retry re-upload
  preview?: string; // object URL while the photo is pending
  attId?: string;   // uploaded attachment id (survives a failed send)
}

/** The OTHER participant in a conversation: the seller when I am the buyer, the
 *  buyer when I am the seller. The server sends both ids (plus a participants
 *  list), so the peer is whichever of them is not me. */
function peerID(c: Conversation, meId?: string): string | undefined {
  const all = [...(c.participants ?? []), c.buyer_id, c.seller_id]
    .filter((p): p is string => !!p);
  return all.find((p) => p !== meId);
}

/** Names, not ids: a chat list of truncated hashes tells the reader nothing.
 *  The public seller card answers for any user id (it is how a listing page
 *  names its seller), so one read per peer is enough — cached for the session,
 *  because the list re-renders on every message. A peer whose card cannot be
 *  read still shows, as a short id, rather than disappearing. */
const peerNameCache = new Map<string, string>();
const PEER_NAME_KEY = "emptio.peerNames";

/** The cache outlives the page view as well, in sessionStorage. A name belongs
 *  to the person, not to this render, and asking for it again on every reload
 *  costs a request out of a per-IP budget that a page load already spends eight
 *  of — while the answer is missing the screen shows an id. Reading it back
 *  before the first render is what keeps a reload from flashing one. */
function loadPeerNames() {
  if (typeof window === "undefined") return;
  try {
    const stored = JSON.parse(window.sessionStorage.getItem(PEER_NAME_KEY) ?? "{}") as Record<string, string>;
    for (const [id, name] of Object.entries(stored)) if (name) peerNameCache.set(id, name);
  } catch { /* a corrupt or unreadable cache is not worth an error screen */ }
}

function rememberPeerName(id: string, name: string) {
  peerNameCache.set(id, name);
  if (typeof window === "undefined") return;
  try {
    window.sessionStorage.setItem(PEER_NAME_KEY, JSON.stringify(Object.fromEntries(peerNameCache)));
  } catch { /* private mode or quota: the in-memory cache still works */ }
}

loadPeerNames();

function peerName(c: Conversation, meId: string | undefined, names: Record<string, string>): string {
  return nameOf(peerID(c, meId), names);
}

/** The same answer for an id we already have, without a conversation row. */
function nameOf(id: string | undefined, names: Record<string, string>): string {
  if (!id) return "nepoznato";
  return names[id] || peerNameCache.get(id) || id.slice(0, 8);
}

function initials(name: string): string {
  return name.split(/\s+/).map((p) => p[0] ?? "").join("").slice(0, 2).toUpperCase();
}

function fmtTime(iso: string): string {
  return formatTime(iso);
}

function dayLabel(iso: string): string {
  const d = new Date(iso);
  const now = new Date();
  const startOf = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((startOf(now) - startOf(d)) / 86400000);
  if (diff === 0) return MSG_TODAY;
  if (diff === 1) return MSG_YESTERDAY;
  return formatDate(iso);
}

// Blob URLs fetched through the gateway (presigned MinIO hosts are not
// reachable from the browser); cache per attachment size for the session.
const urlCache = new Map<string, string>();
function attachmentSrc(conversationId: string, attachmentId: string, size: string): string | undefined {
  return urlCache.get(conversationId + "/" + attachmentId + "/" + size);
}

function ChatAttachment({ conversationId, attachment }: { conversationId: string; attachment: ChatAttachment }) {
  const [url, setUrl] = useState<string | undefined>(attachmentSrc(conversationId, attachment.id, "thumb"));
  const [webUrl, setWebUrl] = useState<string | undefined>(attachmentSrc(conversationId, attachment.id, "web"));

  useEffect(() => {
    let alive = true;
    for (const size of ["thumb", "web"] as const) {
      const key = conversationId + "/" + attachment.id + "/" + size;
      if (!urlCache.has(key)) {
        gwClient().attachmentBytes(conversationId, attachment.id, size)
          .then((blob) => {
            const objectUrl = URL.createObjectURL(blob);
            urlCache.set(key, objectUrl);
            if (alive) (size === "thumb" ? setUrl : setWebUrl)(objectUrl);
          })
          .catch(() => { /* attachment may be gone — show nothing */ });
      }
    }
    return () => { alive = false; };
  }, [conversationId, attachment.id]);

  if (!url) return <span className="chat-img-loading" aria-hidden="true" />;
  const img = <img src={url} alt="" className="chat-img" loading="lazy" />;
  return webUrl ? <a href={webUrl} target="_blank" rel="noreferrer" className="chat-img-link">{img}</a> : img;
}

function MessagesInner() {
  const sp = useSearchParams();
  const activeId = sp.get("c");
  const [convs, setConvs] = useState<Conversation[]>([]);
  // A cursor for the next page, or undefined when the last page came back short
  // (which is how a keyset list knows it has reached the end).
  const [more, setMore] = useState<{ activityAt: string; id: string } | undefined>();
  const [loadingMore, setLoadingMore] = useState(false);
  const [msgs, setMsgs] = useState<LocalMsg[]>([]);
  const [draft, setDraft] = useState("");
  const [meId, setMeId] = useState<string | undefined>(undefined);
  const [names, setNames] = useState<Record<string, string>>({});
  const [listing, setListing] = useState<Listing | null>(null);
  const [live, setLive] = useState(false);
  const [historyFailed, setHistoryFailed] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [listFailed, setListFailed] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);
  const gw = useRef(gwClient());
  const endRef = useRef<HTMLDivElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    // Who "I" am decides which bubbles are mine and which participant is the
    // peer, so it is taken from the session token first — locally, for free,
    // and available before any request — and only then confirmed with /auth/me.
    // Asking the server alone meant a refused /auth/me turned the first message
    // in the thread into "the peer", which put my own name on the other side of
    // the chat.
    setMeId(currentUserId());
    gw.current.me().then((u) => setMeId(u.id)).catch(() => { /* the token's answer stands */ });
  }, []);

  // The list, and the retry behind it: `reloadTick` is bumped by both "try this
  // thread again" and "try the list again", because a failed load of either is
  // the same refused request wearing a different hat.
  useEffect(() => {
    gw.current.conversations()
      .then((page) => { setConvs(page); setMore(cursorOf(page)); setListFailed(false); })
      // Keep whatever is already on screen. Emptying the list on a hiccup says
      // "you have no conversations" and takes the open thread's header with it;
      // a FIRST load that fails says so instead, with a way to try again.
      .catch(() => setListFailed(true));
  }, [reloadTick]);

  const activeConv = convs.find((c) => c.id === activeId) ?? null;

  /** Who the open thread is with. The conversation row normally knows; when the
   *  list read failed (or its page does not reach that far) the loaded messages
   *  still say — the peer is the one participant in them who is not me. Without
   *  this the pane falls back to "odaberite razgovor" over a thread that is
   *  already on screen, which is exactly how a chat looks like it lost
   *  everything, and the header would rather show a name than an id. */
  const threadPeerId = activeConv
    ? peerID(activeConv, meId)
    // Only when "me" is known: without it the first message would be read as
    // somebody else's, and the chat would name itself.
    : meId
      ? msgs.find((m) => m.sender_id && m.sender_id !== meId)?.sender_id
      : undefined;
  const threadName = nameOf(threadPeerId, names);

  /** Am I the seller of the listing this thread is about?
   *
   *  The conversation row says it outright — messaging stores `buyer_id` and
   *  `seller_id` on every thread — so this needs no listing read and survives
   *  one failing; the loaded listing is the fallback for a payload from an older
   *  service. It decides ONE thing: the reservation strip is a buyer asking the
   *  seller for a hold, so the seller's side of it must never see the picker. */
  const iAmSeller = Boolean(
    meId && ((activeConv?.seller_id && activeConv.seller_id === meId)
      || (listing?.seller_id && listing.seller_id === meId)),
  );

  // Resolve the peers' display names once they are known: the ids the API
  // returns are opaque, and "eee6e226" is not who you were talking to. One
  // profile read per peer, cached for the session.
  useEffect(() => {
    const ids = [...new Set([...convs.map((c) => peerID(c, meId)), threadPeerId].filter((id): id is string => !!id))]
      .filter((id) => !peerNameCache.has(id));
    if (ids.length === 0) return;
    let alive = true;
    (async () => {
      const found = await Promise.all(ids.map(async (id) => {
        try {
          const p = await gwClient().sellerProfile(id);
          return [id, (p.name ?? "").trim()] as const;
        } catch {
          return [id, ""] as const; // a peer with no readable card keeps its id
        }
      }));
      if (!alive) return;
      const named = found.filter(([, name]) => name);
      for (const [id, name] of named) rememberPeerName(id, name);
      if (named.length > 0) setNames((cur) => ({ ...cur, ...Object.fromEntries(named) }));
    })();
    return () => { alive = false; };
  }, [convs, meId, threadPeerId]);

  /** The next page starts after the LAST row of this one. Undefined when the
   *  page came back short: there is nothing after it, so the button is not
   *  offered rather than offered and answering nothing. */
  function cursorOf(page: Conversation[]): { activityAt: string; id: string } | undefined {
    if (page.length < CONVERSATION_PAGE) return undefined;
    const last = page[page.length - 1];
    // The list is ordered by activity, so the cursor is the activity time —
    // the row carries it (last_message_at), and the creation time is only the
    // fallback for a payload from an older service.
    const activityAt = last.last_message_at ?? last.created_at;
    return activityAt ? { activityAt, id: last.id } : undefined;
  }

  async function loadMore() {
    if (!more || loadingMore) return;
    setLoadingMore(true);
    try {
      const page = await gwClient().conversations(more, CONVERSATION_PAGE);
      setConvs((cur) => {
        // Defensive against a double click or a row created while paging: the
        // server's keyset makes duplicates unlikely, not impossible.
        const seen = new Set(cur.map((c) => c.id));
        return [...cur, ...page.filter((c) => !seen.has(c.id))];
      });
      setMore(cursorOf(page));
    } catch {
      /* keep the button: the next click tries again */
    } finally {
      setLoadingMore(false);
    }
  }
  // The heading's number is the sum of the rows, so the two can never disagree.
  const unread = convs.reduce((n, c) => n + (c.unread_count ?? 0), 0);

  /** Moves a conversation to the top of the list with its newest message.
   *
   * The list is ordered by activity and a message IS activity — including one
   * the reader just sent, which is the case that used to be missing: sending in
   * the second thread left it second until a reload, because only the socket
   * path for OTHER conversations touched the list. Local-only on purpose: the
   * server already knows, and re-reading the list to learn what we just did
   * ourselves would cost a round trip and a flicker.
   *
   * `mine` decides the unread pill: my own message never makes a row unread. */
  const promote = useCallback((convId: string, message: Message | LocalMsg, mine: boolean) => {
    setConvs((prev) => {
      const idx = prev.findIndex((c) => c.id === convId);
      if (idx === -1) return prev;
      const row = prev[idx];
      // The same message twice is not activity: sending bumps the row from the
      // REST response, and the socket then echoes that very message back. Both
      // promote, and the second one has to be a no-op — not just harmless, but
      // silent, because every state change here re-runs the reorder animation.
      if (row.last_message?.id === message.id) return prev;
      const at: string = typeof message.created_at === "number"
        ? new Date((message.created_at as number) * 1000).toISOString()
        : String(message.created_at);
      // Nor does a row move backwards in time (a stale frame, a clock skew).
      if (row.last_message_at && at < row.last_message_at) return prev;
      const updated: Conversation = {
        ...row,
        last_message: message as Message,
        last_message_at: at,
        unread_count: mine ? row.unread_count : (row.unread_count ?? 0) + 1,
      };
      return [updated, ...prev.slice(0, idx), ...prev.slice(idx + 1)];
    });
  }, []);

  // Which thread is open, readable from inside the socket handler without
  // making the socket depend on it: the socket carries EVERY conversation the
  // caller is in, and reconnecting it on every click would drop frames in the
  // gap (and the gateway's fan-out is per-connection).
  const activeRef = useRef<string | null>(null);
  useEffect(() => { activeRef.current = activeId; }, [activeId]);
  const meRef = useRef<string | undefined>(meId);
  useEffect(() => { meRef.current = meId; }, [meId]);

  useEffect(() => {
    let alive = true;
    let ws: WebSocket | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | undefined;

    // Reconnect loop: the gateway/socket can drop (service restart, idle
    // timeout); keep retrying every 1.5s until the effect is torn down.
    const open = () => {
      const token = getTokens().access;
      if (!token || !alive) return;
      ws = new WebSocket(gw.current.wsUrl(token));
      ws.onopen = () => setLive(true);
      ws.onclose = () => {
        setLive(false);
        if (alive) retryTimer = setTimeout(open, 1500);
      };
      ws.onmessage = (ev) => {
        try {
          // Live frames are {type, id, conversation_id, sender_id, text,
          // created_at(unix seconds), attachment?}; typing frames share the
          // conversation_id but must not render as bubbles.
          const data = JSON.parse(ev.data as string) as Message & { type?: string };
          if (data.type !== "message") return;
          // Every live message moves its row, whichever thread it is in — the
          // open one included, because "I just answered" is activity like any
          // other and a list that only reorders for other people is a list that
          // is wrong about the thread in front of you.
          promote(data.conversation_id, data, data.sender_id === meRef.current);
          const open = activeRef.current;
          if (data.conversation_id !== open) return;
          const msg: LocalMsg = {
            ...data,
            // REST uses ISO strings; the live fanout sends unix seconds.
            created_at: typeof data.created_at === "number"
              ? new Date((data.created_at as number) * 1000).toISOString()
              : data.created_at,
            status: "sent",
          };
          // A message that arrives while this thread is open and visible has
          // been read as surely as one loaded from history — so the server is
          // told, or the badge would show a count for a message the reader is
          // looking at. Fire and forget: the marker only ever moves forward.
          if (data.sender_id !== meRef.current && open && document.visibilityState === "visible") {
            void gw.current.markConversationRead(open).catch(() => {});
          }
          setMsgs((prev) => {
            // The sender's own echo: it may beat the REST response, so fold
            // it into the still-pending optimistic bubble instead of duplicating.
            const pending = prev.find((x) => x.status === "sending" && x.sender_id === msg.sender_id
              && (msg.attachment ? !!x.file : x.text === msg.text));
            if (pending?.localId) {
              return prev.map((x) => (x.localId === pending.localId ? msg : x));
            }
            return prev.some((x) => x.id === msg.id) ? prev : [...prev, msg];
          });
        } catch { /* non-message frame */ }
      };
    };
    open();
    return () => {
      alive = false;
      if (retryTimer) clearTimeout(retryTimer);
      ws?.close();
    };
    // NOT keyed on the open thread: the socket carries every conversation the
    // caller is in, so reconnecting it on each click would drop the frames that
    // arrive during the gap — including the one that should have moved a row.
    // `promote` is stable (useCallback with no dependencies), so listing it here
    // does not reconnect anything.
  }, [reloadTick, promote]);

  // History load (fresh) — the WS delivers live frames, REST the backlog.
  // The thread is cleared first so switching conversations never shows the
  // previous thread's bubbles under the new header.
  useEffect(() => {
    if (!activeId) return;
    let alive = true;
    setMsgs([]);
    setHistoryFailed(false);
    gw.current.messages(activeId)
      .then((m) => { if (alive) setMsgs(m as LocalMsg[]); })
      .catch(() => { if (alive) setHistoryFailed(true); });
    return () => { alive = false; };
  }, [activeId, reloadTick]);

  // The list is a column whose order CHANGES under the reader: a message in
  // another thread moves that row to the top. Rows that swap places are animated
  // with FLIP — measure, let React reorder, then play the difference backwards —
  // because the point of moving a row is that somebody notices, and a row that
  // teleports is a row nobody sees. Reduced-motion readers get the reorder
  // without the travel, which is the whole of the preference.
  const listRef = useRef<HTMLDivElement>(null);
  // The last measured order and layout positions. Both halves matter: the order
  // says whether anything MOVED, the positions say how far.
  const rowLayout = useRef<{ order: string[]; tops: Map<string, number> }>({ order: [], tops: new Map() });
  useLayoutEffect(() => {
    const list = listRef.current;
    if (!list) return;
    const rows = Array.from(list.querySelectorAll<HTMLElement>("[data-conv-id]"));
    const ids = rows.map((el) => el.dataset.convId ?? "");
    const before = rowLayout.current;
    const reordered = before.order.length === ids.length && before.order.join() !== ids.join();
    const calm = typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

    // Only a REORDER animates. A row whose text changed — a new message in the
    // thread already at the top, which is the common case for the thread you are
    // reading — is a re-render, not movement, and animating it made the list
    // twitch every time somebody answered in the chat they were already in.
    if (!calm && reordered) {
      for (const el of rows) {
        const id = el.dataset.convId ?? "";
        // offsetTop, not getBoundingClientRect: this is the LAYOUT position, and
        // a viewport-relative one would fold in a page scroll (answering scrolls
        // the thread) and, worse, the transform of an animation still in flight —
        // which is how one move could play twice.
        const top = el.offsetTop;
        const was = before.tops.get(id);
        if (was !== undefined && Math.abs(was - top) > 1) {
          el.animate(
            [{ transform: `translateY(${was - top}px)` }, { transform: "none" }],
            { duration: 340, easing: "cubic-bezier(.2,.7,.3,1)" },
          );
        }
      }
    }
    rowLayout.current = { order: ids, tops: new Map(rows.map((el) => [el.dataset.convId ?? "", el.offsetTop])) };
  }, [convs]);

  // "I have read this thread." Fired when a thread is open AND the tab is
  // visible: a live frame arriving in a hidden tab must not silently clear a
  // badge nobody has looked at. The marker is monotonic on the server, so
  // repeating this is free.
  useEffect(() => {
    if (!activeId || !activeConv || activeConv.unread_count === 0) return;
    if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
    let alive = true;
    gwClient().markConversationRead(activeId)
      .then(() => {
        if (!alive) return;
        // Clear the row locally as well: the list is not refetched on a read.
        setConvs((cur) => cur.map((c) => (c.id === activeId ? { ...c, unread_count: 0 } : c)));
        // And tell the nav badge, instead of making it wait for its next poll.
        announceRead();
      })
      .catch(() => { /* the next open, or the next poll, tries again */ });
    return () => { alive = false; };
  }, [activeId, activeConv]);

  useEffect(() => {
    if (!activeConv?.listing_id) { setListing(null); return; }
    let alive = true;
    gw.current.listing(activeConv.listing_id).then((l) => alive && setListing(l)).catch(() => alive && setListing(null));
    return () => { alive = false; };
  }, [activeConv?.listing_id]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [msgs.length]);

  // Upload (when a photo is attached), then persist; reconcile the optimistic
  // bubble with the server message or flip it to failed.
  async function doSend(text: string, file?: File, preview?: string) {
    if (!activeId || !text.trim()) return;
    const localId = "local-" + Date.now() + "-" + Math.random().toString(36).slice(2, 7);
    const optimistic: LocalMsg = {
      localId,
      id: localId,
      conversation_id: activeId,
      sender_id: meId ?? "",
      text: text.trim(),
      created_at: new Date().toISOString(),
      status: "sending",
      ...(file ? { file, preview } : {}),
    };
    setMsgs((m) => [...m, optimistic]);
    setDraft("");
    let attId: string | undefined;
    try {
      if (file) attId = (await gw.current.uploadAttachment(activeId, file)).id;
      const sent = await gw.current.sendMessage(activeId, optimistic.text, attId);
      // My own message is activity: the thread I am in rises to the top of the
      // list as it is sent, exactly as it would if the other person had written.
      promote(activeId, sent, true);
      setMsgs((m) => {
        const idx = m.findIndex((x) => x.localId === localId);
        if (idx === -1) {
          // Already reconciled via the WS echo — never add a duplicate.
          return m.some((x) => x.id === sent.id) ? m : [...m, { ...sent, status: "sent" }];
        }
        const next = [...m];
        next[idx] = { ...sent, status: "sent" };
        return next;
      });
      setSendError(null);
    } catch (e) {
      // Keep the uploaded attachment id on the failed message so a retry
      // reuses it instead of re-uploading (and orphaning) the photo.
      setMsgs((m) => m.map((x) => (x.localId === localId ? { ...x, status: "failed", attId } : x)));
      // The bubble says "retry"; this says WHY, in the service's own words —
      // "potvrdite e-poštu prije slanja poruka" is the answer a person can act
      // on. (The client has already traded the token in and tried again for
      // exactly that refusal, so reaching here means the address really is
      // unconfirmed.)
      setSendError(e instanceof ApiError && e.serverMessage ? e.serverMessage : null);
    }
  }

  function send() {
    if (!activeId || !draft.trim()) return;
    void doSend(draft.trim());
  }

  // Retry a failed message in place: re-upload the photo if needed, then send.
  async function retryMsg(m: LocalMsg) {
    if (!activeId) return;
    setMsgs((ms) => ms.map((x) => (x.localId === m.localId ? { ...x, status: "sending" } : x)));
    try {
      let attId = m.attId;
      if (m.file && !attId) attId = (await gw.current.uploadAttachment(activeId, m.file)).id;
      const sent = await gw.current.sendMessage(activeId, m.text, attId);
      setMsgs((ms) => ms.map((x) => (x.localId === m.localId ? { ...sent, attId, status: "sent" } : x)));
    } catch {
      setMsgs((ms) => ms.map((x) => (x.localId === m.localId ? { ...x, status: "failed" } : x)));
    }
  }

  function onPickFile(e: React.ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0];
    e.target.value = ""; // allow re-picking the same file
    if (!f || !activeId) return;
    // The service requires a caption; a bare photo gets the 📷 marker.
    void doSend(draft.trim() || "📷", f, URL.createObjectURL(f));
  }

  let lastDay = "";
  const rows: React.ReactNode[] = [];
  for (const m of msgs) {
    const day = dayLabel(m.created_at);
    if (day !== lastDay) {
      lastDay = day;
      rows.push(<div key={"sep-" + day} className="day-sep"><span className="meta">{day}</span></div>);
    }
    const mine = m.sender_id === meId;
    const failed = m.status === "failed";
    rows.push(
      <div key={m.localId ?? m.id} className={"bubble-row" + (mine ? " mine" : "")}>
        <div className={"bubble " + (mine ? "mine" : "theirs") + (failed ? " failed" : "")}>
          {m.attachment ? (
            <ChatAttachment conversationId={activeId ?? ""} attachment={m.attachment} />
          ) : m.preview ? (
            <img src={m.preview} alt="" className="chat-img" />
          ) : null}
          {(m.text ?? m.body) && <span>{m.text ?? m.body}</span>}
          {m.kind === "sale_confirmation" && m.listing_id ? (
            // The seller asked THIS person to confirm the purchase. Only they
            // can (the endpoint refuses everybody else), so the button is shown
            // to them and to nobody — the seller sees the same bubble without
            // it, which is also how they know the request went out.
            <SaleConfirmation listingId={m.listing_id} mine={mine} />
          ) : null}
          <span className="t">{fmtTime(m.created_at)}</span>
          {failed && (
            <span className="fail-line">
              <span className="fail-label">{MSG_SEND_FAILED}</span>
              <button type="button" className="retry-btn" onClick={() => void retryMsg(m)}>{MSG_RETRY}</button>
            </span>
          )}
        </div>
      </div>,
    );
  }

  return (
    <div className="msg-wrap">
      <div className="row-between" style={{ marginBottom: 16 }}>
        <h1 style={{ fontSize: "clamp(21px, 2.6vw, 28px)" }}>
          {MSG_HEADING}
          {unread > 0 ? <span className="meta unread-total"> · {unreadLabel(unread)}</span> : null}
        </h1>
        <span className="row" style={{ gap: 7 }} title={MSG_WS_LIVE}>
          <span className="live-dot" style={live ? undefined : { background: "var(--muted)", animation: "none" }} />
          <span className="meta">{MSG_WS_LIVE}</span>
        </span>
      </div>

      <div className={"msg-layout" + (activeId ? " thread-open" : "")}>
        <aside className="pane pane-list" aria-label="Razgovori">
          <div className="list-head row-between">
            <strong style={{ fontSize: 15 }}>{MSG_ALL_CHATS}</strong>
          </div>
          <div className="convos" ref={listRef}>
            {convs.length === 0 && !listFailed && <p className="hint" style={{ padding: 16 }}>{NO_CONVERSATIONS_YET}</p>}
            {convs.length === 0 && listFailed && (
              <div className="row" role="alert" style={{ gap: 10, padding: 16 }}>
                <span className="meta">{SOMETHING_WENT_WRONG}</span>
                <button type="button" className="retry-btn" onClick={() => setReloadTick((t) => t + 1)}>{MSG_RETRY}</button>
              </div>
            )}
            {convs.map((c) => (
              <a key={c.id} href={"/messages?c=" + c.id} data-conv-id={c.id}
                 className={"convo" + (c.id === activeId ? " active" : "") + ((c.unread_count ?? 0) > 0 ? " unread" : "")}>
                <span className="avatar sm">{initials(peerName(c, meId, names))}</span>
                <span className="who">
                  <span className="top-line">
                    <span className="name">{peerName(c, meId, names)}</span>
                    {(c.unread_count ?? 0) > 0 ? (
                      <span className="unread-pill num" aria-label={unreadLabel(c.unread_count ?? 0)}>{c.unread_count}</span>
                    ) : null}
                    {c.last_message_at && <span className="meta when num">{fmtTime(c.last_message_at)}</span>}
                  </span>
                  {/* Which ad this is about — not which row it is. The first
                      six characters of the conversation id used to sit here,
                      which told the reader nothing at all. */}
                  <span className="snippet">{c.listing_id ? LISTING_CHAT : CONVERSATION}</span>
                </span>
              </a>
            ))}
            {more ? (
              <button type="button" className="btn btn-secondary load-more" disabled={loadingMore}
                      onClick={() => void loadMore()}>
                {loadingMore ? "…" : LOAD_MORE}
              </button>
            ) : null}
          </div>
        </aside>

        <section className="pane pane-thread" aria-label="Razgovor">
          {/* The hint is for "nothing is open", NOT for "the row is missing":
              the messages are loaded from their own endpoint, and a list read
              that failed must not hide a conversation that is on screen. */}
          {!activeId ? (
            <p className="hint empty-pane">{PICK_CONVERSATION_HINT}</p>
          ) : (
            <>
              <div className="thread-head">
                <a className="back-btn" href="/messages" aria-label={MSG_BACK_ARIA}>
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><path d="m14 6-6 6 6 6" /></svg>
                </a>
                <span className="avatar sm">{initials(threadName)}</span>
                <div>
                  <h3 style={{ fontSize: 15 }}>{threadName}</h3>
                  <p className="meta" style={{ marginTop: 1 }}>{MSG_TYPICALLY_REPLIES}</p>
                </div>
                {activeConv?.listing_id && (
                  <a className="listing-mini" href={"/listing/" + activeConv.listing_id}>
                    <span className="mini-art">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.3"><rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" /></svg>
                    </span>
                    <span className="lm-text">
                      <span style={{ display: "block", fontSize: 12, color: "var(--muted)", maxWidth: 150, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
                        {listing?.title ?? LISTING_CHAT}
                      </span>
                    </span>
                  </a>
                )}
              </div>

              {/* The reservation, right under the other person's name: a
                  reservation is a negotiation between these two people, and
                  this is where they are. Whether the reader is the seller comes
                  from the conversation ROW (it stores both sides) with the
                  listing as the fallback — no extra read, and it cannot be
                  wrong about which side of the deal this is. */}
              {activeConv?.listing_id ? (
                <ChatReservation
                  listingId={activeConv.listing_id}
                  counterpartId={threadPeerId}
                  viewerIsSeller={iAmSeller}
                  closed={listing ? listing.state !== undefined && listing.state !== "active" && listing.state !== "reserved" : false}
                />
              ) : null}

              <div className="msgs" aria-live="polite">
                {rows}
                <div ref={endRef} />
              </div>

              {historyFailed && (
                <div className="row" role="alert" style={{ gap: 10, padding: "8px 14px 0" }}>
                  <span className="meta">{SOMETHING_WENT_WRONG}</span>
                  <button type="button" className="retry-btn" onClick={() => setReloadTick((t) => t + 1)}>{MSG_RETRY}</button>
                </div>
              )}

              {sendError && (
                <div className="row" role="alert" style={{ gap: 10, padding: "8px 14px 0" }}>
                  <span className="meta">{sendError}</span>
                </div>
              )}

              <form className="composer" onSubmit={(e) => { e.preventDefault(); send(); }}>
                <input ref={fileRef} type="file" accept="image/*" hidden
                       onChange={onPickFile} aria-label={MSG_ATTACH_ARIA} />
                <button type="button" className="attach-btn" aria-label={MSG_ATTACH_ARIA}
                        title={MSG_ATTACH_ARIA} onClick={() => fileRef.current?.click()}>
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="m21.4 11.05-8.6 8.6a5.5 5.5 0 0 1-7.78-7.78l8.6-8.6a3.6 3.6 0 1 1 5.1 5.1l-8.6 8.6a1.7 1.7 0 0 1-2.4-2.4l8.28-8.29" /></svg>
                </button>
                <textarea rows={1} value={draft} onChange={(e) => setDraft(e.target.value)}
                          onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); send(); } }}
                          placeholder={WRITE_MESSAGE_PLACEHOLDER} aria-label={WRITE_MESSAGE_PLACEHOLDER} />
                <button type="submit" className="send-btn" aria-label={MSG_SEND_ARIA}>
                  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"><path d="M20.5 3.5 3 10.6l6.2 2.4L11.6 19z" /><path d="M20.5 3.5 9.2 13" /></svg>
                </button>
              </form>
            </>
          )}
        </section>
      </div>
    </div>
  );
}
