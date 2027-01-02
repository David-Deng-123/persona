import assert from 'node:assert/strict';
import { test } from 'node:test';
import { hostLinkRouting, hostTodoWrites, hostNeedsYou } from '../../../tests/agent-view-core.mjs';
import { taskpool } from '../../../tests/support/session-snapshot-taskpool.mjs';
import { native, registerNativeCoreProjections, resetNativeCoreProjections, registerCoreProjections } from '../../../tests/core-host/native-core-loader.mjs';

const { isPrivateOrLanHost } = await import('../main/ets/core/MeshPairing.ts');
const { recordedDecision202 } = await import('../main/ets/core/TransportPolicy.ts');
const { classifyRecordedDelivery, isRecordedRefusalError } = await import('../main/ets/core/CardActions.ts');
const { deriveFleetFromSessions } = await import('../main/ets/core/FleetLiveState.ts');
const { clearCoreProjectionCaches } = await import('../main/ets/core/CoreProjections.ts');
const { bindLinkRoutingCore, projectedPrivateHost } = await import('../main/ets/core/LinkRoutingProjection.ts');
const { bindTodoWritesCore, projectedPendingAnswer } = await import('../main/ets/core/TodoWritesProjection.ts');
const { bindNeedsYouCore, projectedNeedsYouOrder } = await import('../main/ets/core/NeedsYouProjection.ts');
const exports = { coreProjectLinkRouting: hostLinkRouting, coreProjectTodoWrites: hostTodoWrites, coreProjectNeedsYou: hostNeedsYou };
const tick = () => new Promise(resolve => setImmediate(resolve));
const fail = () => assert.fail('unexpected cold read');
const owner = { profile: 'group', manager: 'manager' };
const wait = (session, updatedAtSec) => ({ owner, machine: 'm', session, state: 'needs_you', updatedAtSec,
  title: 'private title', place: 'private place', detail: 'private detail', interactionId: '', interactionKind: '', muted: false });
const rows = [wait('a', 1240000002), wait('b', 1240000001), wait('c', 1240000001)];
const path = '/api/v1/tasks/t/accept';
const result = { ok: true, delivered: 'pending' };
const checks = () => [isPrivateOrLanHost('https://localhost:8080/private'), recordedDecision202('POST', path, JSON.stringify(result)),
  deriveFleetFromSessions(rows, true).items];
function reset() {
  for (const name of Object.keys(exports)) delete native[name];
  resetNativeCoreProjections();
}
function setup(t) { reset(); t.after(reset); }
function bind(run) {
  bindLinkRoutingCore(input => run(hostLinkRouting, input));
  bindTodoWritesCore(input => run(hostTodoWrites, input));
  bindNeedsYouCore(input => run(hostNeedsYou, input));
}
function probe(fallback) {
  const items = rows.map(row => ({ owner: row.owner, id: 'm/' + row.session, kind: 'screen', since: row.updatedAtSec }));
  return [projectedPrivateHost('localhost', fallback), projectedPendingAnswer(202, 'pending', fallback),
    projectedNeedsYouOrder(items, () => { fallback(); return items; })];
}

test('real registry sends independent transferable functions and admits exact results off the cold path', async t => {
  setup(t);
  const expected = checks(), calls = [], tasks = [];
  assert.deepEqual(expected.slice(0, 2), [true, true]);
  assert.deepEqual(expected[2].map(item => item.id), ['m/b', 'm/c', 'm/a']);
  const execute = taskpool.execute;
  t.mock.method(taskpool, 'execute', task => { tasks.push(task); return execute(task); });
  for (const [name, run] of Object.entries(exports)) native[name] = raw => { calls.push(name); return run(raw); };
  assert.deepEqual(registerNativeCoreProjections().sort(), Object.keys(exports).sort());
  for (let i = 0; i < 8; i++) assert.deepEqual(checks(), expected);
  assert.deepEqual(calls, []);
  assert.deepEqual(tasks.map(task => task.fn.name), ['projectLinkRouting', 'projectTodoWrites', 'projectNeedsYou']);
  for (const task of tasks) assert.doesNotMatch(task.args[0], /private|\/accept/);
  await tick();
  const [lan, pending, order] = probe(fail);
  assert.deepEqual([lan, pending, order.map(row => row.id)], [true, true, ['m/b', 'm/c', 'm/a']]);
  assert.deepEqual(checks(), expected);
  assert.equal(calls.length, 3);
  for (const clear of [clearCoreProjectionCaches, () => registerCoreProjections({ coreProjectSort: () => '' })]) {
    const before = tasks.length;
    clear(); assert.deepEqual(checks(), expected); await tick();
    assert.equal(tasks.length, before + 3);
    probe(fail);
  }
});

test('pairing keeps its parser, local suffixes, exceptional networks and path checks', async t => {
  setup(t);
  let calls = 0;
  bindLinkRoutingCore(async input => { calls++; return hostLinkRouting(input); });
  for (const [name, local] of [['localhost', true], ['x.localhost', true], ['example.com', false],
    ['10.1.2.3', true], ['192.0.2.1', false], ['192.168.1.2', true], ['172.31.0.1', true], ['172.32.0.1', false]]) {
    assert.equal(isPrivateOrLanHost('http://' + name + ':8080/page'), local); await tick();
    if (name !== '192.0.2.1') assert.equal(projectedPrivateHost(name, fail), local);
  }
  const before = calls;
  for (const [raw, value] of [['https://x.lan', true], ['https://x.internal', true], ['https://x.local', true],
    ['https://x.home.arpa', true], ['http://[::1]', true], ['http://010.0.0.1', true], ['https://224.0.0.1', false],
    ['https://metadata', false], ['https://localhost/%2f', false], ['https://a@localhost', false],
    ['https://localhost/../a', false], ['https://localhost?key', false], ['persona://localhost', false]]) {
    assert.equal(isPrivateOrLanHost(raw), value, raw); await tick();
  }
  assert.equal(calls, before);
});

