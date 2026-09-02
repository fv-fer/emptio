"use client";

import { useEffect, useState } from "react";
import { GALLERY_IMAGE_N, GALLERY_NEXT, GALLERY_PREV, GALLERY_THUMBS_ARIA, NO_PHOTO_YET, SAMPLE_PHOTO } from "@emptio/i18n";

interface Props {
  images: string[];
  title: string;
}

/** Gallery with amber (sun-deep) outline on the selected thumbnail. */
export function Gallery({ images, title }: Props) {
  const [sel, setSel] = useState(0);
  const list = images.slice(0, 4);

  // Keyboard: ←/→ step through the photos (skip when typing in a field).
  useEffect(() => {
    if (list.length <= 1) return;
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null;
      if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
      if (e.key === "ArrowLeft") { e.preventDefault(); setSel((s) => Math.max(0, s - 1)); }
      else if (e.key === "ArrowRight") { e.preventDefault(); setSel((s) => Math.min(list.length - 1, s + 1)); }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [list.length]);

  const prev = () => setSel((s) => Math.max(0, s - 1));
  const next = () => setSel((s) => Math.min(list.length - 1, s + 1));

  return (
    <div>
      <div className="gallery-main ph">
        {list[sel] ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={list[sel]} alt={title + " " + (sel + 1)} />
        ) : (
          <>
            <svg className="ph-glyph" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.1" aria-hidden="true">
              <rect x="3.5" y="7" width="17" height="12" rx="2.5" /><path d="M9 7l1.2-2h3.6L15 7" /><circle cx="12" cy="13" r="3.2" />
            </svg>
            <span className="ph-cap">{NO_PHOTO_YET}</span>
          </>
        )}
        {list.length > 1 && (
          <>
            <button type="button" className="gallery-arrow prev" aria-label={GALLERY_PREV} onClick={prev} disabled={sel === 0}>
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m14.5 6-6 6 6 6" /></svg>
            </button>
            <button type="button" className="gallery-arrow next" aria-label={GALLERY_NEXT} onClick={next} disabled={sel === list.length - 1}>
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true"><path d="m9.5 6 6 6-6 6" /></svg>
            </button>
          </>
        )}
      </div>
      {list.length > 1 && (
        <div className="thumbs" role="group" aria-label={GALLERY_THUMBS_ARIA}>
          {list.map((src, i) => (
            <button key={src + i} className="thumb" aria-pressed={i === sel} aria-label={GALLERY_IMAGE_N(i + 1)}
                    onClick={() => setSel(i)}>
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src={src} alt="" />
            </button>
          ))}
        </div>
      )}
      {list.length === 0 && <span className="meta" style={{ display: "block", marginTop: 8 }}>{SAMPLE_PHOTO}</span>}
    </div>
  );
}
