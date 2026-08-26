"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import type { AuthUser, Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { ListingCard } from "@/components/listing-card";
import {
  ACCOUNT_HEADING, ACCOUNT_MEMBER_SINCE, ACCOUNT_SIGN_IN_EMAIL_ONLY,
  ACCOUNT_SIGN_IN_ROW, ACCOUNT_TYPE_ROW, EDIT_PROFILE, LOADING_PROFILE,
  MY_ADS_BLOCKED_BODY, MY_ADS_BLOCKED_ON_BACKEND, MY_ADS_BLOCKED_TITLE,
  MY_ADS_BLOCKED_TODO, MY_ADS_HEADING, NOT_SIGNED_IN_ON_DEVICE,
  RECENTLY_VIEWED_HEADING, SIGN_IN, SIGN_OUT, VIEWED_EMPTY, VIEWED_SOURCE,
  PERSON_ACCOUNT_LABEL, BUSINESS_ACCOUNT_LABEL,
} from "@emptio/i18n";

export default function AccountPage() {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [signedOut, setSignedOut] = useState(false);
  const [viewed, setViewed] = useState<Listing[]>([]);

  useEffect(() => {
    const gw = gwClient();
    gw.me().then((u) => {
      setUser(u);
      gw.viewed().then(async (ids) => {
        const bodies = await Promise.all(ids.slice(0, 8).map((id) => gw.listing(id).catch(() => null)));
        setViewed(bodies.filter((b): b is Listing => b !== null));
      }).catch(() => setViewed([]));
    }).catch(() => setSignedOut(true));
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

  function signOut() {
    localStorage.removeItem("emptio.access");
    localStorage.removeItem("emptio.refresh");
    localStorage.removeItem("emptio.name");
    window.dispatchEvent(new Event("emptio:auth"));
    setSignedOut(true);
  }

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
          <button className="btn btn-secondary" type="button" onClick={() => { /* profile editing is not wired to the backend */ }}>{EDIT_PROFILE}</button>
          <button className="btn btn-danger-ghost" type="button" onClick={signOut}>{SIGN_OUT}</button>
        </aside>

        <div style={{ minWidth: 0, display: "grid", gap: "var(--gap-xl)" }}>
          <section aria-label={MY_ADS_HEADING}>
            <div className="rail-head">
              <h2>{MY_ADS_HEADING}</h2>
              <span className="meta">{MY_ADS_BLOCKED_ON_BACKEND}</span>
            </div>
            <div className="gap-card">
              <svg width="26" height="26" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" style={{ color: "var(--muted)", flex: "none", marginTop: 2 }}><circle cx="12" cy="12" r="9" /><path d="M12 8v5M12 16.5v.01" /></svg>
              <div>
                <h3>{MY_ADS_BLOCKED_TITLE}</h3>
                <p style={{ margin: "6px 0 0", fontSize: 14.5, color: "var(--muted)" }}>{MY_ADS_BLOCKED_BODY}</p>
                <p className="meta" style={{ marginTop: 8 }}>{MY_ADS_BLOCKED_TODO}</p>
              </div>
            </div>
          </section>

          <section aria-label={RECENTLY_VIEWED_HEADING}>
            <div className="rail-head">
              <div><span className="meta">{VIEWED_SOURCE}</span><h2>{RECENTLY_VIEWED_HEADING}</h2></div>
            </div>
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
