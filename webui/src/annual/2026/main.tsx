import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { Button, Checkbox, FluentProvider, Spinner, webDarkTheme } from '@fluentui/react-components';
import { ImageRegular, ArrowLeftRegular, ArrowRightRegular, MailRegular } from '@fluentui/react-icons';
import { request } from '../../api';
import { album, SongLink, Pictures, Sparks, Thought, usePictures } from './artwork';
import { paperTexture } from './canvas';
import { Calendar, Hours, Ready } from './charts';
import { printEnvelope } from './envelope';
import { api, chapters, focusOnPlays, hour, pad, vars, type Panel, type Report, type Song } from './model';
import { MusicButton, prepareMusic } from './music';
import { Panels } from './panels';
import { watchScene } from './scenery';
import { Series } from './series';
import { Coda, Night, Repeat, Track, WarmUp } from './songs';
import { Cover, End, Meet, Pulse, Volume } from './story';
import './styles.css';

type ReadNotice = 'noMusic' | 'failed';

function Book({
  report,
  children,
  start,
  busy,
  notice,
}: {
  report: Report;
  children: ReactNode;
  start?: () => Promise<Report | undefined>;
  busy: boolean;
  notice?: ReadNotice;
}) {
  const { swd: s, music: v } = report;
  const { pages, calendar, hours } = chapters(report),
    compact = !pages.includes('end');
  const [selected, select] = useState('cover');
  const [panel, setPanel] = useState<Panel | null>(null);
  const [showName, setShowName] = useState(true);
  const [favorite, setFavorite] = useState<Song>();
  const [logoReady, setLogoReady] = useState(false);
  const deck = useRef<HTMLDivElement>(null),
    logo = useRef<HTMLImageElement>(null),
    envelope = useRef<HTMLCanvasElement>(null);
  const forward = useRef<HTMLButtonElement>(null),
    focusBefore = useRef<HTMLElement | null>(null);
  const swipe = useRef<{ x: number; y: number } | null>(null);
  const index = Math.max(0, pages.indexOf(selected)),
    page = pages[index],
    last = index === pages.length - 1,
    one = pages.length === 1 || !!start;
  const poster = !start && last && !!(s || v);
  const endsOnCover = !start && pages.length === 1 && !report.letterTicket;
  const closing = s || v ? '下次，舞池见！' : report.historyUnavailable ? '' : '期待在舞池里遇见你';
  const sunny = !!v?.moment && hour(v.moment.at) >= 6;
  const pictures = usePictures(report, page, panel === 'poster', favorite);
  const covers = album(report);
  const [front, back] = covers.map((song) => pictures.get(song.id));
  useLayoutEffect(() => watchScene(deck.current!), [page, sunny, report]);
  useLayoutEffect(() => {
    const date = s?.first;
    printEnvelope(
      envelope.current!,
      logo.current!,
      [front, back],
      date ? date.slice(5, 7) + ' / ' + date.slice(8, 10) : '2026'
    );
  }, [s, front, back, logoReady]);

  function open(kind: Panel) {
    focusBefore.current = document.activeElement as HTMLElement | null;
    setPanel(kind);
  }
  function close() {
    setPanel(null);
    setFavorite(undefined);
    requestAnimationFrame(() => focusBefore.current?.focus({ preventScroll: true }));
  }
  function go(i: number) {
    if (panel || start || i < 0 || i >= pages.length || index === i) return;
    if (document.activeElement?.closest('.stage') || (!i && document.activeElement?.closest('.back')))
      forward.current?.focus({ preventScroll: true });
    select(pages[i]);
    if (window.scrollY > 0) window.scrollTo(0, 0);
  }
  useEffect(() => {
    function key(e: KeyboardEvent) {
      if (
        panel ||
        e.defaultPrevented ||
        e.altKey ||
        e.ctrlKey ||
        e.metaKey ||
        (e.target instanceof HTMLInputElement && e.target.type === 'range')
      )
        return;
      const to = (
        { ArrowRight: index + 1, ArrowLeft: index - 1, Home: 0, End: pages.length - 1 } as Record<string, number>
      )[e.key];
      if (to !== undefined) {
        e.preventDefault();
        go(to);
      }
    }
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  });
  function down(event: PointerEvent) {
    swipe.current =
      !panel && event.isPrimary && event.button === 0 && !(event.target as Element).closest('button,input,label,a')
        ? { x: event.clientX, y: event.clientY }
        : null;
  }
  function up(event: PointerEvent) {
    const start = swipe.current;
    swipe.current = null;
    if (!start) return;
    const dx = event.clientX - start.x;
    if (Math.abs(dx) > 50 && Math.abs(dx) > Math.abs(event.clientY - start.y) * 1.6) go(index + (dx > 0 ? -1 : 1));
  }
  const labels: Record<string, string> = {
    cover: '封面',
    meet: s ? '这一年，SWD 记得的第一次相遇' : '播放记录里的第一首舞曲',
    calendar: calendar === v ? '舞曲播放记录' : 'SWD 视频请求记录',
    hours: hours === v ? '播放次数最多的时段' : '请求视频最多的时段',
    warmup: '热身曲播放记录',
    series: '播放最多的舞曲系列',
    repeat: '单日播放次数最多的舞曲',
    track: '舞曲播放排行',
    night: '舞曲的播放时间',
    pulse: '为了让你少等一会儿',
    ready: s && s.whole.files === s.whole.count ? '有些舞曲，早就准备好了' : '这些视频，刚好都准备好了',
    volume: s?.readyBytes ? '直接从本地读取的视频量' : 'SWD 传送的视频总量',
    coda: '散场曲',
    end: focusOnPlays(report) ? '有舞曲相伴的日子' : 'SWD 陪伴你的日子',
  };
  function chapter(id: string) {
    const letter = !start && id === pages[pages.length - 1] && report.letterTicket && (
      <div className="end-actions">
        <Button className="letter-btn" aria-haspopup="dialog" onClick={() => open('letter')}>
          <MailRegular />
          作者寄语
        </Button>
      </div>
    );
    switch (id) {
      case 'cover':
        return (
          <>
            <Cover report={report} compact={compact}>
              {notice && (
                <p className="warning" role="status">
                  {notice === 'noMusic'
                    ? '没有找到这段时间的 WannaDance 播放记录'
                    : '暂时无法读取 VRCX 播放记录，刷新后可重试'}
                </p>
              )}
              {endsOnCover && !busy && notice !== 'failed' && closing && <Thought>{closing}</Thought>}
              {children}
              {letter}
            </Cover>
            <div className="art heroart">
              <div className="aura" />
              <canvas ref={envelope} className="envelope" width={1320} height={1320} />
              {covers.map((song, i) => (
                <SongLink key={i} className={'insert insert-' + i} id={song.id} label={song.title} />
              ))}
              <Sparks third />
            </div>
          </>
        );
      case 'meet':
        return <Meet {...report} title={labels.meet} />;
      case 'calendar':
        return <Calendar source={calendar!} />;
      case 'hours':
        return <Hours source={hours!} />;
      case 'warmup':
        return <WarmUp {...v!.warmUp!} />;
      case 'series':
        return <Series entries={v!.series!} />;
      case 'repeat':
        return <Repeat song={v!.repeat!}>{letter}</Repeat>;
      case 'track':
        return <Track {...v!} />;
      case 'night':
        return <Night moment={v!.moment!} />;
      case 'pulse':
        return <Pulse s={s!} open={() => open('responses')} />;
      case 'ready':
        return <Ready whole={s!.whole} title={labels.ready} />;
      case 'volume':
        return <Volume s={s!} title={labels.volume} top={pages.includes('track') ? v?.rank[0] : undefined} />;
      case 'coda':
        return <Coda coda={v!.coda!} withSWD={!!s} />;
      case 'end':
        return <End report={report}>{letter}</End>;
    }
  }
  async function advance() {
    if (busy) return;
    if (start) {
      const result = await start();
      if (result) {
        select(chapters(result).pages[1] ?? 'cover');
        if (window.scrollY > 0) window.scrollTo(0, 0);
      }
    } else if (poster) open('poster');
    else go(index + 1);
  }
  return (
    <Pictures.Provider value={pictures}>
      <div
        ref={deck}
        className="deck"
        data-chapter={page}
        data-short={compact ? 'mini' : 'no'}
        data-sun={sunny ? 'yes' : 'no'}
        data-modal={!!panel}
        onPointerDown={down}
        onPointerUp={up}
        onPointerCancel={() => {
          swipe.current = null;
        }}
      >
        <div className="ambient" aria-hidden="true" />
        <canvas className="scenery" aria-hidden="true" />
        <div className="dust" aria-hidden="true" />
        <div className="layout">
          <header className="mast">
            <div className="wordmark">
              <img ref={logo} onLoad={() => setLogoReady(true)} src="/assets/logo.svg" alt="" />
              <b>SWD</b>
              <span>STILL WANNA DANCE</span>
            </div>
            <MusicButton quiet={panel === 'letter'} />
          </header>
          <main className="stage">
            {pages.map((id) => (
              <section
                key={id === 'cover' ? id : id + !!v}
                data-id={id}
                className={'scene ' + (id === 'cover' ? 'front' : id === 'calendar' ? 'memory' : id)}
                aria-label={labels[id]}
                hidden={page !== id}
              >
                {chapter(id)}
              </section>
            ))}
          </main>
          <footer className="transport">
            <div className="trackpos" hidden={one}>
              <b className="at">{pad(index + 1)}</b>
              <span>/</span>
              <span className="length">{pad(pages.length)}</span>
            </div>
            <nav aria-label="回顾章节" className="markers" hidden={one}>
              {pages.map((id, j) => (
                <button
                  key={id}
                  type="button"
                  data-target={id}
                  aria-label={'第 ' + (j + 1) + ' 页，' + labels[id]}
                  aria-current={index === j ? 'step' : undefined}
                  className={j < index ? 'past' : ''}
                  onClick={() => go(j)}
                />
              ))}
            </nav>
            <div className="navkeys">
              <Button className="back" aria-label="上一页" hidden={!index} onClick={() => go(index - 1)}>
                <ArrowLeftRegular />
              </Button>
              <Button
                ref={forward}
                className={poster ? 'forward poster-btn' : 'forward'}
                hidden={endsOnCover && !poster}
                aria-haspopup={poster ? 'dialog' : undefined}
                disabledFocusable={busy}
                aria-busy={busy}
                onClick={advance}
              >
                <span>
                  {busy ? '正在读取…' : poster ? '我的年度海报' : !index ? '开启回顾' : '下一页'}
                </span>
                {busy ? (
                  <Spinner size="tiny" />
                ) : poster ? (
                  <ImageRegular />
                ) : (
                  <ArrowRightRegular />
                )}
              </Button>
            </div>
          </footer>
        </div>
        <div className="reader" role="status" aria-live="polite">
          {start ? '封面' : `第 ${index + 1} 页，共 ${pages.length} 页，${labels[page]}`}
        </div>
      </div>
      <Panels
        kind={panel}
        close={close}
        logo={logoReady ? logo.current! : undefined}
        envelope={envelope.current!}
        report={report}
        showName={showName}
        onShowName={setShowName}
        favorite={favorite}
        onFavorite={setFavorite}
      />
    </Pictures.Provider>
  );
}

