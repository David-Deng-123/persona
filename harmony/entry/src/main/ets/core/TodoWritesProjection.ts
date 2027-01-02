import { BackgroundProjection } from './BackgroundProjection.ts';
import type { ProjectionWorker } from './BackgroundProjection.ts';

const answers = new BackgroundProjection(4);

export function bindTodoWritesCore(worker: ProjectionWorker | undefined): void { answers.bind(worker); }
export function clearTodoWritesCore(): void { answers.clear(); }

// Replay only the successful answer's pending predicate. For every valid UUID the operation is
// just echoed: state depends on status and delivered, never on identity. Use the nil UUID for
// this pure lookup, not a client operation. The accept route has no receipt to store or settle.
const nil = '00000000-0000-0000-0000-000000000000';

export function projectedPendingAnswer(status: number, delivered: unknown, pureTS: () => boolean): boolean {
  if (!answers.enabled || (status !== 200 && status !== 202) ||
    (delivered !== 'pending' && delivered !== 'yes')) return pureTS();
  const input = JSON.stringify({ operation: 'outcome', input: { op_id: nil, route: 'answer', status, delivered } });
  const hit = answers.cached(input);
  if (hit) return (JSON.parse(hit) as Record<string, string>)['state'] === 'unknown';
  const local = pureTS();
  if (answers.canSubmit) {
    const expected = { op_id: nil, state: local ? 'unknown' : 'delivered', receipt: local ? 'unknown' : 'done', retention: 'keep' };
    answers.read(input, JSON.stringify(expected));
  }
  return local;
}
