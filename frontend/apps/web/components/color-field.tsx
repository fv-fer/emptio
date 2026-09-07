"use client";

// The "Boja" (color) attribute rendered as one pill per enum option, each
// showing its swatch dot + the Croatian color name. Single-select: tapping an
// option picks it, tapping the picked option clears it (the sell wizard then
// omits the attribute, the search UIs fall back to "any"). Shared by the sell
// "Detalji" step and — via AttrFields — the search sidebar and the home
// search widget, which all filter on attr_color_eq.
import type { AttributeField } from "@emptio/api";

/** Presentation-only hue per color value. The taxonomy stores and matches on
 *  the raw Croatian labels; this map only decides the swatch dot colour. */
export const COLOR_HEX: Record<string, string> = {
  Bijela: "#ffffff",
  Crna: "#26282e",
  Siva: "#9aa2ac",
  Srebrna: "#c7cdd4",
  Crvena: "#d63a30",
  Narančasta: "#ef7c1f",
  Žuta: "#f4b400",
  Zelena: "#2f9e5f",
  Plava: "#2b63d9",
  Ljubičasta: "#7c4fcf",
  Smeđa: "#77513a",
  Zlatna: "#c9a227",
};

/** Neutral fallback for values this UI has never seen (legacy free text). */
const FALLBACK_HEX = "#b9bec7";

export function swatchHex(label: string): string {
  return COLOR_HEX[label] ?? FALLBACK_HEX;
}

/** Presentation rule: the enum-valued "Boja" attribute gets swatch pills. */
export function isColorDef(d: { key: string; values?: string[] }): boolean {
  return d.key === "color" && !!d.values?.length;
}

interface ColorChipsProps {
  def: AttributeField;
  /** Currently picked value, or "" for unset / "any". */
  value: string;
  /** Reports the new value; "" clears the pick. */
  onPick: (value: string) => void;
}

export function ColorChips({ def, value, onPick }: ColorChipsProps) {
  const values = def.values ?? [];
  return (
    <div className="color-chips" role="radiogroup" aria-label={def.label}>
      {values.map((v) => {
        const on = value === v;
        return (
          <button key={v} type="button" role="radio" aria-checked={on}
                  className={"color-chip" + (on ? " sel" : "")} title={v}
                  onClick={() => onPick(on ? "" : v)}>
            <span className="swatch" style={{ background: swatchHex(v) }} aria-hidden="true" />
            <span>{v}</span>
            {on && (
              <svg className="check" width="13" height="13" viewBox="0 0 24 24" fill="none"
                   stroke="currentColor" strokeWidth="3" aria-hidden="true"><path d="m5 12.5 4.5 4.5L19 7.5" /></svg>
            )}
          </button>
        );
      })}
    </div>
  );
}