function App() {
  const [base, setBase] = useState<Report>();
  const [full, setFull] = useState<Report>();
  const [includeVRCX, setIncludeVRCX] = useState(true);
  const [notice, setNotice] = useState<ReadNotice>();
  const [busy, setBusy] = useState(false);
  const [fibres, setFibres] = useState('');
  const pending = useRef<AbortController | null>(null);
  async function read(vrcx: boolean): Promise<Report | undefined> {
    pending.current?.abort();
    setNotice(undefined);
    setBusy(true);
    const controller = new AbortController();
    pending.current = controller;
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(32000)]);
    try {
      const data = await request<Report>(api, vrcx ? { vrcx: true } : undefined, signal);
      if (controller.signal.aborted) return;
      if (!vrcx) setBase(data);
      else if (data.music) {
        setFull(data);
        return data;
      } else {
        setBase(data);
        setNotice('noMusic');
      }
    } catch {
      if (controller.signal.aborted) return;
      if (vrcx) setBase((current) => current && { ...current, vrcxAvailable: false });
      setNotice('failed');
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  useEffect(() => {
    read(false);
    void prepareMusic().catch(() => {});
    const release = paperTexture(setFibres);
    return () => {
      pending.current?.abort();
      release();
    };
  }, []);
  return (
    <FluentProvider id="annual" theme={webDarkTheme} style={vars({ '--fibres': fibres || 'none' })}>
      {base ? (
        <Book
          report={full ?? base}
          busy={busy}
          notice={notice}
          start={base.vrcxAvailable && includeVRCX && !full ? () => read(true) : undefined}
        >
          {base.vrcxAvailable && (
            <div className="consent">
              <Checkbox
                checked={includeVRCX}
                label="加入 VRCX 播放记录"
                onChange={(_, data) => {
                  setIncludeVRCX(!!data.checked);
                  if (!data.checked) {
                    pending.current?.abort();
                    setBusy(false);
                    setFull(undefined);
                    setNotice(undefined);
                  }
                }}
              />
            </div>
          )}
        </Book>
      ) : (
        <main className="pending">
          {notice === 'failed' ? (
            <>
              <p role="alert">暂时无法读取报告，请确认 SWD 仍在运行</p>
              <Button className="forward" onClick={() => read(false)}>
                重试
              </Button>
            </>
          ) : (
            <Spinner label="正在整理舞池里的回忆…" />
          )}
        </main>
      )}
    </FluentProvider>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
