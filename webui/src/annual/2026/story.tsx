import { Button } from '@fluentui/react-components';
import { ArrowRightRegular } from '@fluentui/react-icons';
import type { ReactNode } from 'react';
import { Eye, Thought, Photo, SongLink, Illustrated, Sparks } from './artwork';
import {
  date,
  elapsed,
  fileSize,
  focusOnPlays,
  hasCalendar,
  motionOK,
  num,
  isReportYear,
  farewell,
  reportPeriod,
  sourceLabel,
  time12,
  titleWidth,
  units,
  when,
  type Song,
  type Report,
  type Transfers,
} from './model';

function Intro({ report, compact }: { report: Report; compact: boolean }) {
  const { swd: s, music: v } = report;
  const first = v ?? s;
  const period = isReportYear() ? '今年' : '2026 年';
  if (!first) {
    if (report.historyUnavailable) return '暂时无法读取 SWD 的传送记录';
    return isReportYear() ? '还没有找到今年的视频传送记录' : '还没有找到 2026 年的视频传送记录';
  }
  if (compact)
    return (
      <>
        {date(first.first)}
        {when(first.first)} {time12(first.first)}，
        {first.firstTitle ? (
          <>
            {v ? '舞池里播放了' : 'SWD 传送了'}
            <br />
            <b>
              《<SongLink id={v ? v.firstSong?.id : s?.firstID}>{first.firstTitle}</SongLink>》
            </b>
            {!v && '的视频'}
          </>
        ) : v ? (
          '舞池里响起了音乐'
        ) : (
          'SWD 开始为你传送舞曲视频'
        )}
        {v && (v.count > 1 || !first.firstTitle) && (
          <>
            <br />
            这一天，舞池里一共播放了 <b>{num(v.count)} 次</b>舞曲
          </>
        )}
        {s && (
          <>
            <br />
            SWD 当天传送了 <b>{fileSize(s.bytes)}</b> 的视频
          </>
        )}
        {!v && s && s.timed === s.count && !s.responses[3] && (
          <>
            <br />
            {s.timed === 1 ? '这次请求' : '这 ' + num(s.timed) + ' 次请求都'}在 1 秒内开始传送
          </>
        )}
      </>
    );
  const once = s && focusOnPlays(report);
  return (
    <>
      {s && !once ? (
        s.days === 1 ? (
          date(s.first) + '，SWD 传送了舞曲视频'
        ) : (
          <>
            {period}有 <b>{s.days} 天</b>，SWD 为你传送了舞曲视频
          </>
        )
      ) : (
        <>
          {period}，舞池里播放过 <b>{num(v!.songs)} 首</b>舞曲
        </>
      )}
      <br />
      {once ? (
        <>
          {date(s.first)}，SWD 为你传送了 <b>{fileSize(s.bytes)}</b> 的视频
        </>
      ) : v?.repeat && v.repeat.times.length >= 3 && v.repeat.ties === 1 ? (
        <>
          {date(v.repeat.date)}，有一首歌播了 <b>{v.repeat.times.length} 次</b>
        </>
      ) : v ? (
        <>
          {s ? '舞池里一共播放了' : '共播放了'} <b>{num(v.count)} 次</b>{s && '舞曲'}
        </>
      ) : (
        <>
          SWD 一共为你传送了 <b>{fileSize(s!.bytes)}</b> 的视频
        </>
      )}
    </>
  );
}

export function Cover({ report, compact, children }: { report: Report; compact: boolean; children: ReactNode }) {
  return (
    <div className="copy">
      <Eye>
        2026 年度报告<span className="cutoff">{reportPeriod(report.through)}</span>
      </Eye>
      <h1>
        Wanna<span className="brand-dance">Dance</span>
        <span className="seal-star" aria-hidden="true" />
      </h1>
      <svg className="swoosh" viewBox="0 0 386 34" preserveAspectRatio="none" aria-hidden="true">
        <path d="M5 25Q150 -3 380 12Q202 10 104 31Q132 20 231 12Q103 16 5 30Z" fill="currentColor" />
      </svg>
      <p className="intro">
        <Intro report={report} compact={compact} />
      </p>
      {children}
    </div>
  );
}

