"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import type { AuthUser } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { ACCOUNT_TYPE_PREFIX, LOADING_PROFILE, NOT_SIGNED_IN_ON_DEVICE, SIGN_IN, SIGN_OUT } from "@emptio/i18n";

export default function AccountPage() {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [signedOut, setSignedOut] = useState(false);

  useEffect(() => {
    gwClient().me().then(setUser).catch(() => setSignedOut(true));
  }, []);

  if (signedOut) {
    return (
      <div className="mx-auto max-w-md rounded-lg border border-dashed border-bdr p-10 text-center">
        <p className="text-muted">{NOT_SIGNED_IN_ON_DEVICE}</p>
        <Link href="/auth" className="mt-4 inline-block rounded-full bg-accent px-6 py-3 font-semibold text-white hover:bg-accent-strong">{SIGN_IN}</Link>
      </div>
    );
  }
  if (!user) return <p className="text-center text-muted">{LOADING_PROFILE}</p>;

  function signOut() {
    localStorage.removeItem("emptio.access");
    localStorage.removeItem("emptio.refresh");
    setSignedOut(true);
  }

  return (
    <div className="mx-auto max-w-md space-y-4 rounded-lg border border-bdr bg-white p-8 text-center">
      <div className="mx-auto grid h-16 w-16 place-items-center rounded-full bg-gradient-to-br from-accent to-sun text-xl font-bold text-white">
        {(user.name ?? user.email ?? "?").slice(0, 1).toUpperCase()}
      </div>
      <h1 className="font-display text-2xl font-extrabold">{user.name ?? user.email}</h1>
      <p className="font-mono text-xs uppercase tracking-wide text-muted">{ACCOUNT_TYPE_PREFIX}{user.account_type}</p>
      <button onClick={signOut} className="rounded-full border border-bdr px-5 py-2.5 text-sm font-semibold hover:border-danger hover:text-danger">{SIGN_OUT}</button>
    </div>
  );
}
