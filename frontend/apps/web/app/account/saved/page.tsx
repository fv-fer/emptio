"use client";

import Link from "next/link";
import { SavedListings } from "@/components/saved-listings-page";
import { ACCOUNT_HEADING, SAVED_HEADING } from "@emptio/i18n";

/** /account/saved — the saved listings, on their own page.
 *
 *  It is a page rather than a section of /account for the same reason "Moji
 *  oglasi" is a list of its own: a saved list GROWS, it is read rather than
 *  browsed, and it is the one place a person comes back to on purpose. The
 *  account page links here; the nav's account entry does too. */
export default function SavedListingsPage() {
  return (
    <div className="section">
      <nav className="meta" style={{ marginBottom: 10 }} aria-label={ACCOUNT_HEADING}>
        <Link href="/account">{ACCOUNT_HEADING}</Link> <span aria-hidden="true">›</span> {SAVED_HEADING}
      </nav>
      <SavedListings />
    </div>
  );
}
