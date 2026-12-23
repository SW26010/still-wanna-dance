import { useState, useRef } from 'react';
import { Button } from '@fluentui/react-components';
import { ChevronLeftRegular, ChevronRightRegular } from '@fluentui/react-icons';
import { Eye, Thought, Illustrated, Tile, SongLink } from './artwork';
import {
  date,
  clock,
  fileSize,
  isReportYear,
  month,
  motionOK,
  num,
  pad,
  vars,
  type Music,
  type Transfers,
  type Month,
} from './model';

export function Calendar({ source: r }: { source: Music | Transfers }) {
  const v = 'songs' in r ? r : null,
    seq = r.streak,
    daily = !!r.daily?.length;
  const series: Month[] = daily ? r.daily!.map((day) => ({ key: day.date, count: day.count, days: 1 })) : r.months;
  const peak = Math.max(...series.map((entry) => entry.count));
  // A refreshed SWD snapshot can switch from daily to monthly buckets.
  const [selectedKey, select] = useState<string>();
  const item = series.find((m) => m.key === selectedKey) ?? series.find((m) => m.count === peak)!,
    song = item.highlight;
  const newYear = v?.first.startsWith('2026-01-01') && v.firstSong;
  const label = (a: Month) => (daily ? date(a.key) : month(a.key));
  const unit = v ? ' 次播放' : ' 次请求';
  const daysInMonth = new Date(Number(item.key.slice(0, 4)), Number(item.key.slice(5, 7)), 0).getDate();
  const caption =
    item.count !== peak
      ? v
        ? '舞曲记录'
        : '视频传送'
      : daily
        ? '记录最多的一天'
        : item.days === daysInMonth
          ? v
            ? '每天都有播放记录'
            : '每天都用过 SWD'
          : v
            ? '播放次数最多的月份'
            : '请求最多的月份';
  const warm =
    seq.days >= 14
      ? '连着 ' + Math.floor(seq.days / 7) + ' 个星期，一天都没落下'
      : seq.days === 7
        ? '整整一周，天天都有舞曲相伴'
        : r.days >= 200
          ? v
            ? '这一年，舞池里的音乐常常响起'
            : '这一年，我们常在舞池见面'
          : v
            ? daily
              ? '这个月，哪首舞曲让你印象最深？'
              : '哪个月的舞曲最让你怀念？'
            : '有空来跳支舞，哪天都好';
  const dense = daily && series.length > 16;
  function tick(key: string, index: number) {
    if (dense && index % 7 !== 0 && index !== series.length - 1) return '';
    return Number(key.slice(-2));
  }
  return (
    <>
      <div className="copy">
        <Eye>
          {isReportYear() ? '今年' : '2026 年'}
          {v ? '有播放记录的天数' : '使用 SWD 的天数'}
        </Eye>
        <h2 className="bigvalue">
          <em>{num(r.days)}</em>
          <small> 天</small>
        </h2>
        {v ? (
          <Illustrated song={newYear || undefined}>
            {newYear && (
              <>
                元旦播放记录里的第一首舞曲是《<SongLink id={newYear.id}>{newYear.title}</SongLink>》<br />
              </>
            )}
            舞池里播放过 <b>{num(v.songs)} 首</b>舞曲，共播放了 <b>{num(v.count)} 次</b>
          </Illustrated>
        ) : (
          <p>
            SWD 一共响应了 <b>{num(r.count)} 次</b>舞曲视频请求
          </p>
        )}
        {seq.days >= 3 ? (
          <p>
            从 {date(seq.from)} 到 {date(seq.to)}，<br />
            连续 <b>{seq.days} 天</b>
            {v ? ' 都有播放记录' : ' 都有 SWD 视频传送记录'}
          </p>
        ) : (
          <p>
            {date(r.peak.date)}
            {v ? ' 的播放次数最多，共 ' : ' 的视频请求最多，共 '}
            <b>{num(r.peak.count)} 次</b>
          </p>
        )}
        <Thought>{warm}</Thought>
      </div>
      <div className="art calendar-art">
        <div className="chart">
          <div className="chartlabel">
            <span className="monthLabel">{label(item)}</span>
            <span className="chartdesc">{caption}</span>
          </div>
          <div className="monthValue" aria-live="polite">
            {!daily && item.days + ' 天  ·  '}
            {item.distinct ? item.distinct + ' 首舞曲  ·  ' : ''}
            {num(item.count) + unit}
            {!v && item.bytes ? '  ·  ' + fileSize(item.bytes) : ''}
          </div>
          <div
            className={dense ? 'monthbars dense' : 'monthbars'}
            role="group"
            aria-label={daily ? '选择日期' : '选择月份'}
          >
            {series.map((entry, j) => (
              <button
                key={entry.key}
                type="button"
                aria-pressed={entry === item}
                aria-label={label(entry) + '，' + num(entry.count) + unit}
                onClick={() => select(entry.key)}
              >
                <i
                  aria-hidden="true"
                  style={{ height: (78 * entry.count) / peak + '%', animationDelay: j * 21 + 'ms' }}
                />
                <span>{tick(entry.key, j)}</span>
              </button>
            ))}
          </div>
          <div className="month-memory" aria-live="polite">
            {song ? (
              <>
                <Tile song={song} />
                <div className="month-note">
                  <span>当月播放次数最多</span>
                  <b>
                    <SongLink id={song.id}>{song.title}</SongLink>
                  </b>
                </div>
                <b className="month-count">{song.count} 次</b>
              </>
            ) : (
              <span className="charthelp">
                {daily ? '选择日期可查看当天的' : '选择月份可查看当月的'}
                {v ? '播放次数' : '视频请求次数'}
              </span>
            )}
          </div>
        </div>
      </div>
    </>
  );
}

