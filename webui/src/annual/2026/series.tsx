import { useState } from 'react';
import { Eye, Photo, Sparks, Thought } from './artwork';
import { tau } from './canvas';
import { num, vars, type DanceSeries } from './model';

// Use the catalog's parent names, independent of the dancers in each group.
const themes = new Map([
  ['Just Dance Series', { title: 'Just Dance', tint: '#f5cfa7', note: '哪首歌不用看动作提示，你也能跳到最后？' }],
  ['Major in Fitness Dance', { title: '健身舞', tint: '#9ce2d0', note: '说好只热个身，怎么又想跳下一首了？' }],
  ['Major in K-POP', { title: 'K-POP', tint: '#edafc5', note: '副歌一响，站在哪里都是 C 位' }],
  ['Major in ACGN Dance', { title: '宅舞', tint: '#c6b9ee', note: '哪首歌的前奏一响，你就想跟着打 Call？' }],
  ['else', { title: '其他舞曲', tint: '#a7ccec', note: '管它是什么风格，想跳就跳！' }],
]);

function theme(major: string) {
  return themes.get(major) ?? { title: major, tint: '#b1ddea', note: '这个系列里，哪一首让你最想再跳一次？' };
}

function share(count: number, total: number) {
  const pct = (100 * count) / total;
  if (pct < 0.1) return '<0.1';
  if (count < total && pct > 99.9) return '>99.9';
  return String(Math.round(pct * 10) / 10);
}

function outward(x: number, y: number) {
  const step = 6 / Math.hypot(x, y);
  return `${x * step}px ${y * step}px`;
}

const radius = 112;
const band = 32;

// Use the centerline for the reveal animation and a rounded outline for the
// visible edges. Short arcs need smaller corners so the ends never cross.
function arc(middle: number, span: number) {
  const point = (angle: number, r = radius) => [r * Math.sin(angle), -r * Math.cos(angle)].join(' ');
  if (span === tau) {
    const half = `A${radius} ${radius} 0 1 1`;
    return { path: `M0 -${radius} ${half} 0 ${radius} ${half} 0 -${radius} Z` };
  }
  // Let a subpixel slice occupy a sliver of its own gap, keeping the other
  // slices and the reported percentages unchanged.
  span = Math.max(span, 2 / radius);
  const start = middle - span / 2,
    end = middle + span / 2;
  const inner = radius - band / 2;
  const corner = Math.min(4, span * inner * 0.44);
  function rim(r: number, direction: 1 | -1) {
    const [a, b] = direction === 1 ? [start, end] : [end, start];
    const turn = (direction * corner) / r;
    const large = span - 2 * Math.abs(turn) > Math.PI ? 1 : 0;
    return `${point(a, r - direction * corner)}
      Q${point(a, r)} ${point(a + turn, r)}
      A${r} ${r} 0 ${large} ${direction === 1 ? 1 : 0} ${point(b - turn, r)}
      Q${point(b, r)} ${point(b, r - direction * corner)}`;
  }
  return {
    path: `M${point(start)} A${radius} ${radius} 0 ${span > Math.PI ? 1 : 0} 1 ${point(end)}`,
    outline: `M${rim(radius + band / 2, 1)} L${rim(inner, -1)} Z`,
  };
}