export function Meet({ swd: s, music: v, title }: Report & { title: string }) {
  const ref = (s ?? v)!,
    t = ref.first,
    song = s ? s.firstPlay : v?.firstSong;
  const trackID = song?.id ?? s?.firstID;
  const track = song?.title || ref.firstTitle,
    m = t.slice(5, 7),
    d = t.slice(8, 10);
  const warm = s
    ? s.days >= 30
      ? '从那天起，我们又在舞池见了好多次'
      : '很高兴在舞池里遇见你'
    : t.slice(5, 10) === '01-01'
      ? '新年的第一天，舞池里就响起了音乐'
      : '就从这一天说起吧';
  return (
    <>
      <div className="copy">
        <Eye>{title}</Eye>
        <h2>
          {date(t)}
          <br />
          {when(t)} <em>{time12(t)}</em>
        </h2>
        {track && (
          <p>
            {s ? (song ? '当时舞池里正在播放' : '当时 SWD 传送的舞曲是') : '那时舞池里正在播放'}
            <br />
            <strong className={track.length > 22 ? 'long-track' : ''}>
              <SongLink id={trackID}>{track}</SongLink>
            </strong>
          </p>
        )}
        {s ? (
          <p>
            这一天，SWD 为你传送了 <b>{fileSize(s.firstBytes)}</b> 的舞曲视频
          </p>
        ) : (
          v &&
          v.firstDaySongs > 1 && (
            <p>
              这一天，舞池里播放过 <b>{num(v.firstDaySongs)} 首</b>舞曲
            </p>
          )
        )}
        <Thought>{warm}</Thought>
      </div>
      <div className="art ticket-art">
        <div className="orbitdash" />
        {song && (
          <SongLink className="ticketpic" id={song.id} label={song.title}>
            <Photo song={song} />
          </SongLink>
        )}
        <div className="stub">
          <div className="stublid" aria-hidden="true">
            <b>SWD</b>
            <span>ADMIT ONE</span>
            <b>{t.slice(0, 4)}</b>
          </div>
          <div className="stubmain">
            <div className="ticketdate" aria-hidden="true">
              {m}
              <span>/</span>
              {d}
            </div>
            <div className="ticket-detail" aria-hidden="true">
              <span>WannaDance</span>
              <span>{t.slice(-8)}</span>
            </div>
            <div className="ticket-name">
              {track && titleWidth(track) <= 19 ? <SongLink id={trackID}>{track}</SongLink> : 'Still Wanna Dance'}
            </div>
            <div className="stamp" aria-hidden="true">
              SWD
              <br />
              <small>{s ? 'FIRST LOG' : 'FIRST PLAY'}</small>
            </div>
          </div>
          <div className="perforation" />
          <div className="ticketfoot" aria-hidden="true">
            <div className="barcode" />
            <span>
              {m} {d}
              <br />
              {t.slice(11, 13)} {t.slice(14, 16)}
            </span>
          </div>
        </div>
        <Sparks />
      </div>
    </>
  );
}

