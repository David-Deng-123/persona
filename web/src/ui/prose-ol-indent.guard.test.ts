// @vitest-environment node
// #53666: decimal markers ("1.", "10. ", "100. ") need more inline-start room than disc bullets, which fit the
// shared 1.35em indent. The ol tiers widen with the marker's digit count (including multi-digit `start` attributes)
// while the ul rule stays byte-for-byte the bullet/task-list indent.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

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

  it("expands to the two-digit tier for 10+ items and multi-digit start attributes", () => {
    expect(css).toMatch(/\.prose-j ol:has\(> li:nth-child\(10\)\)/);
    expect(css).toMatch(/\.prose-j ol\[start\]:not\(\[start=""\]\)/);
    const tier = css.match(/nth-child\(10\)\),[\s\S]*?\{([^}]*)\}/)?.[1] ?? "";
    expect(tier).toMatch(/padding-inline-start:\s*max\(2\.15em,\s*4\.2ch\);/);
  });

  it("expands to the three-digit tier for 100+ items", () => {
    expect(css).toMatch(/\.prose-j ol:has\(> li:nth-child\(100\)\)/);
    const tier = css.match(/nth-child\(100\)\),[\s\S]*?\{([^}]*)\}/)?.[1] ?? "";
    expect(tier).toMatch(/padding-inline-start:\s*max\(2\.7em,\s*5\.2ch\);/);
  });

  it("aligns decimal markers with tabular figures", () => {
    const rule = css.match(/\.prose-j ol > li::marker\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(rule).toMatch(/font-variant-numeric:\s*tabular-nums;/);
  });
});
