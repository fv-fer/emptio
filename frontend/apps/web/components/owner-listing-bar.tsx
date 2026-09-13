"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { OWN_LISTING_BAR, OWN_LISTING_EDIT, RENEW_LISTING, SETTINGS_LINK } from "@emptio/i18n";

/**
 * A small bar that turns the listing page into a shortcut for its own owner.
 *
 * The detail page is a server component with no session, so this is a client
 * component that compares the signed-in user with the listing's seller and
 * renders nothing for anybody else. It shows only the two actions that make
 * sense from here — a full edit lives in "Moji oglasi", where a `409` has a
 * dialog to render in.
 */
export function OwnerListingBar({ sellerId, state }: { sellerId?: string; state: string }) {
  const [mine, setMine] = useState(false);

  useEffect(() => {
    if (!sellerId || !sessionValid()) return;
    let alive = true;
    gwClient()
      .me()
      .then((u) => { if (alive) setMine(u.id === sellerId); })
      .catch(() => { /* signed out or expired: no bar */ });
    return () => { alive = false; };
  }, [sellerId]);

  if (!mine) return null;

  return (
    <div className="owner-bar">
      <strong style={{ fontSize: 14 }}>{OWN_LISTING_BAR}</strong>
      {state === "expired" ? (
        <Link href="/account" className="btn btn-xs btn-primary">{RENEW_LISTING}</Link>
      ) : null}
      <Link href="/account" className="btn btn-xs btn-secondary">{OWN_LISTING_EDIT}</Link>
      <span className="meta">
        <Link href="/account/settings" className="underline">{SETTINGS_LINK}</Link>
      </span>
    </div>
  );
}