test('pending is not delivered, recorded, refused or evidence of a settled operation', async t => {
  setup(t);
  let calls = 0;
  bindTodoWritesCore(async input => { calls++; return hostTodoWrites(input); });
  for (const [delivered, stage] of [['pending', 'pending'], ['yes', 'accepted']]) {
    assert.equal(classifyRecordedDelivery(delivered), stage); await tick();
    assert.equal(projectedPendingAnswer(200, delivered, fail), delivered === 'pending');
    assert.equal(recordedDecision202('POST', path, JSON.stringify({ ...result, delivered })), delivered === 'pending');
    await tick(); assert.equal(projectedPendingAnswer(202, delivered, fail), delivered === 'pending');
  }
  assert.equal(calls, 4);
  for (const changed of [{ ok: false }, { state: 'unknown' }, { code: 'conflict' }, { recorded: false }, { error: '' },
    { delivered: ' pending ' }, { delivered: 'none' }, { delivered: 'unknown' }, { delivered: null }]) {
    assert.equal(recordedDecision202('POST', path, JSON.stringify({ ...result, ...changed })), false);
  }
  assert.equal(recordedDecision202('PATCH', path, JSON.stringify(result)), false);
  assert.equal(recordedDecision202('POST', path + '/other', JSON.stringify(result)), false);
  assert.equal(classifyRecordedDelivery(' pending '), 'pending');
  assert.equal(classifyRecordedDelivery('none'), 'recorded');
  assert.equal(classifyRecordedDelivery('recorded'), 'recorded');
  assert.equal(classifyRecordedDelivery(), 'accepted');
  assert.equal(isRecordedRefusalError(423, 'refused', true, 'none'), true);
  assert.equal(isRecordedRefusalError(409, 'answer_recorded', true, 'none'), false);
  await tick(); assert.equal(calls, 4);
});

test('only the verified permutation is reusable, never old text, owner, mute or approval data', async t => {
  setup(t);
  let calls = 0;
  bindNeedsYouCore(async input => { calls++; return hostNeedsYou(input); });
  const cold = deriveFleetFromSessions(rows, true); await tick();
  cold.items[0].id = 'mutated';
  const changed = rows.map(row => ({ ...row, detail: 'new ' + row.session }));
  const hot = deriveFleetFromSessions(changed, false);
  assert.deepEqual(hot.items.map(item => item.detail), ['new b', 'new c', 'new a']);
  assert.equal(hot.needsYou, 3); assert.equal(hot.details, false);
  for (const edit of [{ muted: true }, { session: 'b' }, { owner: { ...owner, manager: 'different' } },
    { interactionId: 'card' }, { interactionKind: 'permission' }, { updatedAtSec: 0 }, { updatedAtSec: NaN },
    { session: 'path/alias' }, { session: '\uD800' }]) {
    const sample = [{ ...rows[0], ...edit }, rows[1], rows[2]];
    assert.equal(deriveFleetFromSessions(sample, false).items.length, 3); await tick();
  }
  assert.equal(deriveFleetFromSessions(Array.from({ length: 65 }, (_, i) => wait('s' + i, 1200000000 + i)), true).needsYou, 65);
  await tick(); assert.equal(calls, 1);
  const newer = [{ ...rows[0], updatedAtSec: 1239999999 }, rows[1], rows[2]];
  assert.equal(deriveFleetFromSessions(newer, true).items[0].id, 'm/a'); await tick();
  assert.equal(calls, 2);
});

test('wrong, truncated, malformed, oversized and rejected answers are never hits', async t => {
  setup(t);
  const expected = checks();
  for (const invalid of [() => '', () => 'null', () => '{', () => 'x'.repeat(65537), () => { throw Error('offline'); },
    () => Promise.reject(Error('rejected')), (host, input) => host(input).replace('private', 'public')
      .replace('"keep"', '"forget"').replace('"header":3', '"header":2')]) {
    bind(invalid); assert.deepEqual(checks(), expected); await tick();
    let reads = 0;
    probe(() => { reads++; return false; }); await tick();
    assert.equal(reads, 3);
  }
});

test('in-flight work cannot survive clear, replacement or reset; a throwing property cannot hide another reader', async t => {
  setup(t);
  for (const clear of [clearCoreProjectionCaches, () => bind(() => ''), resetNativeCoreProjections]) {
    const finish = [];
    bind((host, input) => new Promise(resolve => finish.push(() => resolve(host(input)))));
    for (let i = 0; i < 8; i++) checks();
    assert.equal(finish.length, 3);
    clear(); finish.forEach(done => done()); await tick();
    let reads = 0; probe(() => { reads++; return false; }); await tick();
    assert.equal(reads, 3);
  }
  for (const name of Object.keys(exports)) {
    reset(); Object.assign(native, exports);
    Object.defineProperty(native, name, { configurable: true, get() { throw Error('old library'); } });
    assert.deepEqual(registerNativeCoreProjections().sort(), Object.keys(exports).filter(id => id !== name).sort());
    assert.doesNotThrow(checks); await tick();
  }
});