function hourThought(h: number, full: boolean, tied: boolean, common: boolean) {
  if (!full) return tied ? '这几个时段，SWD 都挺忙的' : '这是 SWD 一天里最忙的一小时';
  if (tied) return '有空就来跳支舞，几点都好';
  if (common) return clock(h) + '，像是你和舞池约好的时间';
  if (h < 6) return h < 4 ? '夜深了，还有音乐陪着你' : '天刚亮，就有音乐陪着你';
  if (h < 12) return '上午跳支舞，精神一整天';
  if (h < 18) return '午后留点时间跳舞，真好';
  return '晚上跳支舞，正好放松一下';
}

export function Hours({ source }: { source: Music | Transfers }) {
  const v = 'songs' in source,
    bins = source.hours;
  const peak = Math.max(...bins.map((b) => b.count));
  const peaks = bins
    .map((b, h) => ({ ...b, h }))
    .filter((b) => b.count === peak)
    .sort((a, b) => b.days - a.days || a.h - b.h);
  const { h, days } = peaks[0],
    tied = peaks.length > 1;
  const title = v
    ? tied
      ? '播放次数并列最多的时段'
      : '播放次数最多的时段'
    : tied
      ? '视频请求并列最多的时段'
      : '视频请求最多的时段';
  const [k, select] = useState(h);
  const order = 10 ** Math.floor(Math.log10(peak)),
    height = (Math.ceil((peak / order) * 2) / 2) * order;
  const ceiling = Math.ceil((peak < 10 ? peak : height) / 2) * 2;
  const stat = num(bins[k].count) + (v ? ' 次播放' : ' 次请求') + ' · ' + bins[k].days + ' 天';
  const share = peak / source.count;
  const percentage =
    share < 0.0005 ? '<0.1%' : share < 1 && share > 0.9995 ? '>99.9%' : Number((100 * share).toFixed(1)) + '%';
  return (
    <>
      <div className="copy">
        <Eye>{title}</Eye>
        <h2 className="peak-time">{clock(h)}</h2>
        <p>
          有 <b>{days} 天</b>，{v ? '这一小时里有舞曲播放' : 'SWD 在这一小时里传送过视频'}
          <br />
          {v ? '共播放 ' : '共收到 '}
          <b>{num(peak)} 次</b>
          {!v && ' 请求'}，占总数的 <b>{percentage}</b>
        </p>
        <Thought>{hourThought(h, !!v, tied, days / source.days >= 0.65 && source.days >= 10)}</Thought>
      </div>
      <div
        className="art hour-chart"
        data-daylight={k >= 6 && k < 18 ? 'sun' : 'moon'}
        style={vars({ '--x': ((k + 0.5) / 24) * 100 + '%' })}
      >
        <div className="hour-head" aria-live="polite">
          <div className="clock-orb" aria-hidden="true" />
          <div className="hour-period">
            {pad(k)}:00 – {pad(k + 1)}:00
          </div>
          <div className="hour-stat">
            <b>{num(bins[k].count)}</b>
            {v ? ' 次播放' : ' 次请求'} · {bins[k].days} 天
          </div>
        </div>
        <div className="plot-wrap">
          <div className="hour-y" aria-hidden="true">
            {[ceiling, ceiling / 2, 0].map((n) => (
              <span key={n}>{num(n)}</span>
            ))}
          </div>
          <div className="hour-plot">
            <div className="hour-columns" aria-hidden="true">
              {bins.map(({ count }, j) => (
                <div key={j} className={'hcol' + (count === peak ? ' high' : '') + (j === k ? ' selected' : '')}>
                  <i style={{ height: (count / ceiling) * 100 + '%', ...vars({ '--lag': j * 18 + 'ms' }) }} />
                </div>
              ))}
            </div>
            <div className="hour-axis" aria-hidden="true">
              {[0, 4, 8, 12, 16, 20, 24].map((t) => (
                <span key={t} style={{ left: (t / 24) * 100 + '%' }}>
                  {pad(t)}
                </span>
              ))}
            </div>
            <input
              type="range"
              className="hour-seek"
              min={0}
              max={23}
              value={k}
              onChange={(e) => select(e.currentTarget.valueAsNumber)}
              aria-label={v ? '查看每小时的播放次数和天数' : '查看每小时的视频请求次数和天数'}
              aria-valuetext={k + ' 点到 ' + (k + 1) + ' 点，' + stat}
            />
          </div>
        </div>
        <div className="hour-sub">
          <span className="hour-unit">{v ? '每小时播放次数' : '每小时视频请求次数'}</span>
          <span>滑动查看各时段</span>
        </div>
      </div>
    </>
  );
}