export function Pulse({ s, open }: { s: Transfers; open: () => void }) {
  const ex = s.example,
    t = s.median,
    fast = s.timed - s.responses[3];
  const source =
    ex && ({ file: '本地文件', cache: '临时缓存', mixed: '本地视频和临时缓存' } as Record<string, string>)[ex.source];
  const digits = t >= 1000 ? (t / 1000).toFixed(2) : t < 0.005 ? '<0.01' : t.toFixed(2);
  const duration = ex?.ms ?? t;
  const warm =
    ex && when(ex.at) === '凌晨'
      ? '原来，我们在凌晨也见过面'
      : duration < 10
        ? '一眨眼，视频就开始传送了'
        : '希望每一次等待，都能再短一点';
  return (
    <>
      <div className="copy">
        <Eye>{ex ? date(ex.at) + ' · ' + when(ex.at) + ' ' + time12(ex.at) : '舞曲视频请求'}</Eye>
        <h2>
          为了让你<br />
          <em>少等一会儿</em>
        </h2>
        {ex && (
          <Illustrated song={ex}>
            《<SongLink id={ex.id}>{ex.title}</SongLink>》<br />
            {source ? fileSize(ex.bytes) + ' 视频来自' + source : 'SWD 为你传送了 ' + fileSize(ex.bytes) + ' 的视频'}
          </Illustrated>
        )}
        {ex || s.timed === 1 ? (
          <p className="time-summary">
            {ex ? '这一次，' : ''}从收到请求到开始传送，SWD 用了 <b>{elapsed(duration)}</b>
          </p>
        ) : (
          <p>
            从 SWD 收到视频请求
            <br />
            到发出第一段视频，用了多久？
          </p>
        )}
        <Thought>{warm}</Thought>
      </div>
      <div className="art pulse-art">
        <div className="speed">
          <div className="ms-label">{s.timed === 1 ? '这一次的用时' : '响应时间中位数'}</div>
          <div className={digits.length > 4 ? 'ms wide' : 'ms'}>
            {digits}
            <span>{t >= 1000 ? ' s' : ' ms'}</span>
          </div>
          <button
            type="button"
            className="retrace"
            aria-label="重播传送动画"
            onClick={(e) => {
              if (motionOK())
                for (const a of e.currentTarget.getAnimations({ subtree: true })) {
                  a.cancel();
                  a.play();
                }
            }}
          >
            <span className="tracebox">
              <svg className="trace" viewBox="0 0 440 95" aria-hidden="true" preserveAspectRatio="none">
                <path className="midline" d="M0 48H440" />
                <path
                  className="line"
                  pathLength="760"
                  d="M0 48H62L72 40L79 54L85 48H123L130 32L141 65L150 12L162 88L174 1L187 76L194 16L205 58L213 36L222 49L230 48H275L283 43L292 54L300 48H440"
                />
                <circle cx="300" cy="48" r="5" />
              </svg>
            </span>
          </button>
          <div className="trace-label">
            <b>收到请求</b>
            <b>开始传送</b>
          </div>
        </div>
        <div className="median">
          {s.timed === 1 ? (
            '这次计时只到 SWD 发出第一段视频为止'
          ) : fast === s.timed ? (
            <>
              有 <b>{num(s.timed)} 次</b> 请求记录了响应时间
              <br />
              每一次，SWD 都在 <b>1 秒内</b> 开始传送
            </>
          ) : (
            <>
              SWD 记录了 <b>{num(s.timed)} 次</b> 请求的用时
              <br />
              {fast ? (
                <>
                  其中 <b>{num(fast)} 次</b> 在 <b>1 秒内</b> 开始传送
                </>
              ) : (
                '从收到请求到开始传送都超过了 1 秒'
              )}
            </>
          )}
        </div>
        {s.timed > 1 && (
          <Button appearance="transparent" className="timing-btn" aria-haspopup="dialog" onClick={open}>
            <span>查看响应时间分布</span>
            <ArrowRightRegular />
          </Button>
        )}
      </div>
    </>
  );
}

