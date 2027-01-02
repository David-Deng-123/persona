// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { documentLoops } from "./motion-rest";

function fakeAnimation(iterations: number, playState: AnimationPlayState = "running") {
  const a = {
    playState,
    effect: { getComputedTiming: () => ({ iterations }) },
    pause: vi.fn(() => { a.playState = "paused"; }),
    play: vi.fn(() => { a.playState = "running"; }),
  };
  return a;
}

/** The app's own start on the test's real document and window, as a fresh page: `loops` are what the page runs. */
async function openPage(loops: ReturnType<typeof fakeAnimation>[], visibility: DocumentVisibilityState = "visible") {
  let state = visibility;
  vi.spyOn(document, "visibilityState", "get").mockImplementation(() => state);
  Object.defineProperty(document, "getAnimations", { configurable: true, value: () => loops });
  const onDocument = vi.spyOn(document, "addEventListener");
  const onWindow = vi.spyOn(window, "addEventListener");
  vi.resetModules();
  const rest = await import("./motion-rest");
  rest.startMotionRest();
  const added = [
    ...onDocument.mock.calls.map((call) => ({ on: document, call })),
    ...onWindow.mock.calls.map((call) => ({ on: window, call })),
  ];
  closePage = () => added.forEach(({ on, call: [type, listener, options] }) => on.removeEventListener(type, listener, options));
  const show = (next: DocumentVisibilityState) => {
    state = next;
    document.dispatchEvent(new Event("visibilitychange"));
  };
  return { rest, hide: () => show("hidden"), show: () => show("visible") };
}

let closePage = () => {};
const resting = () => document.documentElement.hasAttribute("data-motion-rest");

afterEach(() => {
  closePage();
  closePage = () => {};
  vi.useRealTimers();
  vi.restoreAllMocks();
  Reflect.deleteProperty(document, "getAnimations");
  delete document.documentElement.dataset.motionRest;
  document.body.replaceChildren();
});

describe("a page on screen", () => {
  it("keeps its loops moving however long the window is unfocused", async () => {
    vi.useFakeTimers();
    const loop = fakeAnimation(Infinity);
    await openPage([loop]);
    vi.spyOn(document, "hasFocus").mockReturnValue(false);
    window.dispatchEvent(new Event("blur"));
    vi.advanceTimersByTime(60 * 60_000);
    expect(loop.pause).not.toHaveBeenCalled();
    expect(resting()).toBe(false);
  });

  it("keeps its loops moving however long nobody touches it, with no timer waiting", async () => {
    vi.useFakeTimers();
    const loop = fakeAnimation(Infinity);
    await openPage([loop]);
    window.dispatchEvent(new Event("pointermove"));
    window.dispatchEvent(new Event("keydown"));
    expect(vi.getTimerCount()).toBe(0);
    vi.advanceTimersByTime(60 * 60_000);
    expect(loop.pause).not.toHaveBeenCalled();
    expect(resting()).toBe(false);
  });
});

