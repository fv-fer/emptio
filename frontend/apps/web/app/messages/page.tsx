"use client";

import { useEffect, useRef, useState } from "react";
import { Suspense } from "react";
import { useSearchParams } from "next/navigation";
import type { Conversation, Listing, Message } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  CONVERSATION, LISTING_CHAT, MSG_ALL_CHATS, MSG_BACK_ARIA, MSG_HEADING,
  MSG_SEND_ARIA, MSG_TODAY, MSG_TYPICALLY_REPLIES, MSG_WS_LIVE, MSG_YESTERDAY,
  NO_CONVERSATIONS_YET, PICK_CONVERSATION_HINT, WRITE_MESSAGE_PLACEHOLDER,
} from "@emptio/i18n";

export default function MessagesPage() {
  return <Suspense><MessagesInner /></Suspense>;
}

function peerName(c: Conversation, meId?: string): string {
  const others = (c.participants ?? [])
    .concat(c.buyer_id ? [c.buyer_id] : [])
    .concat(c.seller_id ? [c.seller_id] : [])
    .filter((p) => p !== meId);
  return others[0]?.slice(0, 8) ?? "nepoznato";
}

function fmtTime(iso: string): string {
  const d = new Date(iso);
  return d.toLocaleTimeString("hr-HR", { hour: "2-digit", minute: "2-digit" });
}

function dayLabel(iso: string): string {
  const d = new Date(iso);
  const now = new Date();
  const startOf = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((startOf(now) - startOf(d)) / 86400000);
  if (diff === 0) return MSG_TODAY;
  if (diff === 1) return MSG_YESTERDAY;
  return d.toLocaleDateString("hr-HR");
}

function MessagesInner() {
  const sp = useSearchParams();
  const activeId = sp.get("c");
  const [convs, setConvs] = useState<Conversation[]>([]);
  const [msgs, setMsgs] = useState<Message[]>([]);
  const [draft, setDraft] = useState("");
  const [meId, setMeId] = useState<string>();
  const [listing, setListing] = useState<Listing | null>(null);
  const [live, setLive] = useState(false);
  const wsRef = useRef<WebSocket | null>(null);
  const gw = useRef(gwClient());
  const endRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    gw.current.conversations().then(setConvs).catch(() => setConvs([]));
    gw.current.me().then((u) => setMeId(u.id)).catch(() => setMeId(undefined));
  }, []);

  const activeConv = convs.find((c) => c.id === activeId) ?? null;

  useEffect(() => {
    if (!activeId) return;
    let alive = true;
    gw.current.messages(activeId).then((m) => alive && setMsgs(m)).catch(() => {});
    const token = localStorage.getItem("emptio.access");
    if (token) {
      const ws = new WebSocket(gw.current.wsUrl(token));
      ws.onopen = () => setLive(true);
      ws.onclose = () => setLive(false);
      ws.onmessage = (ev) => {
        try {
          // Live frames are {type, id, conversation_id, sender_id, text,
          // created_at(unix seconds), attachment?}; typing frames share the
          // conversation_id but must not render as bubbles.
          const data = JSON.parse(ev.data as string) as Message & { type?: string };
          if (data.type !== "message" || data.conversation_id !== activeId) return;
          const msg: Message = {
            ...data,
            // REST uses ISO strings; the live fanout sends unix seconds.
            created_at: typeof data.created_at === "number"
              ? new Date((data.created_at as number) * 1000).toISOString()
              : data.created_at,
          };
          // The sender already appended their own message locally; the
          // fanout echoes it back on their socket too.
          setMsgs((prev) => (prev.some((m) => m.id === msg.id) ? prev : [...prev, msg]));
        } catch { /* non-message frame */ }
      };
      wsRef.current = ws;
      return () => { alive = false; ws.close(); };
    }
    return () => { alive = false; };
  }, [activeId]);

  useEffect(() => {
    if (!activeConv?.listing_id) { setListing(null); return; }
    let alive = true;
    gw.current.listing(activeConv.listing_id).then((l) => alive && setListing(l)).catch(() => alive && setListing(null));
    return () => { alive = false; };
  }, [activeConv?.listing_id]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [msgs.length]);

  async function send() {
    if (!activeId || !draft.trim()) return;
    const sent = await gw.current.sendMessage(activeId, draft.trim());
    // The WS echo may have delivered this already (it can beat the REST
    // response) — never render it twice.
    setMsgs((m) => (m.some((x) => x.id === sent.id) ? m : [...m, sent]));
    setDraft("");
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
    rows.push(
      <div key={m.id} className={"bubble-row" + (mine ? " mine" : "")}>
        <div className={"bubble " + (mine ? "mine" : "theirs")}>
          {m.text ?? m.body}
          <span className="t">{fmtTime(m.created_at)}</span>
        </div>
      </div>,
    );
  }

  return (
    <div className="msg-wrap">
      <div className="row-between" style={{ marginBottom: 16 }}>
        <h1 style={{ fontSize: "clamp(21px, 2.6vw, 28px)" }}>{MSG_HEADING}</h1>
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
          <div className="convos">
            {convs.length === 0 && <p className="hint" style={{ padding: 16 }}>{NO_CONVERSATIONS_YET}</p>}
            {convs.map((c) => (
              <a key={c.id} href={"/messages?c=" + c.id}
                 className={"convo" + (c.id === activeId ? " active" : "")}>
                <span className="avatar sm">{peerName(c, meId).slice(0, 2).toUpperCase()}</span>
                <span className="who">
                  <span className="top-line">
                    <span className="name">{peerName(c, meId)}</span>
                    {c.last_message_at && <span className="meta when num">{fmtTime(c.last_message_at)}</span>}
                  </span>
                  <span className="snippet">{c.listing_id ? LISTING_CHAT + " · " + c.id.slice(0, 6) : CONVERSATION}</span>
                </span>
              </a>
            ))}
          </div>
        </aside>

        <section className="pane pane-thread" aria-label="Razgovor">
          {!activeConv ? (
            <p className="hint empty-pane">{PICK_CONVERSATION_HINT}</p>
          ) : (
            <>
              <div className="thread-head">
                <a className="back-btn" href="/messages" aria-label={MSG_BACK_ARIA}>
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"><path d="m14 6-6 6 6 6" /></svg>
                </a>
                <span className="avatar sm">{peerName(activeConv, meId).slice(0, 2).toUpperCase()}</span>
                <div>
                  <h3 style={{ fontSize: 15 }}>{peerName(activeConv, meId)}</h3>
                  <p className="meta" style={{ marginTop: 1 }}>{MSG_TYPICALLY_REPLIES}</p>
                </div>
                {activeConv.listing_id && (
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

              <div className="msgs" aria-live="polite">
                {rows}
                <div ref={endRef} />
              </div>

              <form className="composer" onSubmit={(e) => { e.preventDefault(); void send(); }}>
                <textarea rows={1} value={draft} onChange={(e) => setDraft(e.target.value)}
                          onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); void send(); } }}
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
