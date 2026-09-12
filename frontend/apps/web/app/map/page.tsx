import { MapSearchView } from "@/components/map-search-view";
import { MAP_VIEW } from "@emptio/i18n";

export const dynamic = "force-dynamic";

interface Sp {
  [key: string]: string | string[] | undefined;
}

/**
 * Map browsing surface — thin SSR shell: shared chrome + the heading only.
 * All data (search hits + taxonomy for chips/filters) is fetched client-side
 * by MapSearchView; the URL contract is identical to /search, so the
 * "Lista" swap and the filter sheet preserve every active filter.
 */
export default async function MapPage({ searchParams }: { searchParams: Promise<Sp> }) {
  const sp = await searchParams;
  const params: Record<string, string> = {};
  for (const [k, v] of Object.entries(sp)) {
    if (typeof v === "string" && v !== "") params[k] = v;
  }
  return (
    <>
      <h1 style={{ margin: "26px 0 14px" }}>{MAP_VIEW}</h1>
      <MapSearchView initialParams={params} />
    </>
  );
}
