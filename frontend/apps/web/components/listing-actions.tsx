"use client";

import { useEffect, useState } from "react";
import { ApiError } from "@emptio/api";
import type { Listing, ListingState } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  ACTION_FAILED, CONFIRM_REMOVE, DURATION_LABEL_30, DURATION_LABEL_60,
  DURATION_LABEL_90, DURATION_LABEL_UNLIMITED, daysLabel, EDIT_LISTING, MARK_SOLD,
  PAUSE_1D, PAUSE_3D, PAUSE_7D, PAUSE_HINT, PAUSE_LISTING, REMOVAL_QUOTA_LEFT,
  REMOVE_LISTING, RENEW_LISTING, RESUME_LISTING,
} from "@emptio/i18n";
import type { RemovalQuota } from "@emptio/api";

/** The duration choices offered when republishing, in tier order. The
 *  listing's own tier is preselected — "Objavi ponovno" is usually "same
 *  again" — and unlimited is spelled out because `0` would be meaningless to
 *  a seller. */
const REPUBLISH_TIERS: { days: number; label: string }[] = [
  { days: 30, label: DURATION_LABEL_30 },
  { days: 60, label: DURATION_LABEL_60 },
  { days: 90, label: DURATION_LABEL_90 },
  { days: 0, label: DURATION_LABEL_UNLIMITED },
];

/** The per-listing action menu in "Moji oglasi".
 *
 * Every button here is offered only when the server would accept it — a
 * disabled button that explains itself beats a 409 the seller cannot read.
 * Two states deliberately offer NOTHING: `removed` (the seller said take it
 * down, so the UI does not offer to undo it — the server refuses anyway) and
 * `suspended` (a moderator is deciding; the row shows the reason instead).
 *
 * Every action disables itself while in flight: the gateway allows 100
 * requests a minute, and a double "Objavi ponovno" would extend the deadline
 * twice. */
export function ListingActions({
  listing, onChanged, onEdit, onSold, quota,
}: {
  listing: Listing;
  onChanged: (updated: Listing) => void;
  onEdit: () => void;
  /** "Označi prodano" opens the who-bought-it dialog: naming the buyer is what
   *  lets them confirm the sale, and a confirmation is what the seller earns. */
  onSold: () => void;
  /** Take-downs left this month, shown next to the remove button so the
   *  five-a-month rule is visible rather than a surprise. */
  quota?: RemovalQuota | null;
}) {
  const [busy, setBusy] = useState(false);
  const [menu, setMenu] = useState<null | "pause" | "renew">(null);
  const [error, setError] = useState<string | null>(null);
  const state = listing.state ?? listing.status ?? "active";

  // Escape closes whichever picker is open, like every other layer in the app.
  useEffect(() => {
    if (!menu) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setMenu(null); };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [menu]);

  // A sold listing is finished: no actions at all, and nothing to explain. It
  // leaves the board by itself, and offering "ukloni" would invite sellers to
  // erase the record of a sale a buyer just confirmed.
  //
  // This return sits BELOW every hook deliberately. The same row keeps this
  // component mounted across its state change, so returning before the effect
  // would render one hook fewer than the previous pass and React would throw
  // (#300 "rendered fewer hooks than expected") — which is exactly what used to
  // happen the moment a seller marked something sold: the whole account page
  // collapsed into "Application error: a client-side exception has occurred".
  if (state === "sold") return null;

  async function run(fn: () => Promise<Listing>) {
    if (busy) return;
    setBusy(true);
    setError(null);
    setMenu(null);
    try {
      onChanged(await fn());
    } catch (e) {
      // The service's own sentence when it sent one (a state conflict), the
      // generic line otherwise.
      setError((e instanceof ApiError && e.serverMessage) || ACTION_FAILED);
    } finally {
      setBusy(false);
    }
  }

  const setStatus = (status: ListingState, days?: number) =>
    run(() => gwClient().setListingStatus(listing.id, status, days));

  // The remove button counts itself and reports the limit in the same breath:
  // nothing here tries to hide that a take-down is rationed.
  const remove = () => {
    const left = quota ? ` (${REMOVAL_QUOTA_LEFT} ${quota.remaining}/${quota.limit})` : "";
    if (window.confirm(CONFIRM_REMOVE + left)) void setStatus("removed");
  };

  const button = (
    label: string, onClick: () => void, opts: { primary?: boolean; danger?: boolean; disabled?: boolean } = {},
  ) => (
    <button
      type="button"
      className={"btn btn-xs " + (opts.primary ? "btn-primary" : opts.danger ? "btn-danger-ghost" : "btn-secondary")}
      onClick={onClick}
      disabled={busy || opts.disabled}
    >
      {label}
    </button>
  );

  return (
    <div className="myad-actions">
      <div className="myad-actions-row">
        {state === "active" && (
          <>
            {button(EDIT_LISTING, onEdit)}
            {button(MARK_SOLD, onSold)}
            {button(PAUSE_LISTING, () => setMenu(menu === "pause" ? null : "pause"))}
            {button(REMOVE_LISTING, remove, { danger: true })}
          </>
        )}
        {state === "paused" && (
          <>
            {button(RESUME_LISTING, () => setStatus("active"))}
            {button(EDIT_LISTING, onEdit)}
            {button(MARK_SOLD, onSold)}
            {button(REMOVE_LISTING, remove, { danger: true })}
          </>
        )}
        {state === "expired" && (
          <>
            {button(RENEW_LISTING, () => setMenu(menu === "renew" ? null : "renew"), { primary: true })}
            {button(REMOVE_LISTING, remove, { danger: true })}
          </>
        )}
      </div>

      {menu === "pause" && (
        <div className="myad-menu" role="group" aria-label={PAUSE_LISTING}>
          {[1, 3, 7].map((days, i) => (
            <button key={days} type="button" className="btn btn-xs btn-secondary" disabled={busy}
              onClick={() => setStatus("paused", days)}>
              {[PAUSE_1D, PAUSE_3D, PAUSE_7D][i]}
            </button>
          ))}
          <span className="meta">{PAUSE_HINT}</span>
        </div>
      )}

      {menu === "renew" && (
        <div className="myad-menu" role="group" aria-label={RENEW_LISTING}>
          {REPUBLISH_TIERS.map((t) => (
            <button key={t.days} type="button"
              className={"btn btn-xs " + (t.days === (listing.duration_days ?? 30) ? "btn-primary" : "btn-secondary")}
              disabled={busy}
              onClick={() => run(() => gwClient().renewListing(listing.id, t.days))}>
              {t.label}
            </button>
          ))}
          <span className="meta">
            {listing.duration_days != null ? daysLabel(listing.duration_days) : DURATION_LABEL_UNLIMITED}
          </span>
        </div>
      )}

      {error ? <p className="form-error" role="alert">{error}</p> : null}
    </div>
  );
}
