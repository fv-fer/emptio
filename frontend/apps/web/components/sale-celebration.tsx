"use client";

import type { ConfirmedSale } from "@emptio/api";
import { SOLD_CELEBRATION, SOLD_CELEBRATION_HINT } from "@emptio/i18n";

/** The moment a buyer confirms: a dozen pieces of paper and one line of text.
 *
 * It is an EVENT, not a list. The sale itself shows up where it belongs — on the
 * sold row in "Moji oglasi", badged as confirmed — so nothing here repeats the
 * listings the seller can already see, and nothing has to be reconciled with
 * them.
 *
 * A reload shows nothing: the celebration is only for a confirmation that
 * arrived while the seller was on this page.
 */
export function SaleCelebration({ sale }: { sale: ConfirmedSale | null }) {
  if (!sale) return null;
  return (
    <>
      <Confetti />
      <div className="sale-banner" role="status">
        <strong>{SOLD_CELEBRATION}</strong>
        <span className="meta">{SOLD_CELEBRATION_HINT}</span>
      </div>
    </>
  );
}

/** A dozen pieces of paper, CSS-only and reduced-motion aware.
 *
 * They launch from the bottom of the page and pop up to the top (see
 * `confetti-pop`): the reader is looking at the listing row that just went
 * "prodano" (the seller) or at the message they just confirmed (the buyer), and
 * paper that only falls from above never crosses their eye. The spread, the
 * height and the delay all vary per piece, so fourteen of them do not travel as
 * one block.
 *
 * It is EXPORTED because a sale is celebrated at both ends of it and the paper
 * should not be two implementations: the seller's screen pops it when a buyer
 * confirms (SaleCelebration below), the buyer's the moment they press the button
 * (see SaleConfirmation in the chat). */
export function Confetti() {
  const pieces = Array.from({ length: 14 }, (_, i) => i);
  const colors = ["var(--sun)", "var(--accent)", "var(--sky)", "var(--sun-deep)"];
  return (
    <div className="confetti-layer" aria-hidden="true">
      {pieces.map((i) => (
        <span
          key={i}
          className="confetti-piece"
          style={{
            left: `${(i * 7 + 4) % 100}%`,
            background: colors[i % colors.length],
            animationDelay: `${(i % 5) * 0.09}s`,
            // Wider than before on purpose: the pieces now travel the height of
            // the page, and a narrow fan reads as a line rather than a burst.
            ["--drift" as string]: `${((i % 4) - 1.5) * 90}px`,
          }}
        />
      ))}
    </div>
  );
}
