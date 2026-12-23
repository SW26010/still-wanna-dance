import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { ArrowRepeatAllRegular } from '@fluentui/react-icons';
import { Eye, Photo, SongLink, Thought, Tile } from './artwork';
import {
  date,
  hour,
  month,
  motionOK,
  num,
  pad,
  titleWidth,
  vars,
  when,
  type Closing,
  type Moment,
  type Music,
  type Repetition,
  type Ranked,
} from './model';
import { etchRecord } from './scenery';

export function WarmUp({ count, days, firstDays, rank }: NonNullable<Music['warmUp']>) {
  const [index, choose] = useState(0);
  const song = rank[index];
  const first = rank.findIndex((r) => r.count === song.count);
  const tied = rank[first + 1]?.count === song.count;
  const label = first !== 0 || song.count === 1 ? '热身曲精选' : tied ? '播放次数并列第一的热身曲' : '播放最多的热身曲';
  return (
    <>
      <div className="copy" aria-live="polite">
        <Eye>{label}</Eye>
        <h2
          className="single-title"
          style={vars({ '--song-scale': Math.max(0.47, Math.min(1, 8.9 / titleWidth(song.title))) })}
        >
          <SongLink id={song.id}>{song.title}</SongLink>
        </h2>
        <p>
          这一年，热身曲一共播放了 <b>{num(count)} 次</b>
          {count > song.count && (
            <>
              <br />
              其中有 <b>{num(song.count)} 次</b> 是这首歌
            </>
          )}
        </p>
        {days === 1 ? (
          <p>这些热身曲都在同一天响起</p>
        ) : (
          <p>
            有 <b>{days} 天</b> 播放过热身曲
            {firstDays > 0 && (
              <>
                <br />
                {firstDays === days ? '每一天' : <>有 <b>{firstDays} 天</b></>}，记录里的第一首歌就是热身曲
              </>
            )}
          </p>
        )}
        <Thought>前奏一响，肩膀也想跟着动一动</Thought>
      </div>
      <div className="art warm-art">
        <div className="warm-print" key={song.id}>
          <SongLink id={song.id} label={song.title} className="warm-photo">
            <Photo song={song} />
          </SongLink>
          <div className="warm-band" aria-hidden="true">
            WARM UP <span>×{num(song.count)}</span>
          </div>
        </div>
        {rank.length > 1 && (
          <div className="warm-picks" role="group" aria-label="切换热身曲">
            {rank.map((r, i) => (
              <button
                key={r.id}
                type="button"
                title={r.title}
                aria-label={r.title + '，' + r.count + ' 次'}
                aria-pressed={index === i}
                onClick={() => choose(i)}
              >
                <Photo song={r} />
                <span>×{num(r.count)}</span>
              </button>
            ))}
          </div>
        )}
      </div>
    </>
  );
}

