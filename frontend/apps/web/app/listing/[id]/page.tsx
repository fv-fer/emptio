import { notFound } from "next/navigation";
import { gw } from "@/lib/gateway";
import { price } from "@emptio/api";
import { MessageSeller } from "@/components/message-seller";
import { CURRENCY_SYMBOL, SAFETY_NOTE, SAMPLE_PHOTO } from "@emptio/i18n";

export const dynamic = "force-dynamic";

export default async function ListingPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const l = await gw().listing(id).catch(() => null);
  if (!l) notFound();

  return (
    <article className="grid gap-8 lg:grid-cols-[1fr_320px]">
      <div className="space-y-6">
        <div className="aspect-[16/10] overflow-hidden rounded-lg bg-fg/[0.04]">
          {l.image_urls?.[0]
            ? // eslint-disable-next-line @next/next/no-img-element
              <img src={l.image_urls[0]} alt={l.title} className="h-full w-full object-cover" />
            : <div className="grid h-full place-items-center text-sm uppercase tracking-widest text-muted">{SAMPLE_PHOTO}</div>}
        </div>
        <div>
          <h1 className="font-display text-3xl font-extrabold">{l.title}</h1>
          <p className="mt-1 font-mono text-sm text-muted">{l.category_name} · {l.location_name}</p>
          {l.description ? <p className="mt-4 whitespace-pre-line leading-relaxed">{l.description}</p> : null}
        </div>
        {l.attributes && Object.keys(l.attributes).length > 0 ? (
          <dl className="divide-y divide-bdr rounded-lg border border-bdr bg-white">
            {Object.entries(l.attributes).map(([k, v]) => (
              <div key={k} className="flex justify-between px-4 py-2.5 text-sm">
                <dt className="text-muted capitalize">{k.replace(/_/g, " ")}</dt><dd className="font-medium">{v}</dd>
              </div>
            ))}
          </dl>
        ) : null}
      </div>

      <aside className="h-fit space-y-4 rounded-lg border border-bdr bg-white p-5 lg:sticky lg:top-20">
        <p className="font-display text-3xl font-extrabold">{price(l.price_cents, CURRENCY_SYMBOL)}</p>
        <MessageSeller listingId={l.id} />
        <p className="text-xs text-muted">{SAFETY_NOTE}</p>
      </aside>
    </article>
  );
}
