import type { BlockDemand, BlockView } from '../src/block-timeline-model.ts';

export function block(
  index: number,
  at: number,
  patch: Partial<BlockView> = {},
): BlockView {
  return {
    id: `resource/${index}`,
    resource: 'fixture-resource',
    songID: '42',
    block: index,
    byteOffset: index * 1048576,
    totalBlocks: 0,
    bytes: 1048576,
    title: '星河 · 测试歌曲',
    at,
    timeBasis: at ? 'need-by' : 'untimed',
    needBy: at,
    deadline: at ? at + 30000 : 0,
    protectionStart: 0,
    protectionUntil: 0,
    protected: false,
    inUse: true,
    sources: 2,
    readers: 0,
    state: 'waiting',
    windowClosed: false,
    opportunistic: false,
    eligible: true,
    ...patch,
  };
}
export function demand(
  id: number,
  blocks: BlockView[],
  patch: Partial<BlockDemand> = {},
): BlockDemand {
  return {
    id: `${id}/fixture-resource`,
    sourceID: id,
    kind: 'get',
    songID: '42',
    title: '星河 · 测试歌曲',
    position: 0,
    resource: 'fixture-resource',
    totalBlocks: Math.max(0, ...blocks.map((b) => b.block + 1)),
    blocks: blocks.map((b) => b.id),
    gameSongID: !patch.kind || patch.kind === 'get' ? '42' : undefined,
    ...patch,
  };
}