export function Repeat({ song: r, children }: { song: Repetition; children?: ReactNode }) {
  const disc = useRef<HTMLCanvasElement>(null);
  const badge = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => etchRecord(disc.current!), []);
  const n = r.times.length,
    [at, select] = useState(n);
  const fraction = (at - 1) / (n - 1),
    ticks = Math.min(36, n),
    label = '第 ' + at + ' 次 · ' + r.times[at - 1];
  const counts = Array<number>(24).fill(0);
  for (const t of r.times) counts[Number(t.slice(0, 2))]++;
  const peak = Math.max(...counts),
    h = counts.indexOf(peak);
  const warm =
    n >= 10 ? '再听到前奏，脚步会不会先动起来？' : n >= 4 ? '这一天，你和这首歌可真有缘' : '同一天里，又和这首歌见面了';
  function change(j: number) {
    select(j);
    if (motionOK())
      badge.current?.animate([{ scale: 0.95 }, { scale: 1.06 }, { scale: 1 }], { duration: 210, easing: 'ease-out' });
  }
  return (
    <>
      <div className="copy">
        <Eye>{r.ties > 1 ? '单日播放次数并列第一' : '单日播放次数最多的舞曲'}</Eye>
        <h2
          className="single-title"
          style={vars({ '--song-scale': Math.max(0.47, Math.min(1, 8.9 / titleWidth(r.title))) })}
        >
          <SongLink id={r.id}>{r.title}</SongLink>
        </h2>
        <p>
          {date(r.date)}，这首歌一共播了 <b>{num(n)} 次</b>
          {peak < n && peak > 1 && counts.lastIndexOf(peak) === h && (
            <>
              <br />
              {pad(h)}:00 到 {pad(h + 1)}:00 这一小时就播了 <b>{peak} 次</b>
            </>
          )}
        </p>
        <div className="daily-scrub" style={vars({ '--fill': 100 * fraction + '%' })}>
          <div className="scrub-label">
            <span>播放时间</span>
            <output className="play-time">{label}</output>
          </div>
          <div className="day-line">
            <div className="ticks" aria-hidden="true">
              {Array.from({ length: ticks }, (_, i) => (
                <i
                  key={i}
                  style={{ animationDelay: (i + 1) * 22 + 'ms' }}
                  className={i <= Math.round((ticks - 1) * fraction) ? 'played' : ''}
                />
              ))}
            </div>
            <input
              className="day-slider"
              type="range"
              min={1}
              max={n}
              value={at}
              aria-label="按播放顺序查看当天的时间"
              aria-valuetext={label}
              onChange={(e) => change(e.currentTarget.valueAsNumber)}
            />
          </div>
          <div className="bounds">
            <span>{r.times[0].slice(0, 5)}</span>
            <span>{r.times[n - 1].slice(0, 5)}</span>
          </div>
        </div>
        <Thought>{warm}</Thought>
        {children}
      </div>
      <div className="art sleeveart">
        <div className="record" aria-hidden="true">
          <canvas className="grooves" ref={disc} width={1120} height={1120} />
        </div>
        <SongLink id={r.id} className="sleeve">
          <Photo song={r} alt={r.title + ' · 歌曲封面'} />
          <div className="artistline">
            <div>
              <b>{r.title}</b>
              <span>{r.artist}</span>
            </div>
            <ArrowRepeatAllRegular />
          </div>
        </SongLink>
        <span ref={badge} className="burst" aria-hidden="true">
          ×{at}
        </span>
      </div>
    </>
  );
}

function splitTitle(value: string) {
  if (titleWidth(value) <= 10) return [value];
  const paren = value.lastIndexOf(' (');
  if (paren > 0) return [value.slice(0, paren), value.slice(paren + 1)];
  const words = value.split(/ +/);
  if (words.length === 1) return [value];
  const width = (parts: string[]) => Math.max(...parts.map(titleWidth));
  return words
    .slice(1)
    .map((_, i) => [words.slice(0, i + 1).join(' '), words.slice(i + 1).join(' ')])
    .sort((a, b) => width(a) - width(b))[0];
}

