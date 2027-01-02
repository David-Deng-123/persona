// Loop animations rest while the tab is hidden. A running loop (a spinner, the working shimmer, a breathing dot) keeps
// the browser drawing every display frame, and on a laptop that frame loop, not the page's script, is what drains the
// battery (web/e2e/energy-profile.mjs, #53206). So the loops pause at once when the tab is hidden, and play again at
// once, from where they stopped, when it is shown.
// A page on screen never rests, however long its window is unfocused or untouched: it may be watched beside an editor,
// and a spinner that stops reads as an Agent that stopped (#53644). Its loops keep their cost, by choice.
// Only loops pause (infinite iterations): an element coming in or leaving finishes its one-off animation, so nothing is
// left half drawn. Web Animations started while resting (views/assistant/face-motion.ts) pass through `restIfResting()`
// (a new one is "running" with a pending play, and pause() wins over it); CSS loops that start while resting pause on
// their `animationstart`. A busy loop a control already holds in CSS when the rest begins is held by styles.css's
// `:root[data-motion-rest] .busy-motion` rule, so letting it go mid-rest does not start it.

const isLoop = (a: Animation) => a.effect?.getComputedTiming?.().iterations === Infinity;

/** Pauses and plays the document's loops, remembering which ones it paused so a loop paused for another reason
 *  (a control's own pause) is left alone. */
export function documentLoops(doc: Document) {
  let paused = new Set<Animation>();
  const pause = (list: Animation[]) => {
    for (const a of list) {
      if (a.playState !== "running" || !isLoop(a)) continue;
      a.pause();
      paused.add(a);
    }
  };
  return {
    apply(rest: boolean) {
      if (typeof doc.getAnimations !== "function") return;
      if (rest) return pause(doc.getAnimations());
      const list = paused;
      paused = new Set();
      for (const a of list) if (a.playState === "paused") a.play();
    },
    /** A CSS loop that started while resting. The event names the element for its ::before and ::after too, whose
     *  animations only `subtree` lists. */
    started(target: EventTarget | null) {
      if (target instanceof Element && typeof target.getAnimations === "function") pause(target.getAnimations({ subtree: true }));
    },
    /** Script loops that started while resting. */
    pause,
  };
}

let loops: ReturnType<typeof documentLoops> | undefined;
let resting = false;

/** Script loops (Web Animations) just started: in a hidden tab they rest with the others, and play with them. */
export function restIfResting(list: Animation[]): void {
  if (resting) loops?.pause(list);
}

/** Starts following the tab's visibility, once. */
export function startMotionRest(): void {
  if (loops) return;
  const own = (loops = documentLoops(document));
  const follow = () => {
    const hidden = document.visibilityState === "hidden";
    if (hidden === resting) return;
    resting = hidden;
    if (hidden) document.documentElement.dataset.motionRest = "";
    else delete document.documentElement.dataset.motionRest;
    own.apply(hidden);
  };
  follow();
  document.addEventListener("visibilitychange", follow);
  document.addEventListener("animationstart", (e) => { if (resting) own.started(e.target); }, { capture: true });
}
