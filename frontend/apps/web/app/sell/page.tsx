"use client";

import { useEffect, useMemo, useState } from "react";
import type { AttributeField, Category, Listing } from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  ADD_PHOTOS_BUTTON, ATTR_OPTIONAL_SUFFIX, BACK_BUTTON, CITY_LABEL,
  CONDITION_LABELS, CONTINUE_BUTTON, DESCRIPTION_LABEL,
  DESCRIPTION_OPTIONAL_PLACEHOLDER, LISTING_ID_PREFIX, NEIGHBOURHOOD_LABEL,
  NEIGHBOURHOOD_OPTIONAL, NO_ATTRIBUTE_FIELDS, PHOTO_READY_STATUS,
  PICK_CATEGORY_HINT, PUBLISH_AD_BUTTON, PUBLISHING_STATUS, PRICE_EXAMPLE_PLACEHOLDER,
  PRICE_LABEL, RETRY_UPLOAD_LINK, REVIEW_CATEGORY_LABEL, REVIEW_PHOTOS_READY_LABEL,
  REVIEW_PRICE_LABEL, REVIEW_TITLE_LABEL, SELECT_CITY_PLACEHOLDER, SELECT_PLACEHOLDER,
  SELL_STEPS, UPLOADING_STATUS, VIEW_LISTING, WHAT_ARE_YOU_SELLING_PLACEHOLDER,
  YOUR_AD_IS_LIVE, CURRENCY_SYMBOL,
} from "@emptio/i18n";

const STEPS = SELL_STEPS;

interface Photo { id: string; status: "uploading" | "ready" | "failed"; pct: number }