function RankedSong({ song: r }: { song: Ranked }) {
  const [chosen, select] = useState('');
  const parts = splitTitle(r.title),
    width = Math.max(...parts.map(titleWidth));
  const keys = Object.keys(r.months).sort(),
    peak = Math.max(...Object.values(r.months));
  const peaks = keys.filter((key) => r.months[key] === peak);
  const months = Array.from({ length: 12 }, (_, i) => '2026-' + pad(i + 1));
  const all = keys.length === 12;
  const tail = all
    ? '2026 年每个月都播放过这首歌'
    : keys.length === 1
      ? '这些记录都来自 ' + month(keys[0])
      : peaks.length === 1
        ? month(peaks[0]) + '播放得最多，共 ' + peak + ' 次'
        : '有 ' + keys.length + ' 个月播放过这首歌';
  const warm = all
    ? '从一月到十二月，每个月都有它相伴'
    : r.days >= 50
      ? '下次听到这首歌，你会想起哪位舞伴？'
      : r.days >= 8
        ? '隔些日子再听，还是很熟悉吧'
        : r.days > 1
          ? '有些歌，听过一回还想再听'
          : '这一首，给那天留个纪念';
  return (
    <>
      <div className="chosen" aria-live="polite">
        <h2 className="winner" style={vars({ '--title-scale': Math.max(0.45, Math.min(1, 9.8 / width)) })}>
          <SongLink id={r.id}>
            <span>{parts[0]}</span>
            {parts[1] && (
              <>
                <br />
                <em>{parts[1]}</em>
              </>
            )}
          </SongLink>
        </h2>
        {r.artist && <p className="credit">{r.artist}</p>}
        <p className="track-stats">
          有 <b>{r.days} 天</b> 播放过这首歌，共播放了 <b>{num(r.count)} 次</b>
          <br />
          <span className="month-hint">
            {!chosen
              ? tail
              : month(chosen) + (r.months[chosen] ? '共播放了 ' + r.months[chosen] + ' 次' : '没有这首歌的播放记录')}
          </span>
        </p>
        <Thought>{warm}</Thought>
      </div>
      {keys.length > 1 && (
        <div className="frequencies" role="group" aria-label="选择月份查看该舞曲的播放次数">
          {months.map((key, i) => {
            const n = r.months[key] || 0;
            return (
              <button
                key={key}
                type="button"
                aria-label={month(key) + '，' + n + ' 次'}
                aria-pressed={chosen === key}
                onClick={() => select(chosen === key ? '' : key)}
              >
                <span className="stick">
                  <i
                    className={n === peak ? 'peak' : !n ? 'miss' : ''}
                    style={{ height: Math.max(3, (100 * n) / peak) + '%', animationDelay: i * 25 + 'ms' }}
                  />
                </span>
                <span className="m-label">{i < 12 ? i + 1 : key.slice(2).replace('-', '/')}</span>
              </button>
            );
          })}
        </div>
      )}
    </>
  );
}

export function Track({ rank, coda }: Music) {
  const [index, choose] = useState(0);
  return (
    <>
      <div className="copy">
        <Eye>
          <span>
            {rank.length === 5 ? '播放最多的五首舞曲' : '舞曲播放排行'}
            {coda ? ' · 散场曲单独统计' : ''}
          </span>
        </Eye>
        <RankedSong key={index} song={rank[index]} />
      </div>
      <div className="art ladder">
        <div className="ranking" role="group" aria-label="选择播放次数查看每月统计">
          {rank.map((r, j) => (
            <div
              key={r.id}
              className="rankrow"
              style={vars({ '--rate': (100 * r.count) / rank[0].count + '%', '--delay': j * 70 + 'ms' })}
            >
              <b>{pad(j + 1)}</b>
              <Tile song={r} />
              <SongLink id={r.id} className="songtitle">
                {r.title}
              </SongLink>
              <button
                type="button"
                title="查看每月播放次数"
                aria-label={'第 ' + (j + 1) + ' 名，' + r.title + '，' + r.count + ' 次'}
                aria-pressed={index === j}
                onKeyDown={(e) => {
                  const delta = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
                  if (!delta) return;
                  e.preventDefault();
                  const next = (j + delta + rank.length) % rank.length;
                  choose(next);
                  e.currentTarget.closest('.ranking')!.querySelectorAll('button')[next].focus();
                }}
                onClick={() => choose(j)}
              >
                <em>{r.count} 次</em>
              </button>
            </div>
          ))}
        </div>
      </div>
    </>
  );
}

