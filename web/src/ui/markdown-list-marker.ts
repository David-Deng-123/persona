// #53666: the widest decimal marker an ordered list renders is `start + itemCount - 1`, not the child index.
// A short list starting at 9 already reaches `10.`, and one starting at 100 needs the three-digit indent on its first
// item. The Markdown `ol` component passes the resulting digit tier to styles.css via `data-marker-digits`.

export type MarkerDigits = 1 | 2 | 3;

export function orderedListMarkerDigits(start: unknown, itemCount: number): MarkerDigits {
  const parsed = typeof start === "number" ? start : typeof start === "string" ? Number.parseInt(start, 10) : Number.NaN;
  const first = Number.isFinite(parsed) ? (parsed as number) : 1;
  const highest = first + Math.max(0, itemCount) - 1;
  // Negative starts render a minus sign, which consumes one extra character.
  const length = String(highest).length;
  return length >= 3 ? 3 : length === 2 ? 2 : 1;
}
