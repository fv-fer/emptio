"use client";

// Shared rendering of a category's searchable attribute fields — the same
// four field types (string / select / numeric range / boolean) are used by the
// home search widget and the search-page sidebar. Both sides keep the
// attr_<key>_eq | attr_<key>_min | attr_<key>_max key scheme of GET
// /api/v1/search.
import type { AttributeField } from "@emptio/api";
import { presetsFor } from "@/components/num-presets";
import { ColorChips, isColorDef } from "@/components/color-field";
import {
  FILTERS_ANY_OPTION, FILTERS_FROM, FILTERS_NO, FILTERS_TO, FILTERS_YES,
} from "@emptio/i18n";

interface AttrFieldsProps {
  /** The category's curated template (searchable + in_search). */
  defs: AttributeField[];
  /** Current values under the attr_<key>_eq|min|max scheme. */
  values: Record<string, string>;
  onChange: (key: string, value: string) => void;
  /** Prefix for datalist ids — keeps them unique per mounted form. */
  idPrefix: string;
  /** "sidebar" wraps groups in .f-group/h3; "home" in .attr-field/.sc-label. */
  layout?: "sidebar" | "home";
}

const CHEVRON = (
  <svg className="combo-chev" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m6 9.5 6 6 6-6" /></svg>
);

export function AttrFields({ defs, values, onChange, idPrefix, layout = "sidebar" }: AttrFieldsProps) {
  const wrap = (label: string, body: React.ReactNode) =>
    layout === "sidebar"
      ? <div className="f-group"><h3>{label}</h3>{body}</div>
      : <label className="attr-field"><span className="sc-label">{label}</span>{body}</label>;
  const dash = layout === "sidebar"
    ? <span style={{ color: "var(--muted)" }}>-</span>
    : <span className="meta">–</span>;

  const strings = defs.filter((d) => d.type === "string" && !d.values?.length);
  const valued = defs.filter((d) => d.values?.length);
  const numeric = defs.filter((d) => d.type === "number");
  const booleans = defs.filter((d) => d.type === "boolean");

  return (
    <>
      {strings.map((d) => wrap(d.label, (
        <input className="input" type="text" placeholder={FILTERS_ANY_OPTION}
               value={values["attr_" + d.key + "_eq"] ?? ""}
               onChange={(e) => onChange("attr_" + d.key + "_eq", e.target.value)} />
      )))}

      {valued.map((d) => {
        // Boja is a swatch pill row (dot + name), not a plain select — the
        // same presentation the sell wizard uses. Non-label wrapper: the pills
        // are buttons and must not sit inside a <label>.
        if (isColorDef(d)) {
          const chips = (
            <ColorChips def={d} value={values["attr_" + d.key + "_eq"] ?? ""}
                        onPick={(v) => onChange("attr_" + d.key + "_eq", v)} />
          );
          return layout === "sidebar" ? (
            <div className="f-group" key={d.key}><h3>{d.label}</h3>{chips}</div>
          ) : (
            <div className="attr-field color-attr" key={d.key}>
              <span className="sc-label">{d.label}</span>{chips}
            </div>
          );
        }
        return wrap(d.label, (
          <select className="input" value={values["attr_" + d.key + "_eq"] ?? ""}
                  onChange={(e) => onChange("attr_" + d.key + "_eq", e.target.value)}>
            <option value="">{FILTERS_ANY_OPTION}</option>
            {d.values!.map((v) => <option key={v} value={v}>{v}</option>)}
          </select>
        ));
      })}

      {numeric.map((d) => {
        const presets = presetsFor(d.key);
        return wrap(d.label, (
          <>
            <div className="price-pair">
              <span className="num-combo">
                <input className="input num" type="text" inputMode="numeric" placeholder={FILTERS_FROM}
                       list={presets ? idPrefix + "-" + d.key + "-min" : undefined}
                       value={values["attr_" + d.key + "_min"] ?? ""}
                       onChange={(e) => onChange("attr_" + d.key + "_min", e.target.value)} />
                {presets && CHEVRON}
              </span>
              {dash}
              <span className="num-combo">
                <input className="input num" type="text" inputMode="numeric" placeholder={FILTERS_TO}
                       list={presets ? idPrefix + "-" + d.key + "-max" : undefined}
                       value={values["attr_" + d.key + "_max"] ?? ""}
                       onChange={(e) => onChange("attr_" + d.key + "_max", e.target.value)} />
                {presets && CHEVRON}
              </span>
            </div>
            {presets && (
              <>
                <datalist id={idPrefix + "-" + d.key + "-min"}>
                  {presets.map((v) => <option key={v} value={v} />)}
                </datalist>
                <datalist id={idPrefix + "-" + d.key + "-max"}>
                  {presets.map((v) => <option key={v} value={v} />)}
                </datalist>
              </>
            )}
          </>
        ));
      })}

      {booleans.map((d) => wrap(d.label, (
        <select className="input" value={values["attr_" + d.key + "_eq"] ?? ""}
                onChange={(e) => onChange("attr_" + d.key + "_eq", e.target.value)}>
          <option value="">{FILTERS_ANY_OPTION}</option>
          <option value="true">{FILTERS_YES}</option>
          <option value="false">{FILTERS_NO}</option>
        </select>
      )))}
    </>
  );
}
