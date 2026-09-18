"use client";

import { useEffect } from "react";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";
import { rememberViewedId } from "@/lib/viewed-local";

/** Invisible: records one view of this listing when a signed-in visitor opens
 * it. The backend dedupes per person (POST /listings/{id}/view inserts a
 * unique listing_views row), so repeat visits and re-mounts never inflate the
 * counter.
 *
 * Anonymous visitors are not tracked on the server — but the listing page still
 * shows them a "Nedavno pregledano" row, so their browser keeps the ids it has
 * opened (lib/viewed-local.ts) and nothing is uploaded. */
export function RecordView({ listingId }: { listingId: string }) {
  useEffect(() => {
    if (typeof window === "undefined") return;
    if (!sessionValid()) {
      rememberViewedId(listingId);
      return; // anonymous — the view endpoint is JWT-only
    }
    gwClient()
      .view(listingId)
      .catch(() => { /* backend hiccup — a view is never worth an error */ });
  }, [listingId]);
  return null;
}
