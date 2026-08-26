"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { gwClient } from "@/lib/gateway";
import { MESSAGE_SELLER_BUTTON, OPENING_STATUS } from "@emptio/i18n";

export function MessageSeller({ listingId }: { listingId: string }) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);

  async function open() {
    setBusy(true);
    try {
      const conv = await gwClient().createConversation({ listing_id: listingId });
      router.push("/messages?c=" + conv.id);
    } finally {
      setBusy(false);
    }
  }

  return (
    <button onClick={open} disabled={busy} className="btn-primary">
      {busy ? OPENING_STATUS : MESSAGE_SELLER_BUTTON}
    </button>
  );
}
