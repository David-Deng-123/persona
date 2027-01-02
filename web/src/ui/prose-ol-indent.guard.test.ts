// @vitest-environment node
// #53666: decimal markers ("1.", "10. ", "100. ", "1000. ") need more inline-start room than disc bullets, which fit
// the shared 1.35em indent. The shared ProseOl renderer sets --marker-digits from the highest rendered ordinal
// (`start` + items - 1), and the CSS grows the indent with that exact width; the ul rule stays the bullet indent.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { orderedListMarkerDigits } from "./markdown-list-marker";

const css = readFileSync(join(__dirname, "..", "styles.css"), "utf8");

describe(".prose-j ordered-list marker indent (#53666)", () => {
  it("keeps the ul indent at 1.35em and disc markers", () => {
    const rule = css.match(/\.prose-j ul\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(rule).toMatch(/margin:\s*\.5em 0;/);
    expect(rule).toMatch(/padding-inline-start:\s*1\.35em;/);
    expect(rule).toMatch(/list-style:\s*disc;/);
  });

  it("gives ol a digit-width-aware logical indent and decimal markers", () => {
    const block = css.match(/\.prose-j ol\s*\{([\s\S]*?)\n\}/)?.[1] ?? "";
    expect(block).toMatch(/--marker-digits:\s*1;/);
    expect(block).toMatch(/margin:\s*\.5em 0;/);
    expect(block).toMatch(/padding-inline-start:\s*max\(/);
    expect(block).toMatch(/calc\(1\.6em \+ \(var\(--marker-digits,\s*1\) - 1\) \* \.55em\)/);
    expect(block).toMatch(/calc\(var\(--marker-digits,\s*1\) \* 1ch \+ 2\.2ch\)/);
    expect(block).toMatch(/list-style:\s*decimal;/);
    expect(css).not.toMatch(/\.prose-j ul,\s*\.prose-j ol\s*\{[^}]*padding-left:\s*1\.35em/);
  });

  it("aligns decimal markers with tabular figures", () => {
    const rule = css.match(/\.prose-j ol > li::marker\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(rule).toMatch(/font-variant-numeric:\s*tabular-nums;/);
  });

  it("derives the exact marker width from the highest rendered ordinal, including start crossings", () => {
    // ordinary lists by item count
    expect(orderedListMarkerDigits(undefined, 1)).toBe(1);
    expect(orderedListMarkerDigits(undefined, 9)).toBe(1);
    expect(orderedListMarkerDigits(undefined, 10)).toBe(2);
    expect(orderedListMarkerDigits(undefined, 99)).toBe(2);
    expect(orderedListMarkerDigits(undefined, 100)).toBe(3);
    expect(orderedListMarkerDigits(undefined, 999)).toBe(3);
    expect(orderedListMarkerDigits(undefined, 1000)).toBe(4);
    // short lists shifted by start cross the threshold inside the list
    expect(orderedListMarkerDigits(9, 2)).toBe(2); // 9., 10.
    expect(orderedListMarkerDigits(8, 3)).toBe(2); // 8. .. 10.
    expect(orderedListMarkerDigits(99, 2)).toBe(3); // 99., 100.
    expect(orderedListMarkerDigits(100, 1)).toBe(3); // single item starting at 100
    expect(orderedListMarkerDigits(999, 2)).toBe(4); // 999., 1000.
    expect(orderedListMarkerDigits(1000, 1)).toBe(4);
    expect(orderedListMarkerDigits("9", 2)).toBe(2); // hast/IR may carry start as a string
    expect(orderedListMarkerDigits(0, 1)).toBe(1);
  });
});
