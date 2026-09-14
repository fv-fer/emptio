"use client";

import { useEffect, useState } from "react";
import { ApiError } from "@emptio/api";
import type { ReportReason } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import { currentUserId } from "@/lib/auth";
import {
  REPORT_CANCEL, REPORT_DIALOG_HINT, REPORT_DIALOG_TITLE, REPORT_LISTING,
  REPORT_NOTE_LABEL, REPORT_NOTE_PLACEHOLDER, REPORT_REASON_COUNTERFEIT,
  REPORT_REASON_FRAUD, REPORT_REASON_OTHER, REPORT_REASON_PROHIBITED, REPORT_REPORTED,
  REPORT_CLOSE, REPORT_SENT, REPORT_SIGN_IN_CTA, REPORT_SIGN_IN_HINT, REPORT_SUBMIT,
  SOMETHING_WENT_WRONG,
} from "@emptio/i18n";

/** The four reasons, in the order a person reads them: the two that mean "this
 *  is a crime", then the one that means "this may not be sold here", then the
 *  open door. The wire values are the database's enum; only the labels live
 *  here. */
const REASONS: { value: ReportReason; label: string }[] = [
  { value: "fraud", label: REPORT_REASON_FRAUD },
  { value: "counterfeit", label: REPORT_REASON_COUNTERFEIT },
  { value: "prohibited", label: REPORT_REASON_PROHIBITED },
  { value: "other", label: REPORT_REASON_OTHER },
];

const NOTE_MAX = 500;

/** "Prijavi oglas" for a listing, and the dialog behind it.
 *
 * Three rules the component follows, each of which the server also enforces —
 * this side exists only so nobody has to be told no:
 *   - you cannot report your own listing, so the seller sees nothing;
 *   - one report per person per listing, so an already-reported ad shows the
 *     state instead of a button whose only answer would be 409;
 *   - a report asks a human to look; it is not a delete button, and the dialog
 *     says so rather than letting somebody believe they just removed an ad.
 *
 * Signing in first is a real requirement (the endpoint is authenticated), and
 * whoever opens this has just decided something is wrong: the dialog explains
 * that and links to /auth instead of the button quietly doing nothing. */
export function ReportListing({ listingId, sellerId }: {
  listingId: string;
  /** The listing's seller: their own ad offers no report button. */
  sellerId?: string;
}) {
  const [state, setState] = useState<"loading" | "signed-out" | "mine" | "open" | "reported">("loading");
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState<ReportReason | "">("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Whether this person may report, and whether they already have. The id comes
  // out of the token (a display decision — the service refuses a self-report
  // whatever this renders); the "already reported" half is a server question, so
  // it is asked here, where the session lives. The listing page is a SERVER
  // component and its read carries no viewer token, which is why this is not a
  // flag on the listing payload.
  useEffect(() => {
    if (typeof window === "undefined") return;
    let alive = true;
    const me = currentUserId();
    if (!me) {
      setState("signed-out");
      return;
    }
    if (sellerId && me === sellerId) {
      setState("mine");
      return;
    }
    gwClient()
      .myReport(listingId)
      .then((r) => { if (alive) setState(r.reported ? "reported" : "open"); })
      // A hiccup must not hide the button: the worst case is a 409 the dialog
      // shows verbatim, which is still better than no way to report at all.
      .catch(() => { if (alive) setState("open"); });
    return () => { alive = false; };
  }, [listingId, sellerId]);

  // Escape closes the layer, like every other dialog in the app.
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  async function submit() {
    if (reason === "") return;
    setBusy(true);
    setError(null);
    try {
      await gwClient().reportListing(listingId, reason, note.trim() || undefined);
      // The confirmation stays in the dialog: a person who has just reported a
      // scam should not have to guess whether it went anywhere.
      setDone(true);
      setState("reported");
    } catch (e) {
      // The service's own sentence when it sent one (a duplicate, your own
      // listing, a note that is too long), the generic line otherwise.
      setError((e instanceof ApiError && e.serverMessage) || SOMETHING_WENT_WRONG);
    } finally {
      setBusy(false);
    }
  }

  // The seller sees nothing, an already-reported ad shows the state, and while
  // the answer is in flight the button is simply absent (it would have to change
  // its meaning a moment later).
  if (state === "mine") return null;
  if (state === "reported" && !open) {
    return <p className="meta report-done" role="status">{REPORT_REPORTED}</p>;
  }
  if (state === "loading") return null;

  return (
    <>
      {/* Deliberately NOT `.btn`: a report is a footnote on the page, not one of
          its actions, and the app's blue belongs to things you are meant to
          press. This is a quiet line that turns red when you reach for it. */}
      <button type="button" className="report-btn" onClick={() => setOpen(true)}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
          <path d="M12 3.5 21 20H3z" /><path d="M12 10v4.5" /><circle cx="12" cy="17.3" r="0.9" fill="currentColor" stroke="none" />
        </svg>
        {REPORT_LISTING}
      </button>

      {open ? (
        <div className="modal-backdrop open" role="presentation" onClick={() => setOpen(false)}>
          <div className="modal" role="dialog" aria-modal="true"
               aria-label={REPORT_DIALOG_TITLE} onClick={(e) => e.stopPropagation()}>
            <h3 style={{ fontSize: 17, marginBottom: 6 }}>{REPORT_DIALOG_TITLE}</h3>

            {done ? (
              <p className="report-sent" role="status">{REPORT_SENT}</p>
            ) : (
              <>
                <p className="meta" style={{ marginBottom: 14 }}>{REPORT_DIALOG_HINT}</p>

                {state === "signed-out" ? (
                  <div>
                    <p className="meta" style={{ marginBottom: 12 }}>{REPORT_SIGN_IN_HINT}</p>
                    <a className="btn btn-primary btn-block" href={"/auth?next=/listing/" + listingId}>
                      {REPORT_SIGN_IN_CTA}
                    </a>
                  </div>
                ) : (
                  <>
                    <div className="report-reasons" role="radiogroup" aria-label={REPORT_DIALOG_TITLE}>
                      {REASONS.map((r) => (
                        <label key={r.value} className={"sale-option" + (reason === r.value ? " sel" : "")}>
                          <input type="radio" name="report-reason" checked={reason === r.value}
                                 onChange={() => setReason(r.value)} />
                          <span className="sale-name">{r.label}</span>
                        </label>
                      ))}
                    </div>

                    <label className="report-note">
                      <span className="meta">{REPORT_NOTE_LABEL}</span>
                      <textarea className="textarea" rows={3} maxLength={NOTE_MAX} value={note}
                                placeholder={REPORT_NOTE_PLACEHOLDER}
                                onChange={(e) => setNote(e.target.value)} />
                      <span className="meta num">{note.length}/{NOTE_MAX}</span>
                    </label>
                  </>
                )}
              </>
            )}

            {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}

            <div className="modal-actions">
              <button type="button" className="btn btn-secondary" onClick={() => setOpen(false)} disabled={busy}>
                {done ? REPORT_CLOSE : REPORT_CANCEL}
              </button>
              {done ? null : (
                <button type="button" className="btn report-submit" disabled={busy || state === "signed-out" || reason === ""}
                        onClick={() => void submit()}>
                  {busy ? "…" : REPORT_SUBMIT}
                </button>
              )}
            </div>
          </div>
        </div>
      ) : null}
    </>
  );
}
