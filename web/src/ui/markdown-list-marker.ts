// #53666: the widest decimal marker an ordered list renders is `start + itemCount - 1`, not the child index.
// A short list starting at 9 already reaches `10.`, one starting at 100 needs three digits on its first item, and a
// list starting at 1000 needs four. The `ol` component exposes the exact character count as `--marker-digits` and
// `data-marker-digits`; styles.css sizes the indent from it.

export function orderedListMarkerDigits(start: unknown, itemCount: number): number {
  const parsed = typeof start === "number" ? start : typeof start === "string" ? Number.parseInt(start, 10) : Number.NaN;
  const first = Number.isFinite(parsed) ? (parsed as number) : 1;
  const highest = first + Math.max(0, itemCount) - 1;
  // Negative starts render a minus sign, which consumes one extra character.
  return Math.max(1, String(highest).length);
}
