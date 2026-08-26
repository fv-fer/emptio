"use client";

import { useState } from "react";
import { NO_PHOTO_YET, SAMPLE_PHOTO } from "@emptio/i18n";

interface Props {
  images: string[];
  title: string;
}

/** Gallery with amber (sun-deep) outline on the selected thumbnail. */
export function Gallery({ images, title }: Props) {
  const [sel, setSel] = useState(0);
  const list = images.slice(0, 4);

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
      </div>
      {list.length > 1 && (
        <div className="thumbs" role="tablist" aria-label="Fotografije oglasa">
          {list.map((src, i) => (
            <button key={src + i} className="thumb" role="tab" aria-selected={i === sel} aria-label={"Fotografija " + (i + 1)}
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
