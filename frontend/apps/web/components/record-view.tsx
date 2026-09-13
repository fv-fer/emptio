"use client";

import { useEffect } from "react";
import { gwClient } from "@/lib/gateway";
import { sessionValid } from "@/lib/auth";

/** Invisible: records one view of this listing when a signed-in visitor opens
 * it. The backend dedupes per person (POST /listings/{id}/view inserts a
 * unique listing_views row), so repeat visits and re-mounts never inflate the
 * counter. Anonymous visitors are not tracked. */
export function RecordView({ listingId }: { listingId: string }) {
  useEffect(() => {
    if (typeof window === "undefined") return;
    if (!sessionValid()) {
      return; // anonymous — the view endpoint is JWT-only
    }
    gwClient()
      .view(listingId)
      .catch(() => { /* backend hiccup — a view is never worth an error */ });
  }, [listingId]);
  return null;
}
