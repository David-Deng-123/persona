// @vitest-environment node
// #53666: decimal markers ("1.", "10. ", "100. ") need more inline-start room than disc bullets, which fit the
// shared 1.35em indent. The Markdown ol renderer sets data-marker-digits from the highest rendered ordinal
// (`start` + items - 1), and the CSS tiers widen with it; the ul rule stays the bullet/task-list indent.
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

  it("gives ol the wider base logical indent and decimal markers", () => {
    const rule = css.match(/\.prose-j ol\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(rule).toMatch(/margin:\s*\.5em 0;/);
    expect(rule).toMatch(/padding-inline-start:\s*max\(1\.6em,\s*3\.2ch\);/);
    expect(rule).toMatch(/list-style:\s*decimal;/);
    expect(css).not.toMatch(/\.prose-j ul,\s*\.prose-j ol\s*\{[^}]*padding-left:\s*1\.35em/);
  });

  it("widens the indent by the rendered marker-digit tier", () => {
    const two = css.match(/\.prose-j ol\[data-marker-digits="2"\]\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(two).toMatch(/padding-inline-start:\s*max\(2\.15em,\s*4\.2ch\);/);
    const three = css.match(/\.prose-j ol\[data-marker-digits="3"\]\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(three).toMatch(/padding-inline-start:\s*max\(2\.7em,\s*5\.2ch\);/);
  });

  it("aligns decimal markers with tabular figures", () => {
    const rule = css.match(/\.prose-j ol > li::marker\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(rule).toMatch(/font-variant-numeric:\s*tabular-nums;/);
  });

  it("derives the tier from the highest rendered ordinal, including start crossings", () => {
    // ordinary lists by item count
    expect(orderedListMarkerDigits(undefined, 1)).toBe(1);
    expect(orderedListMarkerDigits(undefined, 9)).toBe(1);
    expect(orderedListMarkerDigits(undefined, 10)).toBe(2);
    expect(orderedListMarkerDigits(undefined, 99)).toBe(2);
    expect(orderedListMarkerDigits(undefined, 100)).toBe(3);
    // short lists shifted by start cross the threshold inside the list
    expect(orderedListMarkerDigits(9, 2)).toBe(2); // 9., 10.
    expect(orderedListMarkerDigits(8, 3)).toBe(2); // 8. .. 10.
    expect(orderedListMarkerDigits(99, 2)).toBe(3); // 99., 100.
    expect(orderedListMarkerDigits(100, 1)).toBe(3); // single item starting at 100
    expect(orderedListMarkerDigits("9", 2)).toBe(2); // hast/IR may carry start as a string
    expect(orderedListMarkerDigits(0, 1)).toBe(1);
  });
});
