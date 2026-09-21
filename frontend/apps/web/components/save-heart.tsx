"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { ApiError } from "@emptio/api";
import type { Listing, ListingState } from "@emptio/api";
import { useSavedListings } from "@/components/saved-listings";
import { SAVE_CAP_HINT, SAVE_ERROR, SAVE_LISTING_ADD, SAVE_LISTING_REMOVE, SAVED_TIMES_MANY, SAVED_TIMES_ONE } from "@emptio/i18n";

/** The heart on a card, and on the listing page — with how many people have
 *  saved the listing beside it.
 *
 * Three rules, all of them about not lying to the person who pressed it:
 *
 *  - signed out, it does not silently do nothing — it routes to /auth with a
 *    return path, the way messaging does;
 *  - the fill is optimistic and the rollback is real: a failed call puts the
 *    heart back and says so;
 *  - sold and reserved cards keep theirs. Saving a reserved listing is exactly
 *    how somebody says "tell me when it is free", so removing the control there
 *    would remove the only way to say it.
 *
 * The NUMBER is not the viewer's: it is how many people have saved this listing,
 * the same for everybody, and it is why a signed-out visitor sees it too. It is
 * drawn only once it is known — under a heart, an empty pill would read as "0
 * people want this" while the answer is still on its way — and only when it is
 * above zero, because "0" beside a fresh listing is an accusation, not
 * information. */
export function SaveHeart({
  listing,
  returnPath,
  className = "lcard-save",
  onUnsaved,
}: {
  listing: Pick<Listing, "id" | "state" | "status" | "title">;
  /** Where to come back to after signing in. */
  returnPath?: string;
  className?: string;
  /** Called AFTER a successful un-save, which is what the saved page needs: it
   *  drops the row then and there, so the heart is the only "remove" the page
   *  has (no second button repeating the same action). It is deliberately not
   *  called on the optimistic step — a failed call rolls the heart back, and a
   *  row that had already vanished could not be rolled back with it. */
  onUnsaved?: (listingId: string) => void;
}) {
  const router = useRouter();
  const { has, count, toggle, busy, signedIn, load } = useSavedListings();
  const [error, setError] = useState("");

  // The heart is what needs the answer, so the HEART announces the id: the
  // provider coalesces every announcement of one render into a single request
  // for the hearts and a single one for the counts. (It used to be the card that
  // announced it, which worked everywhere except the listing page, where the
  // heart is not inside a card at all.)
  useEffect(() => { load([listing.id]); }, [load, listing.id]);

  const saved = has(listing.id);
  const saves = count(listing.id);
  const state = (listing.state ?? listing.status ?? "active") as ListingState;

  const click = async (e: React.MouseEvent) => {
    // The card's stretched link covers the whole surface; the heart is above it
    // (z-index 2) and must not navigate.
    e.preventDefault();
    e.stopPropagation();
    setError("");
    if (!signedIn) {
      const back = returnPath ?? (typeof window !== "undefined" ? window.location.pathname : "/");
      router.push("/auth?next=" + encodeURIComponent(back));
      return;
    }
    try {
      const saved = await toggle(listing.id, state);
      if (!saved) onUnsaved?.(listing.id);
    } catch (err) {
      // The cap is a 409 with a sentence of its own, and it is the one failure
      // the person can act on: "you already have 500".
      if (err instanceof ApiError && err.status === 409) setError(SAVE_CAP_HINT);
      else setError(SAVE_ERROR);
    }
  };

  const action = saved ? SAVE_LISTING_REMOVE : SAVE_LISTING_ADD;
  // Screen readers get the number as well: it is visible text, so hiding it from
  // the label would leave the button describing half of itself.
  const label = saves && saves > 0 ? `${action} · ${savedTimes(saves)}` : action;

  return (
    <>
      <button
        type="button"
        className={className}
        aria-pressed={saved}
        aria-label={label}
        title={label}
        disabled={busy(listing.id)}
        onClick={click}
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" aria-hidden="true">
          <path d="M12 20.3 4.6 13a4.6 4.6 0 0 1 6.5-6.5l.9.9.9-.9A4.6 4.6 0 0 1 19.4 13z" />
        </svg>
        {/* The word, drawn only by the inline variant (the card's corner pill is
            an icon, a number and no room). It used to be the aria-label painted
            through ::after; a span fed by the same variable cannot disagree with
            the label either, and it leaves room for the count beside it. */}
        <span className="save-label">{action}</span>
        {saves !== undefined && saves > 0 ? <span className="save-count num">{saves}</span> : null}
      </button>
      {error ? (
        <p className="resv-note" role="alert" style={{ marginTop: 6 }}>{error}</p>
      ) : null}
    </>
  );
}

/** "sačuvan 1 put" / "sačuvano 12 puta" — Croatian counts in threes from five,
 *  which is why the plural is not a `> 1` test. */
function savedTimes(n: number): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return `${n} ${SAVED_TIMES_ONE}`;
  return `${n} ${SAVED_TIMES_MANY}`;
}
