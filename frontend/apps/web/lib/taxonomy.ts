import type { Category } from "@emptio/api";

/** Children-by-parent map over the flat category tree ("" = roots). */
export function childrenMap(categories: Category[]): Map<string, Category[]> {
  const m = new Map<string, Category[]>();
  for (const c of categories) {
    const k = c.parent_id ?? "";
    m.set(k, [...(m.get(k) ?? []), c]);
  }
  return m;
}

/** BFS over the tree: id plus every descendant's id (the search backend
 *  matches category ids exactly, so a parent filters its whole subtree via
 *  the expanded id list). */
export function subtreeIds(id: string, byParent: Map<string, Category[]>): string[] {
  const out = [id];
  let frontier = [id];
  while (frontier.length) {
    const next: string[] = [];
    for (const f of frontier) {
      for (const c of byParent.get(f) ?? []) {
        out.push(c.id);
        next.push(c.id);
      }
    }
    frontier = next;
  }
  return out;
}
