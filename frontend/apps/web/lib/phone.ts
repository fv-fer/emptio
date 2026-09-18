/** Phone numbers, for READING.
 *
 * A number is STORED in E.164 ("+385912345678") — that is the whole point of
 * `NormalizePhone`, because it is what makes "+385 91 234-5678" and
 * "00385 91 234 5678" the one number they are. It is also the form nobody can
 * read back at a glance, so every screen that shows one formats it here.
 *
 * This is deliberately not a library: the product is Croatian, the one shape it
 * really has to get right is +385 XX XXX XXXX, and anything else gets uniform
 * groups of three — wrong nowhere, readable everywhere, and honest about being
 * a text field rather than a dialer. */

/** The digits (and a leading +) of anything typed, with the letters and
 *  punctuation a phone field must not accept thrown away. */
export function phoneDigits(raw: string): string {
  return raw.replace(/[^\d+]/g, "");
}

/** Formats a number for display: "+385912345678" → "+385 91 234 5678".
 *
 * Anything that is not yet a number is returned as-is (minus the letters), so
 * this is safe to call on every keystroke: a half-typed "+3859" stays "+3859"
 * instead of being grouped into something nobody typed. */
export function formatPhone(raw: string): string {
  const kept = phoneDigits(raw);
  if (!kept.startsWith("+")) return kept;

  const digits = kept.slice(1);
  // +385 and nine more digits: 91 234 5678 — two, three, four.
  if (digits.startsWith("385") && digits.length === 12) {
    const n = digits.slice(3);
    return `+385 ${n.slice(0, 2)} ${n.slice(2, 5)} ${n.slice(5)}`;
  }
  // Everything else: groups of three, with the remainder left at the end.
  return "+" + digits.replace(/(\d{3})(?=\d)/g, "$1 ");
}