describe("a hidden tab", () => {
  it("pauses its loops at once and plays them at once when shown", async () => {
    const loop = fakeAnimation(Infinity);
    const entrance = fakeAnimation(1);
    const page = await openPage([loop, entrance]);
    page.hide();
    expect(loop.playState).toBe("paused");
    expect(entrance.pause).not.toHaveBeenCalled();
    expect(resting()).toBe(true);
    page.show();
    expect(loop.playState).toBe("running");
    expect(resting()).toBe(false);
  });

  it("stays at rest through focus and input: only showing it wakes the loops", async () => {
    const loop = fakeAnimation(Infinity);
    const page = await openPage([loop]);
    page.hide();
    for (const type of ["blur", "focus", "pointermove", "keydown"]) window.dispatchEvent(new Event(type));
    expect(loop.playState).toBe("paused");
    expect(loop.play).not.toHaveBeenCalled();
    page.show();
    expect(loop.play).toHaveBeenCalledTimes(1);
  });

  it("rests from the start on a page opened hidden", async () => {
    const loop = fakeAnimation(Infinity);
    const page = await openPage([loop], "hidden");
    expect(loop.playState).toBe("paused");
    page.show();
    expect(loop.playState).toBe("running");
  });

  it("holds loops that start while hidden until it is shown, and lets entrance animations finish", async () => {
    const page = await openPage([]);
    const cssLoop = fakeAnimation(Infinity);
    const beforeLoop = fakeAnimation(Infinity); // on the element's ::before, which getAnimations() lists with subtree only
    const entrance = fakeAnimation(1);
    const el = document.body.appendChild(document.createElement("div"));
    Object.assign(el, { getAnimations: (options?: GetAnimationsOptions) => [cssLoop, entrance, ...(options?.subtree ? [beforeLoop] : [])] });
    const start = () => el.dispatchEvent(new Event("animationstart", { bubbles: true }));
    const scriptLoop = fakeAnimation(Infinity);
    page.hide();
    start();
    page.rest.restIfResting([scriptLoop as unknown as Animation]);
    expect([cssLoop.playState, beforeLoop.playState, scriptLoop.playState]).toEqual(["paused", "paused", "paused"]);
    expect(entrance.pause).not.toHaveBeenCalled();
    page.show();
    expect([cssLoop.playState, beforeLoop.playState, scriptLoop.playState]).toEqual(["running", "running", "running"]);
    start(); // on screen, a new loop just plays
    page.rest.restIfResting([scriptLoop as unknown as Animation]);
    expect([cssLoop.pause.mock.calls.length, scriptLoop.pause.mock.calls.length]).toEqual([1, 1]);
  });
});

describe("document loops", () => {
  it("pauses only running loops and plays again only those it paused", () => {
    const loop = fakeAnimation(Infinity);
    const entrance = fakeAnimation(1);
    const heldByControl = fakeAnimation(Infinity, "paused");
    const doc = { getAnimations: () => [loop, entrance, heldByControl] } as unknown as Document;
    const loops = documentLoops(doc);
    loops.apply(true);
    expect(loop.pause).toHaveBeenCalledTimes(1);
    expect(entrance.pause).not.toHaveBeenCalled();
    expect(heldByControl.pause).not.toHaveBeenCalled();
    loops.apply(false);
    expect(loop.play).toHaveBeenCalledTimes(1);
    expect(heldByControl.play).not.toHaveBeenCalled();
    loops.apply(false);
    expect(loop.play).toHaveBeenCalledTimes(1);
  });

  it("pauses loops that start while resting and plays them with the rest", () => {
    const doc = { getAnimations: () => [] } as unknown as Document;
    const loops = documentLoops(doc);
    loops.apply(true);
    const late = fakeAnimation(Infinity);
    loops.pause([late as unknown as Animation]);
    expect(late.playState).toBe("paused");
    loops.apply(false);
    expect(late.playState).toBe("running");
  });
});

describe("loops the script cannot see", () => {
  it("pauses a Web Animation whose play is still pending: it reports running", () => {
    const doc = { getAnimations: () => [] } as unknown as Document;
    const loops = documentLoops(doc);
    loops.apply(true);
    const fresh = Object.assign(fakeAnimation(Infinity), { pending: true }); // el.animate() just returned
    loops.pause([fresh as unknown as Animation]);
    expect(fresh.pause).toHaveBeenCalledTimes(1);
    loops.apply(false);
    expect(fresh.play).toHaveBeenCalledTimes(1);
  });

  it("holds busy loops in CSS while resting, for one a control releases mid-rest", () => {
    const css = readFileSync(resolve(import.meta.dirname, "../styles.css"), "utf8");
    expect(css).toContain(":root[data-motion-rest] .busy-motion, :root[data-motion-rest] .busy-motion::before, :root[data-motion-rest] .busy-motion::after { animation-play-state: paused !important; }");
  });
});