export function Ready({ whole, title }: { whole: Transfers['whole']; title: string }) {
  const days = whole.days!,
    one = days.length === 1,
    cache = whole.count - whole.files;
  const max = Math.max(...days.map((x) => x.count)),
    peaks = days.filter((x) => x.count === max).length;
  const [j, select] = useState(() => days.findIndex((x) => x.count === max));
  const { date: d, count: n } = days[j];
  const sheet = useRef<HTMLDivElement>(null);
  const weekday = '星期' + '日一二三四五六'[new Date(d + 'T00:00:00Z').getUTCDay()];
  const caption = one
    ? n === 1
      ? '记录在这一天'
      : '都在这一天'
    : n === max && peaks !== days.length
      ? peaks > 1
        ? '这一天并列最多'
        : days.length + ' 天里，这天最多'
      : '全程没等下载';
  const summary = date(d) + '，' + weekday + '，' + num(n) + ' 次，第 ' + (j + 1) + ' 天，共 ' + days.length + ' 天';
  function turn(i: number) {
    if (i < 0 || i >= days.length) return;
    select(i);
    if (motionOK())
      sheet.current?.animate(
        [
          { transform: 'perspective(600px) rotateX(-24deg)', opacity: 0.65 },
          { transform: 'perspective(600px) rotateX(0)', opacity: 1 },
        ],
        { duration: 245, easing: 'ease-out' }
      );
  }
  return (
    <>
      <div className="copy">
        <Eye>{title}</Eye>
        <h2 className="bigvalue">
          <em>{num(whole.count)}</em>
          <small> 次</small>
        </h2>
        <p>
          {!whole.files ? (
            <>
              从第一秒到最后一秒，
              <br />
              视频都来自 SWD 的临时缓存
            </>
          ) : !cache ? (
            <>
              这些舞曲视频都已保存在你的电脑上
              <br />
              SWD 直接读取了完整的视频文件
            </>
          ) : (
            <>
              其中 <b>{num(cache)} 次</b>，视频全程来自临时缓存
              <br />
              另有 <b>{num(whole.files)} 次</b>，读的是已保存的完整视频
            </>
          )}
        </p>
        <Thought>你只管记舞步，视频交给 SWD</Thought>
      </div>
      <div className="art readiness">
        <div className={one ? 'daypad one-date' : 'daypad'}>
          <div className="pad-paper" ref={sheet} aria-live="polite">
            <div className="pad-date">
              {one ? month(d) : date(d)} · {weekday}
            </div>
            <div className={'pad-count' + (n >= 1000 && !one ? ' many' : '')}>
              {one ? Number(d.slice(8, 10)) : num(n)}
              <small>{one ? ' 日' : ' 次'}</small>
            </div>
            <div className="pad-caption">{caption}</div>
          </div>
          <div className="pad-rings" aria-hidden="true">
            <i />
            <i />
          </div>
        </div>
        {!one && (
          <div className="browse-days" role="group" aria-label="翻看每天完整传送且无需等下载的次数">
            <Button
              appearance="transparent"
              className="prev-date"
              aria-label="前一个有记录的日子"
              disabledFocusable={j === 0}
              onClick={() => turn(j - 1)}
            >
              <ChevronLeftRegular />
            </Button>
            <div className="daily">
              <div className="day-bars" aria-hidden="true">
                {days.map((item, i) => (
                  <i
                    key={item.date}
                    className={i === j ? 'active' : ''}
                    style={{ height: (item.count / max) * 100 + '%' }}
                  />
                ))}
              </div>
              <input
                type="range"
                className="day-seek"
                min={0}
                max={days.length - 1}
                value={j}
                onChange={(e) => select(e.currentTarget.valueAsNumber)}
                aria-label="选择日期，查看当天的完整传送次数"
                aria-valuetext={summary}
              />
            </div>
            <Button
              appearance="transparent"
              className="next-date"
              aria-label="后一个有记录的日子"
              disabledFocusable={j === days.length - 1}
              onClick={() => turn(j + 1)}
            >
              <ChevronRightRegular />
            </Button>
          </div>
        )}
      </div>
    </>
  );
}
