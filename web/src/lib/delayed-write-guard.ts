// Delayed-write stop and receipt evidence checks (#52403). Loaded lazily on backoff retries, mode-switch waits,
// compaction waiters, and receipt reconciliation so stop-code tables stay off the first screen.
import { accountRestrictedError, errorObjectHasAccountRestriction, parseRetryAPIError, safeguardsError, unrecoverableError } from "./api-errors";
import { conversationDeleted } from "./conversation-deleted";
import { sameMessage } from "./echo";
import { activityOf } from "./format";
import type { Session } from "./types";

export type DelayedWriteVerdict = "ok" | "retired" | "settled" | "queued" | "stopped";

export interface WriteEvidenceSnapshot {
  mid: string;
  sid: string;
  id: string;
  text?: string;
  alive: boolean;
  tied: boolean;
  withdrawn: boolean;
  obsDone: boolean;
  queuedAccepted: boolean;
  hasReceipt: boolean;
  stopped: boolean;
  baseline?: Session;
  markWithdrawn(): void;
  markQueued(): void;
}

const SESSION_STOP_CODES = new Set([
  "safeguards_refusal",
  "safeguards",
  "account_hold",
  "account_restricted",
  "compaction_sealed",
  "runtime_retry_stopped",
  "model_fallback_unavailable",
  "foreground_unconfirmed",
  "not_logged_in",
  "auth_failed",
  "model_route",
  "images_too_large",
  "media_budget_exceeded",
  "context_too_long",
  "context_stalled",
]);

const SESSION_STOP_KINDS = new Set([
  "stopped",
  "user_stopped",
  "unrecoverable",
  "model_refusal",
  "usage_limit",
  "user",
]);

function matchSession(mid: string, sid: string, row: Session | undefined): Session | undefined {
  if (!row) return undefined;
  if ((row.machine_id && row.machine_id !== mid) || (row.session_id && row.session_id !== sid)) return undefined;
  return row;
}

/** Whether a session row currently carries a terminal/policy/completed-work stop that forbids automatic resubmission. */
export function sessionHasStop(row: Session | undefined): boolean {
  if (!row) return false;
  if (row.deleted || row.updates_paused || row.turn_error_after_work || row.bot?.blocked) return true;
  const code = row.turn_error_code?.trim().toLowerCase();
  if (code && (SESSION_STOP_CODES.has(code) || errorObjectHasAccountRestriction({ code }))) return true;
  const kind = row.turn_error_kind?.trim().toLowerCase();
  if (kind && SESSION_STOP_KINDS.has(kind)) return true;
  if (row.turn_error && (safeguardsError(row.turn_error) || accountRestrictedError(row.turn_error)
    || unrecoverableError(row.turn_error) || parseRetryAPIError(row.turn_error)?.transient === false)) {
    return true;
  }
  if (row.model_fallback?.recovery_exhausted || row.model_fallback?.category === "safeguards_refusal") return true;
  return false;
}

/** Whether `row` shows a stop or newly-completed work compared to `base` that must halt a delayed write. */
export function sessionStopsDelayedWrite(
  row: Session | undefined,
  base: Session | undefined,
  opts?: { allowCompletedTurn?: boolean },
): boolean {
  if (!row) return Boolean(base);
  if (sessionHasStop(row)) return true;
  if (row.failure_reason && row.failure_reason !== base?.failure_reason) return true;
  if (row.turn_error_code && row.turn_error_code !== base?.turn_error_code) return true;
  if (row.turn_error_kind && row.turn_error_kind !== base?.turn_error_kind) return true;
  if (row.turn_error && row.turn_error !== base?.turn_error) return true;
  if (row.model_fallback && !base?.model_fallback) return true;
  const state = activityOf(row);
  if (base && activityOf(base) !== "offline" && state === "offline") return true;
  if ((row.status === "interrupted" || row.status === "stopped") && row.status !== base?.status) return true;
  if (!opts?.allowCompletedTurn) {
    if (row.work?.phase === "done" && (base?.work?.phase !== "done" || (Boolean(row.work.turn_at) && row.work.turn_at !== base?.work?.turn_at))) return true;
    if (row.work?.just_finished && !base?.work?.just_finished) return true;
  }
  return false;
}

/** Rechecks originating owner, manager generation, session, receipt, and stop state immediately before a delayed write. */
export function evaluateDelayedWrite(
  evidence: WriteEvidenceSnapshot,
  session: Session | undefined,
  opts: { allowCompletedTurn: boolean },
): DelayedWriteVerdict {
  if (!evidence.alive) return "retired";
  if (conversationDeleted(evidence.mid, evidence.sid)) return "stopped";
  const row = matchSession(evidence.mid, evidence.sid, session);
  const withdrawnByRow = Boolean(row?.withdrawn_queued_ids?.some((wid) => wid.trim().toLowerCase() === evidence.id.toLowerCase()));
  if (evidence.tied || evidence.withdrawn || evidence.obsDone || withdrawnByRow) {
    if (withdrawnByRow) evidence.markWithdrawn();
    return "settled";
  }
  const baseQueued = evidence.baseline?.queued ?? [];
  const queuedGrew = Boolean(row && evidence.text
    && (row.queued ?? []).filter((q) => sameMessage(q, evidence.text!)).length > baseQueued.filter((q) => sameMessage(q, evidence.text!)).length);
  if (evidence.queuedAccepted || queuedGrew) {
    evidence.markQueued();
    return "queued";
  }
  if (evidence.hasReceipt || evidence.stopped) return "stopped";
  const baseState = evidence.baseline ? activityOf(evidence.baseline) : undefined;
  if (!opts.allowCompletedTurn && row && baseState !== "working") {
    const state = activityOf(row);
    const fresh = row.state_since !== evidence.baseline?.state_since || state !== baseState;
    if (fresh && (state === "working" || state === "needs_you" || state === "unread")) return "stopped";
  }
  if (sessionStopsDelayedWrite(row, evidence.baseline, { allowCompletedTurn: opts.allowCompletedTurn })) return "stopped";
  return "ok";
}