function SeriesRing({
  entries,
  index,
  choose,
}: {
  entries: DanceSeries[];
  index: number;
  choose: (i: number) => void;
}) {
  const current = entries[index],
    active = theme(current.major);
  const [hovered, hover] = useState<number>();
  function interaction(i: number) {
    return {
      'data-hovered': hovered === i,
      onMouseEnter: () => hover(i),
      onMouseLeave: () => hover(undefined),
      onClick: () => choose(i),
    };
  }
  const total = entries.reduce((n, entry) => n + entry.count, 0);
  // Center the first half of the covers' arcs on the right. Cover positions
  // stay evenly spaced even when several series each have only one play.
  const split = Math.floor(entries.length / 2);
  const right = entries.slice(0, split).reduce((n, entry) => n + entry.count, 0);
  // Reserve equal gaps first so the remaining arc lengths keep the play ratios.
  const gap = entries.length === 1 ? 0 : 0.09;
  const sweep = tau - gap * entries.length;
  const start = (Math.PI - sweep * (right / total) - gap * (split - 1)) / 2;
  let offset = 0;
  const slices = entries.map((entry, i) => {
    const from = offset / total;
    offset += entry.count;
    const side = i < split ? 1 : -1;
    const size = i < split ? split : entries.length - split;
    const row = i < split ? i : entries.length - 1 - i;
    const y = size === 1 ? 0 : (row / (size - 1) - 0.5) * (size === 2 ? 58 : 70);
    const x = side * (y === 0 ? 40 : size === 2 ? 35 : 30);
    const fraction = entry.count / total;
    const angle = start + sweep * from + i * gap;
    const span = sweep * fraction;
    const middle = angle + span / 2;
    return {
      ...theme(entry.major),
      entry,
      from,
      fraction,
      x,
      y,
      ...arc(middle, span),
      shift: fraction === 1 ? 'none' : outward(Math.sin(middle), -Math.cos(middle)),
    };
  });
  return (
    <div className="art series-chart" style={vars({ '--tint': active.tint })}>
      <svg className="series-ring" viewBox="0 0 500 410" aria-hidden="true" fill="none">
        <g transform="translate(250 205)">
          <circle r="146" stroke="#e4fff552" strokeWidth=".8" />
          {slices.map(({ entry, from, fraction, path, outline, shift, tint }, i) => (
            <g
              key={entry.major}
              className="series-sector"
              strokeWidth={band}
              onPointerDown={(event) => event.stopPropagation()}
              {...interaction(i)}
            >
              {outline && (
                <clipPath id={'series-cut-' + i}>
                  <path d={outline} />
                </clipPath>
              )}
              {/* Keep the original hit area under the moving arc. */}
              <path d={path} stroke="transparent" />
              <path
                className="series-arc"
                data-active={i === index}
                d={path}
                clipPath={outline && `url(#series-cut-${i})`}
                pathLength="1"
                stroke={tint}
                style={vars({ '--out': shift, '--delay': 850 * from + 'ms', '--duration': 850 * fraction + 'ms' })}
              />
            </g>
          ))}
        </g>
      </svg>
      <Sparks />
      <div className="series-center" key={current.major}>
        <Photo song={current.highlight} />
        <b className="series-share">
          {share(current.count, total)}
          <small>%</small>
        </b>
      </div>
      <div className="series-key" role="group" aria-label="选择舞曲系列">
        {slices.map(({ entry, title, tint, x, y }, i) => (
          <button
            key={entry.major}
            type="button"
            aria-pressed={index === i}
            aria-label={`${title}，${num(entry.count)} 次，${share(entry.count, total)}%`}
            style={vars({ '--tint': tint, '--x': x + '%', '--y': y + '%', '--out': outward(x * 500, y * 410) })}
            {...interaction(i)}
          >
            <span className="series-option">
              <Photo song={entry.highlight} />
              <span>{title}</span>
              <b>{num(entry.count)} 次</b>
            </span>
          </button>
        ))}
      </div>
    </div>
  );
}

export function Series({ entries }: { entries: DanceSeries[] }) {
  const [index, choose] = useState(0);
  const item = entries[index],
    { title, tint, note } = theme(item.major);
  const first = entries.findIndex((entry) => entry.count === item.count);
  const tied = entries[first + 1]?.count === item.count;
  const label =
    first === 0
      ? tied
        ? '播放次数并列第一的系列'
        : '播放最多的舞曲系列'
      : '舞曲系列 · ' + (tied ? '并列' : '') + '第 ' + (first + 1) + ' 名';
  return (
    <>
      <div className="copy" aria-live="polite" style={vars({ '--color': tint })}>
        <Eye>{label}</Eye>
        <h2 key={item.major}>{title}</h2>
        <p>
          这个系列的 <b>{num(item.songs)} 首</b> 舞曲，共播放了 <b>{num(item.count)} 次</b>
          {item.group && item.groupCount && !item.group.startsWith('Other') && (
            <>
              <br />
              {item.groupCount === item.count ? (
                '全部来自 '
              ) : (
                <>
                  其中 <b>{num(item.groupCount)} 次</b> 来自{' '}
                </>
              )}
              <b>{item.group}</b>
            </>
          )}
        </p>
        <Thought>{note}</Thought>
      </div>
      <SeriesRing entries={entries} index={index} choose={choose} />
    </>
  );
}