export default function SellPage() {
  const [step, setStep] = useState(0);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [photos, setPhotos] = useState<Photo[]>([{ id: "", status: "failed", pct: 0 }]);
  const [cats, setCats] = useState<Category[]>([]);
  const [path, setPath] = useState<Category[]>([]);
  const [attrs, setAttrs] = useState<AttributeField[]>([]);
  const [attrValues, setAttrValues] = useState<Record<string, string>>({});
  const [cities, setCities] = useState<{ id: string; name: string }[]>([]);
  const [hoods, setHoods] = useState<{ id: string; name: string }[]>([]);
  const [city, setCity] = useState("");
  const [hood, setHood] = useState("");
  const [priceCents, setPriceCents] = useState("");
  const [condition, setCondition] = useState("good");
  const [publishing, setPublishing] = useState(false);
  const [published, setPublished] = useState<Listing | null>(null);

  const gw = useMemo(gwClient, []);

  useEffect(() => {
    gw.categories().then(setCats).catch(() => setCats([]));
    gw.locations().then(setCities).catch(() => setCities([]));
    // one seeded photo so the upload pipeline is exercised on first paint
    void addPhoto();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function addPhoto() {
    const input = document.createElement("input");
    input.type = "file";
    input.accept = "image/*";
    input.onchange = async () => {
      const file = input.files?.[0];
      if (!file) return;
      const id = crypto.randomUUID();
      setPhotos((p) => [...p.filter((x) => x.id !== ""), { id, status: "uploading", pct: 10 }]);
      try {
        await gw.uploadMedia(file, file.name);
        setPhotos((p) => p.map((x) => (x.id === id ? { ...x, status: "ready", pct: 100 } : x)));
      } catch {
        setPhotos((p) => p.map((x) => (x.id === id ? { ...x, status: "failed" } : x)));
      }
    };
    input.click();
  }

  const roots = cats.filter((c) => !c.parent_id);
  const childrenOf = (id?: string) => cats.filter((c) => c.parent_id === id);

  /** Categories arrive flat with parent_id — walk two levels locally. */
  async function choose(cat: Category) {
    if (!cat.parent_id) {
      const kids = childrenOf(cat.id);
      if (kids.length === 0) {
        // leaf at level 1
        setPath([cat]);
        setAttrValues({});
        try { setAttrs(await gw.categoryAttributes(cat.id)); } catch { setAttrs([]); }
        return;
      }
      setPath([cat]);
      setAttrs([]);
      return;
    }
    const parent = cats.find((c) => c.id === cat.parent_id);
    setPath(parent ? [parent, cat] : [cat]);
    setAttrValues({});
    try { setAttrs(await gw.categoryAttributes(cat.id)); } catch { setAttrs([]); }
  }

  async function pickCity(id: string) {
    setCity(id); setHood("");
    try { setHoods(await gw.locations(id)); } catch { setHoods([]); }
  }

  function retryPhoto(p: Photo) {
    setPhotos((all) => all.map((x) => (x.id === p.id ? { ...x, status: "uploading", pct: 20 } : x)));
  }

  const leaf = path[path.length - 1];
  const canContinue = [
    title.trim().length >= 5 && photos.some((p) => p.status === "ready"),
    Boolean(leaf),
    attrs.filter((a) => a.required).every((a) => attrValues[a.key]),
    Boolean(city) && Number(priceCents) > 0,
    true,
  ][step];

  async function publish() {
    setPublishing(true);
    try {
      const created = await gw.createListing({
        title,
        description,
        price_cents: Math.round(Number(priceCents) * 100),
        condition,
        category_id: leaf?.id,
        location_id: hood || city,
        attributes: attrValues,
        image_urls: photos.filter((p) => p.status === "ready").map((p) => p.id),
      });
      setPublished(created);
    } finally {
      setPublishing(false);
    }
  }

  if (published) {
    return (
      <div className="mx-auto max-w-md rounded-lg border border-bdr bg-white p-8 text-center">
        <h1 className="font-display text-2xl font-extrabold">{YOUR_AD_IS_LIVE}</h1>
        <p className="mt-2 font-mono text-sm text-muted">{LISTING_ID_PREFIX}{published.id}</p>
        <a href={"/listing/" + published.id} className="mt-6 inline-block rounded-full bg-accent px-6 py-3 font-semibold text-white hover:bg-accent-strong">{VIEW_LISTING}</a>
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-2xl space-y-8">
      <ol className="flex gap-2 font-mono text-xs uppercase tracking-wide">
        {STEPS.map((label, i) => (
          <li key={label} className={i === step ? "font-semibold text-fg" : i < step ? "text-sun-deep" : "text-muted"}>
            {i + 1}. {label}
          </li>
        ))}
      </ol>

      {step === 0 && (
        <section className="space-y-4 rounded-lg border border-bdr bg-white p-6">
          <input value={title} onChange={(e) => setTitle(e.target.value)} placeholder={WHAT_ARE_YOU_SELLING_PLACEHOLDER}
                 className="w-full rounded border border-bdr px-4 py-3 outline-none focus:border-accent" />
          <textarea value={description} onChange={(e) => setDescription(e.target.value)} placeholder={DESCRIPTION_OPTIONAL_PLACEHOLDER}
                    className="min-h-24 w-full rounded border border-bdr px-4 py-3 outline-none focus:border-accent" />
          <div>
            <button onClick={addPhoto} className="rounded-full border border-dashed border-bdr px-5 py-3 text-sm font-medium hover:border-sun-deep">{ADD_PHOTOS_BUTTON}</button>
            <ul className="mt-3 flex flex-wrap gap-2 font-mono text-xs">
              {photos.map((p) => (
                <li key={p.id || "seed"} className={"rounded-full px-3 py-1.5 " + (p.status === "ready" ? "bg-sun/40" : p.status === "uploading" ? "bg-accent/10" : "bg-danger/10 text-danger")}>
                  {p.status === "uploading" ? UPLOADING_STATUS : p.status === "ready" ? PHOTO_READY_STATUS : (
                    <button onClick={() => retryPhoto(p)} className="underline">{RETRY_UPLOAD_LINK}</button>
                  )}
                </li>
              ))}
            </ul>
          </div>
        </section>
      )}

      {step === 1 && (
        <section className="space-y-3 rounded-lg border border-bdr bg-white p-6">
          <div className="flex flex-wrap gap-2">
            {roots.map((c) => (
              <button key={c.id} onClick={() => void choose(c)}
                      className={"rounded-full border px-4 py-2 text-sm " + (path[0]?.id === c.id ? "border-accent bg-accent/10" : "border-bdr hover:border-muted")}>
                {c.name}
              </button>
            ))}
          </div>
          {childrenOf(path[0]?.id).length > 0 && (
            <div className="flex flex-wrap gap-2 border-t border-bdr pt-3">
              {childrenOf(path[0]?.id).map((c) => (
                <button key={c.id} onClick={() => void choose(c)}
                        className={"rounded-full border px-4 py-2 text-sm " + (leaf?.id === c.id ? "border-accent bg-accent/10" : "border-bdr hover:border-muted")}>
                  {c.name}
                </button>
              ))}
            </div>
          )}
          {!leaf && <p className="text-sm text-muted">{PICK_CATEGORY_HINT}</p>}
        </section>
      )}

      {step === 2 && (
        <section className="space-y-4 rounded-lg border border-bdr bg-white p-6">
          {attrs.length === 0 ? (
            <p className="text-sm text-muted">{NO_ATTRIBUTE_FIELDS}</p>
          ) : attrs.map((a) => (
            <label key={a.key} className="block text-sm">
              <span className="font-medium">{a.label}{a.required ? "" : ATTR_OPTIONAL_SUFFIX}</span>
              {a.values?.length ? (
                <select value={attrValues[a.key] ?? ""} onChange={(e) => setAttrValues({ ...attrValues, [a.key]: e.target.value })}
                        className="mt-1 w-full rounded border border-bdr px-3 py-2.5 outline-none focus:border-accent">
                  <option value="">{SELECT_PLACEHOLDER}</option>
                  {a.values.map((v) => <option key={v}>{v}</option>)}
                </select>
              ) : (
                <input value={attrValues[a.key] ?? ""} onChange={(e) => setAttrValues({ ...attrValues, [a.key]: e.target.value })}
                       className="mt-1 w-full rounded border border-bdr px-3 py-2.5 outline-none focus:border-accent" />
              )}
            </label>
          ))}
          <label className="block text-sm">
            <span className="font-medium">{DESCRIPTION_LABEL}</span>
            <textarea value={description} onChange={(e) => setDescription(e.target.value)}
                      className="mt-1 min-h-20 w-full rounded border border-bdr px-3 py-2.5 outline-none focus:border-accent" />
          </label>
        </section>
      )}

      {step === 3 && (
        <section className="space-y-4 rounded-lg border border-bdr bg-white p-6">
          <label className="block text-sm">
            <span className="font-medium">{CITY_LABEL}</span>
            <select value={city} onChange={(e) => void pickCity(e.target.value)} className="mt-1 w-full rounded border border-bdr px-3 py-2.5">
              <option value="">{SELECT_CITY_PLACEHOLDER}</option>
              {cities.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </label>
          {hoods.length > 0 && (
            <label className="block text-sm">
              <span className="font-medium">{NEIGHBOURHOOD_LABEL}</span>
              <select value={hood} onChange={(e) => setHood(e.target.value)} className="mt-1 w-full rounded border border-bdr px-3 py-2.5">
                <option value="">{NEIGHBOURHOOD_OPTIONAL}</option>
                {hoods.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
              </select>
            </label>
          )}
          <label className="block text-sm">
            <span className="font-medium">{PRICE_LABEL}</span>
            <input type="number" min="0" value={priceCents} onChange={(e) => setPriceCents(e.target.value)}
                   placeholder={PRICE_EXAMPLE_PLACEHOLDER} className="mt-1 w-40 rounded border border-bdr px-3 py-2.5" />
          </label>
          <fieldset className="flex gap-2">
            {["new", "like-new", "good", "parts"].map((c) => (
              <label key={c} className={"cursor-pointer rounded-full border px-4 py-1.5 text-xs " + (condition === c ? "border-fg bg-fg text-white" : "border-bdr text-muted")}>
                <input type="radio" name="cond" checked={condition === c} onChange={() => setCondition(c)} className="sr-only" />
                {CONDITION_LABELS[c]}
              </label>
            ))}
          </fieldset>
        </section>
      )}

      {step === 4 && (
        <section className="space-y-2 rounded-lg border border-bdr bg-white p-6 text-sm">
          <p><span className="text-muted">{REVIEW_TITLE_LABEL}</span> <strong>{title}</strong></p>
          <p><span className="text-muted">{REVIEW_CATEGORY_LABEL}</span> {path.map((c) => c.name).join(" › ")}</p>
          <p><span className="text-muted">{REVIEW_PRICE_LABEL}</span> {CURRENCY_SYMBOL}{priceCents}{condition !== "" ? ` · ${CONDITION_LABELS[condition] ?? condition}` : ""}</p>
          <p><span className="text-muted">{REVIEW_PHOTOS_READY_LABEL}</span> {photos.filter((p) => p.status === "ready").length}</p>
        </section>
      )}

      <div className="flex items-center justify-between">
        <button disabled={step === 0} onClick={() => setStep(step - 1)} className="rounded-full border border-bdr px-5 py-2.5 font-medium disabled:opacity-40">{BACK_BUTTON}</button>
        {step < 4 ? (
          <button disabled={!canContinue} onClick={() => setStep(step + 1)} className="rounded-full bg-accent px-6 py-2.5 font-semibold text-white shadow disabled:bg-accent/30">{CONTINUE_BUTTON}</button>
        ) : (
          <button disabled={!canContinue || publishing} onClick={publish} className="rounded-full bg-accent px-6 py-2.5 font-semibold text-white shadow disabled:bg-accent/30">{publishing ? PUBLISHING_STATUS : PUBLISH_AD_BUTTON}</button>
        )}
      </div>
    </div>
  );
}
