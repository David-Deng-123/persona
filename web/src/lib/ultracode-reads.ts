// What every first screen reads of Claude Code's ultracode switch (lib/ultracode.ts): whether a chat offers it, the
// workflow mark on a row and on the thinking chip, a message held back while a change waits for the turn, and the
// resume notice. Kept apart so the rest of lib/ultracode.ts (the switch's state, its requests, the quota line and the
// start checks) loads with the lazy chunks that use it (the switch, New agent, the plan cards, the Agents chat list), not
// on every first screen: a first-screen file that imports one name from a module ships all of it (#31625,
// docs/lessons/web.md). lib/ultracode.ts re-exports all of it.
import { ApiError, getToken, isWriteBlockedByCompat } from "./api";
import { errorObjectHasTerminalStop, errorObjectIsNonRetryable } from "./api-errors";
import { conversationDeleted } from "./conversation-deleted";
import { activityOf } from "./format";
import { currentSendScope } from "./message-send";
import { hasModes } from "./session-actions";
import { getSession, hubHas } from "./store";
import type { Session } from "./types";

/** The hub takes the switch (hello `features`): an older hub never shows it. */
export const ULTRACODE_FEATURE = "ultracode";

const isClaude = (s: Pick<Session, "agent">) => !s.agent || s.agent === "claude";

/** Whether a chat offers the switch: the hub has it, the agent is Claude Code in one of Persona's terminals whose thinking
 *  effort can change now (the composer's mode chips), and it is not a Persona conversation (the main one included). A
 *  runtime's Claude (Orca) has the chips but no terminal for the node to type the switch into. */
export function ultracodeOffered(s: Session | undefined, features: string[]): boolean {
  if (!s || s.assistant || s.unlisted || s.source_kind || !hubHas(features, ULTRACODE_FEATURE)) return false;
  return isClaude(s) && hasModes(s) && activityOf(s) !== "offline";
}

/** The workflow mark on a row and on the thinking chip: the node saw it on (unknown is not on). */
export function ultracodeOn(s: Pick<Session, "ultracode" | "assistant" | "agent">): boolean {
  return s.ultracode === true && !s.assistant && isClaude(s);
}

/** The workflow mark on an Agent list row (and so on a to-do): on, and not offline: the node keeps the last value it saw
 *  after the process is gone, and a resume starts it off. */
export function ultracodeMarkShown(s: Session): boolean {
  return activityOf(s) !== "offline" && ultracodeOn(s);
}

// ── a message while a change waits for the turn ──────────

/** The node holds a message back while an ultracode change waits for the turn (docs/protocol/protocol.md "Claude Code ultracode":
 *  the next turn must not overtake it); the client keeps it and tries again once the change is through. */
export const ULTRACODE_PENDING_CODE = "ultracode_pending";

export function isUltracodeQueued(e: unknown): boolean {
  if (!(e instanceof ApiError) || e.code !== ULTRACODE_PENDING_CODE) return false;
  if (e.bodyReadFailed || errorObjectIsNonRetryable(e.body)) return false;
  if (e.body.delivered !== undefined && e.body.delivered !== "none") return false;
  return !errorObjectHasTerminalStop(e.body);
}

/** Resolves true once the session has no change waiting for its turn (checked every `every` ms, not before `minMs`, so
 *  a push that has not come yet is not taken for "through"); false after `maxMs`, when the session stops or is gone,
 *  or when the originating login/manager changes. A turn may run long: the default waits up to half an hour. */
export function ultracodeQueueDone(mid: string, sid: string, { minMs = 1500, maxMs = 30 * 60_000, every = 1000 }: { minMs?: number; maxMs?: number; every?: number } = {}): Promise<boolean> {
  const start = Date.now();
  const originScope = currentSendScope();
  const originToken = getToken();
  const initial = getSession(mid, sid);
  const baseline = initial ? { ...initial, queued: initial.queued ? [...initial.queued] : undefined, work: initial.work ? { ...initial.work } : undefined } : undefined;
  const guard = import("./delayed-write-guard").then((m) => m.sessionStopsDelayedWrite, () => undefined);
  return new Promise((resolve) => {
    let settled = false;
    const finish = (done: boolean) => {
      if (settled) return;
      settled = true;
      clearInterval(tick);
      resolve(done);
    };
    const tick = setInterval(() => {
      const s = getSession(mid, sid);
      const waited = Date.now() - start;
      const retired = currentSendScope() !== originScope || getToken() !== originToken || isWriteBlockedByCompat()
        || conversationDeleted(mid, sid);
      if (!s || retired || waited >= maxMs) return finish(false);
      void guard.then((stopCheck) => {
        if (settled) return;
        const cur = getSession(mid, sid);
        if (!cur || stopCheck?.(cur, baseline, { allowCompletedTurn: true })) return finish(false);
        if (Date.now() - start >= minMs && !cur.ultracode_pending) finish(true);
      });
    }, every);
  });
}

/** The resume notice is up: it was on before the agent resumed, and nothing turned it back on yet. */
export function lostShown(s: Session | undefined, features: string[]): boolean {
  return Boolean(s && ultracodeOffered(s, features) && s.ultracode_lost_at && s.ultracode !== true);
}

/** The Codex effort that does the same thing (several subagents, a lot of quota): its chip carries the same mark. */
export const CODEX_ULTRA = "ultra";
