"use client";

import { useEffect, useRef, useState } from "react";
import { ApiError } from "@emptio/api";
import type { Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  CURRENCY_SYMBOL, EDIT_CANCEL, EDIT_CONFLICT, EDIT_DESCRIPTION_LABEL, EDIT_LISTING,
  EDIT_PRICE_LABEL, EDIT_SAVE, SOMETHING_WENT_WRONG,
} from "@emptio/i18n";

/** The quick-edit dialog: price and description, and nothing else.
 *
 * That is not a limitation of this component — the SERVER refuses any other
 * change to a published listing (409), because swapping the title, category or
 * photos of an ad other people have already viewed is bait-and-switch, and the
 * buyers pay for it. The dialog simply offers the two fields that may change and
 * shows the server's own sentence when a conflict comes back (identical values
 * are accepted as a no-op, so a retry is harmless). */
export function EditListingDialog({
  listing, onClose, onSaved,
}: {
  listing: Listing;
  onClose: () => void;
  onSaved: (updated: Listing) => void;
}) {
  const [price, setPrice] = useState(((listing.price_cents ?? 0) / 100).toFixed(2));
  const [description, setDescription] = useState(listing.description ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const dialogRef = useRef<HTMLDivElement>(null);

  // Focus the first field on open and close on Escape: this is a modal, and a
  // modal that traps neither focus nor the keyboard is a trap for the user.
  useEffect(() => {
    dialogRef.current?.querySelector<HTMLElement>("input, textarea")?.focus();
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);

  async function save() {
    setBusy(true);
    setError(null);
    const cents = Math.round(Number(price.replace(",", ".")) * 100);
    if (!Number.isFinite(cents) || cents <= 0) {
      setError(SOMETHING_WENT_WRONG);
      setBusy(false);
      return;
    }
    try {
      // Only the two keys are sent: a partial PATCH leaves everything else
      // alone, which is what makes "price and description" enforceable.
      const updated = await gwClient().editListing(listing.id, {
        price_cents: cents,
        description,
      });
      onSaved(updated);
    } catch (e) {
      // 409 carries the service's Croatian sentence; anything else is a
      // generic failure (the button stays enabled so a retry is possible).
      const msg = e instanceof ApiError ? e.serverMessage : undefined;
      setError(msg ?? (e instanceof ApiError && e.status === 409 ? EDIT_CONFLICT : SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="modal-backdrop open" role="presentation" onClick={onClose}>
      <div
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-label={EDIT_LISTING}
        ref={dialogRef}
        onClick={(e) => e.stopPropagation()}
      >
        <h3 style={{ fontSize: 17, marginBottom: 14 }}>{EDIT_LISTING}</h3>

        <div className="field">
          <label htmlFor="edit-price">{EDIT_PRICE_LABEL}</label>
          <input
            id="edit-price"
            className="input"
            type="text"
            inputMode="decimal"
            value={price}
            onChange={(e) => setPrice(e.target.value)}
            disabled={busy}
          />
        </div>

        <div className="field">
          <label htmlFor="edit-description">{EDIT_DESCRIPTION_LABEL}</label>
          <textarea
            id="edit-description"
            className="input"
            rows={5}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            disabled={busy}
          />
        </div>

        {error ? <p className="form-error show" role="alert">{error}</p> : null}

        <div className="modal-actions">
          <button type="button" className="btn btn-secondary" onClick={onClose} disabled={busy}>
            {EDIT_CANCEL}
          </button>
          <button type="button" className="btn btn-primary" onClick={save} disabled={busy}>
            {busy ? "…" : EDIT_SAVE}
          </button>
        </div>
        <p className="meta" style={{ marginTop: 10 }}>
          {listing.price_cents != null
            ? `${(listing.price_cents / 100).toFixed(2)} ${CURRENCY_SYMBOL} → ${price} ${CURRENCY_SYMBOL}`
            : null}
        </p>
      </div>
    </div>
  );
}
