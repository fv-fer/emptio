import type { ListingState } from "@emptio/api";
import {
  LISTING_EXPIRED_TITLE, LISTING_PAUSED_TITLE, LISTING_REMOVED_TITLE,
  LISTING_RESERVED_TITLE, LISTING_SUSPENDED_TITLE, RESERVED_UNTIL, SUSPENDED_REASON,
  formatDateShort,
} from "@emptio/i18n";

/** The banner a listing gets when it is not simply on offer.
 *
 * A dead link that says "Oglas je istekao 3. rujna" is worth more than a 404:
 * the buyer learns the ad was real and is gone. The state is the SERVER's
 * (`state`, derived per read), so this can never disagree with search.
 *
 * Two hidden states, two different sentences on purpose: a paused ad is the
 * seller's own holiday (and NO return date is shown — that is the seller's
 * business), a suspended one is a moderator's review that only a decision
 * ends. */
export function ListingStateBanner({
  state, since, reason,
}: {
  state: ListingState;
  /** `expires_at` for expired, `suspended_at` for suspended, `reserved_until`
   *  for reserved. */
  since?: string | null;
  reason?: string | null;
}) {
  if (state === "active" || state === "sold") return null;

  const titles: Partial<Record<ListingState, string>> = {
    expired: LISTING_EXPIRED_TITLE,
    paused: LISTING_PAUSED_TITLE,
    suspended: LISTING_SUSPENDED_TITLE,
    removed: LISTING_REMOVED_TITLE,
    reserved: LISTING_RESERVED_TITLE,
  };
  const date = formatDateShort(since);

  return (
    <div className={"state-banner tone-" + state} role="status">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <circle cx="12" cy="12" r="9" />
        <path d="M12 8v5" />
        <circle cx="12" cy="16.2" r="0.9" fill="currentColor" stroke="none" />
      </svg>
      <div>
        <strong>{titles[state]}</strong>
        {/* A hold's date says what it MEANS ("Rezervirano do 3. 3. 2026.") rather
            than sitting there as a bare date: this banner is also what a
            signed-out visitor sees, and they have no panel to explain it. */}
        {date ? <p className="meta">{state === "reserved" ? `${RESERVED_UNTIL} ${date}` : date}</p> : null}
        {state === "suspended" && reason ? (
          <p className="meta">{SUSPENDED_REASON}: {reason}</p>
        ) : null}
      </div>
    </div>
  );
}