export function Night({ moment: m }: { moment: Moment }) {
  const t = m.at,
    early = hour(t) < 6,
    span = early && m.count > 1 && m.first.slice(11, 16) !== t.slice(11, 16);
  const warm = early
    ? hour(t) >= 4
      ? hour(m.first) < 4
        ? '那天，天快亮时舞池里还有音乐'
        : '那天清晨的这支舞，你还记得吗？'
      : '那么晚了，舞池里还有音乐'
    : when(t) === '上午'
      ? '那天早上，舞池里响起了这首歌'
      : '这一天的舞曲，你还记得几首？';
  return (
    <>
      <div className="copy">
        <Eye>
          {date(t)} · {early ? when(t) : '播放次数最多的一天'}
        </Eye>
        <h2 className="night-time">
          {t.slice(11, 13)}
          <span>:</span>
          {t.slice(14, 16)}
        </h2>
        <p>
          {early ? '那时，舞池里正在播放' : '这一天，播放记录里的第一首歌是'}
          <br />
          <strong
            className="late-title"
            style={vars({ '--song-scale': Math.max(0.56, Math.min(1, 20 / titleWidth(m.title))) })}
          >
            <SongLink id={m.id}>{m.title}</SongLink>
          </strong>
        </p>
        <p>
          {span ? (
            <>
              从凌晨 {m.first.slice(11, 16)} 到 {t.slice(11, 16)}，<br />
              {m.count === m.distinct ? (
                <>
                  舞池里一共播放了 <b>{m.count} 首</b>舞曲
                </>
              ) : (
                <>
                  舞池里一共播放了 <b>{m.count} 次</b>舞曲
                </>
              )}
            </>
          ) : early ? (
            <>
              这一天，舞池里一共播放了 <b>{m.dayCount} 次</b>舞曲
            </>
          ) : (
            <>
              当天舞池里播放过 <b>{num(m.distinct)} 首</b>舞曲，
              <br />
              一共播放了 <b>{num(m.count)} 次</b>
            </>
          )}
        </p>
        <Thought>{warm}</Thought>
      </div>
      <div className="art skyart" aria-hidden="true">
        <div className="comet" />
      </div>
    </>
  );
}

function placeCover(place: number, total: number) {
  if (!place || total <= 2) return;
  const cols = total <= 4 ? total : Math.ceil(total / 2),
    row = Math.floor((place - 1) / cols);
  const step = 100 / cols,
    width = Math.min(total > 4 ? 24 : 32, step - 2.2);
  return vars({
    '--cw': width + '%',
    '--cx': 50 + (((place - 1) % cols) - (Math.min(total - cols * row, cols) - 1) / 2) * step - width / 2 + '%',
    '--ct': (total <= 4 ? 66 : 55 + row * 23) + '%',
    '--cr': (place % 2 ? -2.8 : 2.5) + 'deg',
  });
}

export function Coda({ coda: x, withSWD }: { coda: Closing; withSWD: boolean }) {
  const [chosen, select] = useState(0);
  const n = x.editions.length;
  return (
    <>
      <div className="copy">
        <Eye>大家熟悉的散场曲</Eye>
        <h2 className="closing-song">
          <SongLink id={x.editions[chosen].id}>
            Permission
            <br />
            <em>To Dance</em>
          </SongLink>
        </h2>
        <p>
          有 <b>{x.days} 天</b>，舞池里响起了这首歌
          <br />
          {n > 1 ? n + ' 个版本合计播放了 ' : '一共播放了 '}
          <b>{num(x.count)} 次</b>
        </p>
        {x.afterNine > x.count / 2 && (
          <p>
            其中有 <b>{num(x.afterNine)} 次</b> 是在晚上 9 点以后
          </p>
        )}
        <Thought>{withSWD ? '下次散场，SWD 还想陪你跳完这首歌' : '下次散场，也一起跳完这首吧'}</Thought>
      </div>
      <div
        className={'art editions' + (n > 3 ? ' collection' : '')}
        data-length={n}
        role="group"
        aria-label={n > 1 ? '选择封面下方的播放次数切换版本' : '散场曲的封面'}
      >
        {x.editions.map((entry, j) => {
          const place = chosen === j ? 0 : j < chosen ? j + 1 : j;
          const label = (entry.dancer || '版本 ' + (j + 1)) + (/Class Ver/i.test(entry.title) ? ' · Class' : '');
          const caption = (
            <>
              <span>{label}</span>
              <b>{num(entry.count)} 次</b>
            </>
          );
          return (
            <div key={entry.id} data-place={place} style={placeCover(place, n - 1)} className="edition">
              <SongLink id={entry.id} label={entry.title + ' · ' + label} className="edition-photo">
                <Photo song={entry} />
              </SongLink>
              {n === 1 ? (
                <span className="edition-line">{caption}</span>
              ) : (
                <button
                  className="edition-line"
                  type="button"
                  title="查看这个版本"
                  aria-label={entry.title + '，' + label + '，播放 ' + num(entry.count) + ' 次'}
                  aria-pressed={place === 0}
                  onClick={() => select(j)}
                >
                  {caption}
                </button>
              )}
            </div>
          );
        })}
      </div>
    </>
  );
}
