import { BackgroundProjection, projectionText } from './BackgroundProjection.ts';
import type { ProjectionWorker } from './BackgroundProjection.ts';
import type { FleetItem } from './FleetLiveState.ts';

const ordering = new BackgroundProjection();

export function bindNeedsYouCore(worker: ProjectionWorker | undefined): void { ordering.bind(worker); }
export function clearNeedsYouCore(): void { ordering.clear(); }

interface WaitingSession {
  machine_id: string;
  session_id: string;
  state: string;
  updated_at: string;
}

interface WaitingRow { id: string; cards: string[]; }
interface WaitingOrder { rows: WaitingRow[]; badge_rows: WaitingRow[]; badge: number; header: number; }

// Only order the already-selected cardless waits of one local fleet. Never replace selection,
// counts, privacy overlays or the synchronous AgentAttention reader with a partial inventory.
export function projectedNeedsYouOrder(items: FleetItem[], pureTS: () => FleetItem[]): FleetItem[] {
  if (!ordering.enabled || items.length < 2 || items.length > 64) return pureTS();
  const owner = items[0].owner;
  if (!owner || !projectionText(owner.profile, 256) || !owner.profile ||
    !projectionText(owner.manager, 256) || !owner.manager) return pureTS();
  const current = new Map<string, FleetItem>();
  const sessions: WaitingSession[] = [];
  for (const item of items) {
    if (item.owner?.profile !== owner.profile || item.owner.manager !== owner.manager || item.interaction ||
      item.kind !== 'screen' || !projectionText(item.id, 512) || !/^[^/\s]+\/[^/\s]+$/.test(item.id) ||
      !Number.isSafeInteger(item.since) || item.since <= 0 || item.since > 253402300799) return pureTS();
    const id = 'agent:' + item.id;
    if (current.has(id)) return pureTS();
    current.set(id, item);
    const parts = item.id.split('/');
    sessions.push({ machine_id: parts[0], session_id: parts[1], state: 'needs_you',
      updated_at: new Date(item.since * 1000).toISOString() });
  }
  const input = JSON.stringify({ sessions, interactions: [], mutes: { sessions: [], spaces: [], allowed: [] }, quiet: [] });
  const key = JSON.stringify([owner.profile, owner.manager, input]);
  const hit = ordering.cached(key);
  if (hit) {
    const result = JSON.parse(hit) as WaitingOrder;
    return result.rows.map((row: WaitingRow): FleetItem => current.get(row.id)!);
  }
  const local = pureTS();
  if (ordering.canSubmit) {
    const rows = local.map((item: FleetItem): WaitingRow => ({ id: 'agent:' + item.id, cards: [] }));
    const expected: WaitingOrder = { rows, badge_rows: rows, badge: rows.length, header: rows.length };
    ordering.read(input, JSON.stringify(expected), key);
  }
  return local;
}
