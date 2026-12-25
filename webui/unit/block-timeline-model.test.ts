import assert from 'node:assert/strict';
import test from 'node:test';
import {
  applyBlockEvent,
  type BlockEvent,
} from '../src/block-timeline-model.ts';
import { block, demand } from '../test-support/block-timeline.ts';

test('event updates preserve unchanged collections and immutable previous snapshots', () => {
  const first = block(0, 1000),
    row = demand(1, [first], { kind: 'queue', position: 2 });
  const event: BlockEvent = {
    at: 1000,
    running: true,
    reset: true,
    capacity: 4096,
    used: 1,
    active: 0,
    open: 1,
    prepareAheadMS: 500000,
    downloadGraceMS: 30000,
    blocks: [first],
    removed: [],
    demands: [row],
    removedDemands: [],
  };
  const initial = applyBlockEvent(undefined, event);
  const delta = { ...event, reset: false, blocks: [], demands: [] };
  const capacity = applyBlockEvent(initial, { ...delta, open: 2 });
  assert.strictEqual(capacity.open, 2);
  assert.strictEqual(capacity.blocks, initial.blocks);
  assert.strictEqual(capacity.demands, initial.demands);
  assert.strictEqual(capacity.colorPool, initial.colorPool);
  const reordered = applyBlockEvent(capacity, {
    ...delta,
    demands: [{ ...row, position: 1, songID: '84' }],
  });
  assert.strictEqual(reordered.blocks, initial.blocks);
  assert.strictEqual(reordered.demands.get(row.id)?.position, 1);
  assert.strictEqual(initial.demands.get(row.id)?.position, 2);
  assert.strictEqual(reordered.colorPool, initial.colorPool);
  const downloaded = applyBlockEvent(reordered, {
    ...delta,
    blocks: [{ ...first, state: 'available' }],
  });
  assert.strictEqual(downloaded.demands, reordered.demands);
  assert.strictEqual(downloaded.blocks.get(first.id)?.state, 'available');
  assert.strictEqual(initial.blocks.get(first.id)?.state, 'waiting');
  assert.strictEqual(downloaded.colorPool, initial.colorPool);
  const removed = applyBlockEvent(downloaded, {
    ...delta,
    removed: [first.id],
    removedDemands: [row.id],
  });
  assert.strictEqual(removed.blocks.size, 0);
  assert.strictEqual(removed.demands.size, 0);
  assert.strictEqual(downloaded.blocks.size, 1);
  assert.strictEqual(downloaded.demands.size, 1);
  const reset = applyBlockEvent(downloaded, { ...delta, reset: true });
  assert.strictEqual(reset.blocks.size, 0);
  assert.strictEqual(reset.demands.size, 0);

  const formal = demand(2, [], {
    kind: 'formal',
    playback: { zeroAt: 1000, endAt: 61000 },
  });
  const room = applyBlockEvent(undefined, {
    ...event,
    blocks: [],
    demands: [formal],
  });
  const shared = applyBlockEvent(room, {
    ...delta,
    blocks: [{ ...first, songID: '84' }],
    demands: [formal],
  });
  assert.strictEqual(shared.colorPool, room.colorPool);
  assert.strictEqual(shared.colorPool.byResource.get(first.resource), 0);
});

test('the color pool rotates when full and only frees a color after its last resource leaves', () => {
  const rows = Array.from({ length: 14 }, (_, i) =>
    demand(i + 1, [], {
      kind: 'queue',
      resource: `video-${i}`,
      position: i + 1,
    }),
  );
  const event: BlockEvent = {
    at: 1000,
    running: true,
    reset: true,
    capacity: 4096,
    used: 0,
    active: 0,
    open: 1,
    prepareAheadMS: 500000,
    downloadGraceMS: 30000,
    blocks: [],
    removed: [],
    demands: rows.slice(0, 9).reverse(),
    removedDemands: [],
  };
  const initial = applyBlockEvent(undefined, event);
  const delta = { ...event, reset: false, demands: [] };
  const color = (snapshot: typeof initial, i: number) =>
    snapshot.colorPool.byResource.get(rows[i].resource);
  assert.deepStrictEqual(
    rows.slice(0, 9).map((_, i) => color(initial, i)),
    [0, 1, 2, 3, 4, 5, 6, 7, 8],
  );

  const full = applyBlockEvent(initial, {
    ...delta,
    demands: rows.slice(9, 11),
  });
  assert.deepStrictEqual([color(full, 9), color(full, 10)], [0, 1]);
  const partial = applyBlockEvent(full, {
    ...delta,
    removedDemands: [rows[0].id],
    demands: [rows[11]],
  });
  assert.strictEqual(color(partial, 9), 0);
  assert.strictEqual(color(partial, 11), 2);

  const olderRelease = applyBlockEvent(partial, {
    ...delta,
    removedDemands: [rows[9].id],
  });
  const newerRelease = applyBlockEvent(olderRelease, {
    ...delta,
    removedDemands: [rows[4].id],
  });
  const refilled = applyBlockEvent(newerRelease, {
    ...delta,
    demands: rows.slice(12),
  });
  assert.deepStrictEqual([color(refilled, 12), color(refilled, 13)], [0, 4]);
  assert.strictEqual(color(refilled, 1), 1);
  assert.strictEqual(color(refilled, 8), 8);
  assert.strictEqual(color(initial, 0), 0);
});
