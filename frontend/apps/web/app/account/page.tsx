"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import type { AuthUser, Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { signOut } from "@/lib/auth";
import { ListingCard } from "@/components/listing-card";
import { MyAds } from "@/components/my-ads";
import { SavedSearches } from "@/components/saved-searches";
import {
  ACCOUNT_HEADING, ACCOUNT_MEMBER_SINCE, ACCOUNT_SIGN_IN_EMAIL_ONLY,
  ACCOUNT_SIGN_IN_ROW, ACCOUNT_TYPE_ROW, EDIT_PROFILE, LOADING_PROFILE,
  NOT_SIGNED_IN_ON_DEVICE,
  RECENTLY_VIEWED_HEADING, SIGN_IN, SIGN_OUT, VIEWED_EMPTY,
  PERSON_ACCOUNT_LABEL, BUSINESS_ACCOUNT_LABEL,
} from "@emptio/i18n";

export default function AccountPage() {
  const router = useRouter();
  const [user, setUser] = useState<AuthUser | null>(null);
  const [signedOut, setSignedOut] = useState(false);
  const [viewed, setViewed] = useState<Listing[]>([]);

  useEffect(() => {
    let alive = true;
    const gw = gwClient();
    (async () => {
      try {
        const u = await gw.me();
        if (!alive) return;
        setUser(u);
        try {
          // ?full=1 resolves the ids to cards in one bounded index query.
          // Before it, this page fetched each listing by id — eight requests
          // for one row, and the row rendered in whatever order they arrived.
          const items = await gw.viewedFull(8);
          if (alive) setViewed(items);
        } catch {
          if (alive) setViewed([]);
        }
      } catch {
        if (alive) setSignedOut(true);
      }
    })();
    return () => { alive = false; };
  }, []);

  if (signedOut) {
    return (
      <div className="mx-auto max-w-md rounded-xl border border-dashed border-bdr p-10 text-center" style={{ marginTop: 40 }}>
        <p className="lead" style={{ margin: "0 auto 22px" }}>{NOT_SIGNED_IN_ON_DEVICE}</p>
        <Link href="/auth" className="btn btn-primary">{SIGN_IN}</Link>
      </div>
    );
  }
  if (!user) return <p className="text-center text-muted" style={{ marginTop: 40 }}>{LOADING_PROFILE}</p>;

  const initials = (user.name ?? user.email ?? "?").split(/\s+/).map((p) => p[0] ?? "").join("").slice(0, 2).toUpperCase();

  return (
    <div className="section">
      <h1 style={{ marginBottom: 24 }}>{ACCOUNT_HEADING}</h1>
      <div className="account-grid">
        <aside className="profile-card" aria-label="Sažetak profila">
          <div className="row" style={{ gap: 16 }}>
            <span className="big-avatar">{initials}</span>
            <div>
              <h3 style={{ fontSize: 17 }}>{user.name ?? user.email}</h3>
              <p className="meta" style={{ marginTop: 3 }}>{user.email}</p>
            </div>
          </div>
          <dl style={{ margin: "4px 0 0" }}>
            <div className="p-meta-line"><dt>{ACCOUNT_TYPE_ROW}</dt><dd>{user.account_type === "business" ? BUSINESS_ACCOUNT_LABEL : PERSON_ACCOUNT_LABEL}</dd></div>
            {user.created_at ? <div className="p-meta-line"><dt>{ACCOUNT_MEMBER_SINCE}</dt><dd className="num">{new Date(user.created_at).getFullYear()}</dd></div> : null}
            <div className="p-meta-line"><dt>{ACCOUNT_SIGN_IN_ROW}</dt><dd>{ACCOUNT_SIGN_IN_EMAIL_ONLY}</dd></div>
          </dl>
          {/* The profile button finally does something: /account/settings is
              where the phone, the show-phone switch, the password and the
              connected sign-in accounts live. */}
          <Link href="/account/settings" className="btn btn-secondary">{EDIT_PROFILE}</Link>
          <button className="btn btn-danger-ghost" type="button" onClick={() => { signOut(); router.replace("/"); }}>{SIGN_OUT}</button>
        </aside>

        <div style={{ minWidth: 0, display: "grid", gap: "var(--gap-xl)" }}>
          {/* The seller's own ads with unique-view counts — only the owner
              ever sees these counters — and, on a sold one, whether the buyer
              has confirmed the purchase. A confirmed sale is part of the
              listing it happened on, not a separate list. */}
          <MyAds />

          {/* The reminders somebody set, under their own ads: pausing one is
              where a person looks for it, and a separate page for four rows
              would need its own navigation. */}
          <SavedSearches />

          <section aria-label={RECENTLY_VIEWED_HEADING}>
            <h2 style={{ marginBottom: 14 }}>{RECENTLY_VIEWED_HEADING}</h2>
            {viewed.length === 0 ? (
              <p className="rounded-xl border border-dashed border-bdr p-8 text-center text-muted">{VIEWED_EMPTY}</p>
            ) : (
              <div className="grid-rail">{viewed.map((l) => <ListingCard key={l.id} listing={l} />)}</div>
            )}
          </section>
        </div>
      </div>
    </div>
  );
}
