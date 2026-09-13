"use client";

import { useEffect, useState } from "react";
import { ApiError } from "@emptio/api";
import type { Conversation, Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  SALE_DIALOG_TITLE, SALE_DIALOG_HINT, SALE_OTHER, SALE_OTHER_HINT,
  SALE_CONFIRM, SALE_CANCEL, SALE_NO_CONTACTS, SALE_MESSAGE_TEMPLATE,
  SOMETHING_WENT_WRONG, LOADING,
} from "@emptio/i18n";

/** Who did you sell it to?
 *
 * Marking a listing sold asks the question the marketplace actually needs
 * answered: the seller picks one of the people who messaged them about it, or
 * says "somebody else". Picking a person sends them a chat message asking them
 * to confirm the transaction — and their confirmation (nobody else can give it)
 * is what puts a verified sale on the seller's name.
 *
 * The list comes from the seller's own conversations for this listing: the
 * listings service does not know about chats and does not need to.
 */
export function SoldDialog({
  listing, onClose, onSold,
}: {
  listing: Listing;
  onClose: () => void;
  /** Called with the sold listing AND the conversation the confirmation
   *  message went to (absent when the seller picked "somebody else"). */
  onSold: (updated: Listing, notifiedConversationID?: string) => void;
}) {
  const [contacts, setContacts] = useState<Conversation[] | null>(null);
  const [names, setNames] = useState<Record<string, string>>({});
  const [choice, setChoice] = useState<string>(""); // a buyer id, or "" for other
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const all = await gwClient().conversations();
        const forListing = all.filter((c) => c.listing_id === listing.id && c.buyer_id);
        if (!alive) return;
        setContacts(forListing);
        // Names are a nicety, not a requirement: a buyer whose profile cannot
        // be read still appears (as an id), because the seller knows who they
        // were talking to.
        const entries = await Promise.all(forListing.map(async (c) => {
          try {
            const p = await gwClient().sellerProfile(c.buyer_id as string);
            return [c.buyer_id as string, p.name ?? ""] as const;
          } catch {
            return [c.buyer_id as string, ""] as const;
          }
        }));
        if (alive) setNames(Object.fromEntries(entries));
      } catch {
        if (alive) setContacts([]);
      }
    })();
    return () => { alive = false; };
  }, [listing.id]);

  async function submit() {
    setBusy(true);
    setError(null);
    try {
      const gw = gwClient();
      const buyerId = choice || undefined;
      const sold = await gw.saleListing(listing.id, buyerId);
      if (buyerId) {
        const conversation = (contacts ?? []).find((c) => c.buyer_id === buyerId);
        if (conversation) {
          // The buyer is asked in the chat, where they already are — and where
          // the confirmation button lives.
          try {
            await gw.sendSaleConfirmation(
              conversation.id, listing.id,
              SALE_MESSAGE_TEMPLATE.replace("{title}", listing.title),
            );
          } catch {
            // The listing IS sold; the message is a courtesy on top. Report the
            // failure in the dialog instead of pretending the sale did not happen.
            setError(SOMETHING_WENT_WRONG);
          }
          onSold(sold, conversation.id);
          return;
        }
      }
      onSold(sold);
    } catch (e) {
      setError((e instanceof ApiError && e.serverMessage) || SOMETHING_WENT_WRONG);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="modal-backdrop open" role="presentation" onClick={onClose}>
      <div className="modal" role="dialog" aria-modal="true" aria-label={SALE_DIALOG_TITLE} onClick={(e) => e.stopPropagation()}>
        <h3 style={{ fontSize: 17, marginBottom: 6 }}>{SALE_DIALOG_TITLE}</h3>
        <p className="meta" style={{ marginBottom: 14 }}>{SALE_DIALOG_HINT}</p>

        {contacts === null ? (
          <p className="meta">{LOADING}</p>
        ) : (
          <div className="sale-list" role="radiogroup" aria-label={SALE_DIALOG_TITLE}>
            {contacts.length === 0 ? <p className="meta">{SALE_NO_CONTACTS}</p> : null}
            {contacts.map((c) => {
              const id = c.buyer_id as string;
              const label = names[id] || id.slice(0, 8);
              return (
                <label key={c.id} className={"sale-option" + (choice === id ? " sel" : "")}>
                  <input type="radio" name="buyer" checked={choice === id} onChange={() => setChoice(id)} />
                  <span className="sale-name">{label}</span>
                </label>
              );
            })}
            {/* "Somebody else" is a real answer: plenty of sales happen on the
                phone or in person, and pretending otherwise would make sellers
                lie to the form. */}
            <label className={"sale-option" + (choice === "" ? " sel" : "")}>
              <input type="radio" name="buyer" checked={choice === ""} onChange={() => setChoice("")} />
              <span className="sale-name">{SALE_OTHER}</span>
              <span className="meta">{SALE_OTHER_HINT}</span>
            </label>
          </div>
        )}

        {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}

        <div className="modal-actions">
          <button type="button" className="btn btn-secondary" onClick={onClose} disabled={busy}>{SALE_CANCEL}</button>
          <button type="button" className="btn btn-primary" onClick={() => void submit()} disabled={busy || contacts === null}>
            {busy ? "…" : SALE_CONFIRM}
          </button>
        </div>
      </div>
    </div>
  );
}
