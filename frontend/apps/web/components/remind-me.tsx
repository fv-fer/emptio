"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import type { SavedSearch } from "@emptio/api";
import { ApiError } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { filtersFromParams, fingerprintOf } from "@/lib/search-filters";
import {
  REMIND_ME, REMIND_ME_ACTIVE, REMIND_ME_ARIA, REMIND_ME_CAP_HINT, REMIND_ME_EDIT, REMIND_ME_ERROR,
  REMIND_ME_SAVING, REMIND_ME_SIGNED_OUT,
  SAVED_SEARCH_DELETE, SAVED_SEARCH_OPEN, SAVED_SEARCH_PAUSE, SAVED_SEARCH_PAUSED, SAVED_SEARCH_RESUME,
} from "@emptio/i18n";

/**
 * "Obavijesti me o novim oglasima" — the button that turns the filters on screen
 * into a standing reminder.
 *
 * Three states, and the third is not a confirmation toast but the state itself:
 *
 *   signed out   → a sign-in link that comes back to this exact search
 *   signed in    → the button; pressing it saves and switches to…
 *   watching     → "Pratimo ovu pretragu · Uredi" with pause and delete
 *
 * The name it saves is generated from the filters the caller is showing
 * (`searchName`), so the account page lists searches a person recognises
 * instead of query strings.
 */
export function RemindMe({
  q,
  current,
  name,
}: {
  q: string;
  /** The /search params on screen: what gets saved, verbatim. */
  current: Record<string, string>;
  /** The generated name ("bicikl · Bicikli · Zagreb"), built by the server
   *  component that has the taxonomy loaded. */
  name: string;
}) {
  const [state, setState] = useState<"loading" | "out" | "ready" | "saved">("loading");
  const [saved, setSaved] = useState<SavedSearch | null>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const filters = filtersFromParams(current);
  const fingerprint = fingerprintOf(q, filters);

  useEffect(() => {
    let alive = true;
    if (!sessionValid()) {
      setState("out");
      return;
    }
    gwClient()
      .savedSearches()
      .then((list) => {
        if (!alive) return;
        const mine = list.find((s) => fingerprintOf(s.q, s.filters) === fingerprint) ?? null;
        setSaved(mine);
        setState(mine ? "saved" : "ready");
      })
      .catch(() => {
        // A list we cannot read is not a reason to hide the button: the POST
        // below is idempotent, so pressing it is safe even if one is already
        // there.
        if (alive) setState("ready");
      });
    return () => { alive = false; };
  }, [fingerprint]);

  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      const created = await gwClient().saveSearch({ name, q, filters });
      setSaved(created);
      setState("saved");
      setOpen(false);
    } catch (e) {
      // 409 is the cap, and the server's sentence says so ("možete pratiti
      // najviše 10 pretraga") — showing it verbatim beats inventing a second
      // wording here.
      const message = e instanceof ApiError && e.serverMessage ? e.serverMessage : REMIND_ME_ERROR;
      setError(message);
    } finally {
      setBusy(false);
    }
  };

  const patch = async (body: { alerts_paused?: boolean }) => {
    if (!saved) return;
    setBusy(true);
    setError(null);
    try {
      setSaved(await gwClient().updateSavedSearch(saved.id, body));
      setOpen(false);
    } catch {
      setError(REMIND_ME_ERROR);
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!saved) return;
    setBusy(true);
    setError(null);
    try {
      await gwClient().deleteSavedSearch(saved.id);
      setSaved(null);
      setState("ready");
      setOpen(false);
    } catch {
      setError(REMIND_ME_ERROR);
    } finally {
      setBusy(false);
    }
  };

  if (state === "loading") return null;

  if (state === "out") {
    const next = "/search?" + new URLSearchParams(current).toString();
    return (
      <span className="remind">
        {/* The filters survive the round trip: /auth returns here. */}
        <Link
          className="btn btn-secondary remind-btn"
          href={"/auth?next=" + encodeURIComponent(next)}
          title={REMIND_ME_SIGNED_OUT}
        >
          <BellIcon />
          {REMIND_ME}
        </Link>
      </span>
    );
  }

  if (state === "saved" && saved) {
    return (
      <span className="remind">
        <span className={"remind-state" + (saved.alerts_paused ? " is-paused" : "")}>
          <BellIcon />
          {saved.alerts_paused ? SAVED_SEARCH_PAUSED : REMIND_ME_ACTIVE}
          <button type="button" className="remind-edit" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
            {REMIND_ME_EDIT}
          </button>
        </span>
        {open ? (
          <span className="remind-menu" role="menu">
            <button type="button" className="btn btn-secondary btn-sm" disabled={busy} onClick={() => patch({ alerts_paused: !saved.alerts_paused })}>
              {saved.alerts_paused ? SAVED_SEARCH_RESUME : SAVED_SEARCH_PAUSE}
            </button>
            <Link className="btn btn-secondary btn-sm" href="/account">{SAVED_SEARCH_OPEN}</Link>
            <button type="button" className="btn btn-danger-ghost btn-sm" disabled={busy} onClick={remove}>
              {SAVED_SEARCH_DELETE}
            </button>
          </span>
        ) : null}
        {error ? <span className="remind-error">{error}</span> : null}
      </span>
    );
  }

  return (
    <span className="remind">
      <button
        type="button"
        className="btn btn-secondary remind-btn"
        aria-label={REMIND_ME_ARIA}
        title={REMIND_ME_ARIA}
        disabled={busy}
        onClick={save}
      >
        <BellIcon />
        {busy ? REMIND_ME_SAVING : REMIND_ME}
      </button>
      {error ? (
        <span className="remind-error">
          {error}
          {/* The cap is the one refusal a person can act on. */}
          {error.includes("10") ? <span className="meta"> {REMIND_ME_CAP_HINT}</span> : null}
        </span>
      ) : null}
    </span>
  );
}

function BellIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
      <path d="M18 8a6 6 0 1 0-12 0c0 6-2 7-2 7h16s-2-1-2-7" />
      <path d="M13.7 20a2 2 0 0 1-3.4 0" />
    </svg>
  );
}
