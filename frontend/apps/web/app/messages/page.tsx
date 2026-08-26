"use client";

import { use, useEffect, useRef, useState } from "react";
import { Suspense } from "react";
import { useSearchParams } from "next/navigation";
import type { Conversation, Message } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  CONVERSATION, LISTING_CHAT, NO_CONVERSATIONS_YET, PICK_CONVERSATION_HINT,
  SEND_BUTTON, WRITE_MESSAGE_PLACEHOLDER,
} from "@emptio/i18n";

export default function MessagesPage() {
  return <Suspense><MessagesInner /></Suspense>;
}

function MessagesInner() {
  const sp = useSearchParams();
  const activeId = sp.get("c");
  const [convs, setConvs] = useState<Conversation[]>([]);
  const [msgs, setMsgs] = useState<Message[]>([]);
  const [draft, setDraft] = useState("");
  const wsRef = useRef<WebSocket | null>(null);
  const gw = useRef(gwClient());

  useEffect(() => {
    gw.current.conversations().then(setConvs).catch(() => setConvs([]));
  }, []);

  useEffect(() => {
    if (!activeId) return;
    let alive = true;
    gw.current.messages(activeId).then((m) => alive && setMsgs(m)).catch(() => {});
    const token = localStorage.getItem("emptio.access");
    if (token) {
      const ws = new WebSocket(gw.current.wsUrl(token));
      ws.onmessage = (ev) => {
        try {
          const data = JSON.parse(ev.data as string) as Message;
          if (data.conversation_id === activeId) setMsgs((prev) => [...prev, data]);
        } catch { /* non-message frame */ }
      };
      wsRef.current = ws;
      return () => { alive = false; ws.close(); };
    }
    return () => { alive = false; };
  }, [activeId]);

  async function send() {
    if (!activeId || !draft.trim()) return;
    const sent = await gw.current.sendMessage(activeId, draft.trim());
    setMsgs((m) => [...m, sent]);
    setDraft("");
  }

  return (
    <div className="mx-auto grid max-w-4xl gap-6 md:grid-cols-[260px_1fr]">
      <aside className="divide-y divide-bdr overflow-hidden rounded-lg border border-bdr bg-white">
        {convs.length === 0 && <p className="p-4 text-sm text-muted">{NO_CONVERSATIONS_YET}</p>}
        {convs.map((c) => (
          <a key={c.id} href={"/messages?c=" + c.id}
             className={"block px-4 py-3 text-sm hover:bg-fg/5 " + (c.id === activeId ? "bg-accent/10 font-medium" : "")}>
            {c.listing_id ? LISTING_CHAT : CONVERSATION} · <span className="font-mono text-xs text-muted">{c.id.slice(0, 8)}</span>
          </a>
        ))}
      </aside>

      <section className="flex min-h-80 flex-col rounded-lg border border-bdr bg-white">
        {!activeId ? (
          <p className="m-auto text-sm text-muted">{PICK_CONVERSATION_HINT}</p>
        ) : (
          <>
            <ul className="flex-1 space-y-2 overflow-y-auto p-4">
              {msgs.map((m) => (
                <li key={m.id} className="max-w-prose rounded-lg bg-fg/[0.04] px-3 py-2 text-sm">{m.body}</li>
              ))}
            </ul>
            <div className="flex gap-2 border-t border-bdr p-3">
              <input value={draft} onChange={(e) => setDraft(e.target.value)} onKeyDown={(e) => e.key === "Enter" && send()}
                     placeholder={WRITE_MESSAGE_PLACEHOLDER} className="w-full rounded-full border border-bdr px-4 py-2.5 outline-none focus:border-accent" />
              <button onClick={send} className="rounded-full bg-accent px-5 font-semibold text-white hover:bg-accent-strong">{SEND_BUTTON}</button>
            </div>
          </>
        )}
      </section>
    </div>
  );
}