export function Volume({ s, top, title }: { s: Transfers; top?: Song; title: string }) {
  const ready = s.readyBytes > 0;
  const ratio = top?.size && ready ? Math.round(s.readyBytes / top.size) : 0;
  const [result, suffix] = units(ready ? s.readyBytes : s.bytes);
  return (
    <>
      <div className="copy">
        <Eye>{title}</Eye>
        <h2 className="bigvalue">
          <em>{result}</em>
          <small> {suffix}</small>
        </h2>
        {ready ? (
          <p>
            SWD 为你传送了 <b>{fileSize(s.bytes)}</b> 的视频
            <br />
            {s.tagged < s.count ? '其中至少有 ' : '其中有 '}
            <b>{fileSize(s.readyBytes)}</b> 来自{sourceLabel(s)}
          </p>
        ) : (
          <p>
            SWD 在 <b>{s.days} 天</b> 里响应了 <b>{num(s.count)} 次</b> 视频请求，
            <br />
            一共为你传送了 <b>{fileSize(s.bytes)}</b> 的视频
          </p>
        )}
        {top && ratio >= 2 ? (
          <p>
            相当于把《<SongLink id={top.id}>{top.title}</SongLink>》<br />
            从头到尾传送约 <b>{num(ratio)} 次</b>
          </p>
        ) : ready ? (
          <p>
            有 <b>{num(s.readyCount)} 次</b> 视频请求
            <br />
            SWD 直接从{sourceLabel(s)}读取了所需的部分
          </p>
        ) : (
          s.days > 1 && (
            <p>
              {date(s.peak.date)} 的请求最多，共 <b>{num(s.peak.count)} 次</b>
            </p>
          )
        )}
        <Thought>{ready ? '愿你每支舞都能从第一拍跳到最后一拍' : '希望这些舞曲，给你留下了好回忆'}</Thought>
      </div>
      <div className="art pile" aria-hidden="true">
        <div className="records">
          {Array.from({ length: 22 }, (_, i) => (
            <span key={i} style={{ top: 61 - i * 2.28 + '%', animationDelay: i * 31 + 'ms' }} />
          ))}
        </div>
        <div className="top-disc" />
        <div className="multiples">{ratio >= 2 ? '×' + num(ratio) : num(ready ? s.readyCount : s.count) + ' 次'}</div>
        <Sparks />
      </div>
    </>
  );
}

export function End({ report, children }: { report: Report; children: ReactNode }) {
  const { swd: s, music: v } = report;
  const playlist = focusOnPlays(report) ? v : null;
  const span = (playlist ?? s)!;
  const first = s?.firstPlay?.title || s?.firstTitle,
    last = s?.lastTitle;
  const ends = first && last && first !== last && [first, last].every((name) => titleWidth(name) <= 23);
  return (
    <>
      <div className="copy">
        <div className="closecopy">
          <Eye>
            {date(span.first)}
            {span.days > 1 ? ' 至 ' + date(span.last) : ''}
          </Eye>
          <h2>
            {playlist ? '有舞曲相伴的' : '和 SWD 一起的'}
            <br />
            <em>{span.days > 1 ? num(span.days) + ' 天' : '这一天'}</em>
          </h2>
          {s && !playlist && ends ? (
            <p>
              从《<SongLink id={s.firstPlay?.id ?? s.firstID}>{first}</SongLink>》<br />
              到《<SongLink id={s.lastID}>{last}</SongLink>》
            </p>
          ) : s ? (
            <p>
              {playlist && date(s.first) + '，'}
              SWD 共响应了 <b>{num(s.count)} 次</b> 视频请求
            </p>
          ) : null}
          {v && !hasCalendar(v) && (
            <p>
              {s && v.days === 1 && date(v.first) + '，'}
              舞池里播放过 <b>{num(v.songs)} 首</b>舞曲
              {v.count > v.songs && (
                <>
                  ，共播放了 <b>{num(v.count)} 次</b>
                </>
              )}
            </p>
          )}
          {!s && (
            <p>
              {v?.firstSong && titleWidth(v.firstSong.title) <= 23 ? (
                <>
                  播放记录里的第一首舞曲是
                  <br />《<SongLink id={v.firstSong.id}>{v.firstSong.title}</SongLink>》
                </>
              ) : (
                '记录里的第一首歌，在' + when(span.first) + ' ' + time12(span.first) + ' 响起'
              )}
            </p>
          )}
          <Thought>{farewell()}</Thought>
        </div>
        {children}
      </div>
      <div className="art finalart" aria-hidden="true">
        <span>
          Still Wanna
          <br />
          <em>Dance?</em>
        </span>
      </div>
    </>
  );
}
