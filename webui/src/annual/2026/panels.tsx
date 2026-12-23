import { useContext, useEffect, useRef, useState } from 'react';
import { Button, Checkbox, Dialog, DialogSurface, DialogTitle, Input } from '@fluentui/react-components';
import { ArrowDownloadRegular, DismissRegular } from '@fluentui/react-icons';
import { request } from '../../api';
import type { LibraryPage } from '../../types';
import { Pictures } from './artwork';
import { api, elapsed, num, vars, type Panel, type Report, type Song, type Transfers } from './model';
import { drawPoster, posterHeight, posterWidth } from './poster';

function Responses({ s }: { s: Transfers }) {
  const labels = ['10 毫秒以内', '10 至 100 毫秒', '100 毫秒至 1 秒', '超过 1 秒'];
  const peak = Math.max(...s.responses);
  return (
    <div className="notes">
      <p className="response-scope">
        {s.timed === s.count
          ? '全部 ' + num(s.timed) + ' 次请求都有计时'
          : num(s.count) + ' 次请求中有 ' + num(s.timed) + ' 次记录了用时'}
      </p>
      <p className="middle-time">
        响应时间中位数<b>{elapsed(s.median)}</b>
      </p>
      <ol className="response-bars" aria-label="各用时范围内的视频请求次数">
        {s.responses.map((count, i) => (
          <li key={labels[i]}>
            <span className="bin-label">{labels[i]}</span>
            <span className="bar-space" aria-hidden="true">
              <i style={{ width: (count / peak) * 100 + '%', ...vars({ '--delay': i * 55 + 'ms' }) }} />
            </span>
            <b>{num(count)} 次</b>
          </li>
        ))}
      </ol>
      <p className="response-note">从 SWD 收到请求算到发出第一段视频为止，不含播放器的缓冲时间</p>
    </div>
  );
}

function Letter({ ticket }: { ticket: string }) {
  const [text, setText] = useState<string[]>();
  useEffect(() => {
    const controller = new AbortController();
    request<string[]>(api + '/letter', { ticket }, AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]))
      .then(setText)
      .catch(() => {
        if (!controller.signal.aborted) setText([]);
      });
    return () => controller.abort();
  }, [ticket]);
  return (
    <div className="letter-paper">
      <article className="stationery">
        {text?.length ? (
          <div className="lettertext">
            <div className="letter-greeting">{text[0]}</div>
            {text.slice(1, -1).map((paragraph, i) => (
              <p key={i}>{paragraph}</p>
            ))}
            <div className="letter-foot">
              <div className="signoff">{text.at(-1)}</div>
            </div>
          </div>
        ) : (
          <p role="status">{text ? '暂时无法打开寄语，请刷新页面后重试' : '正在拆信…'}</p>
        )}
      </article>
    </div>
  );
}

function FavoriteSearch({ choose }: { choose: (song: Song) => void }) {
  const [text, setText] = useState('');
  const [offset, setOffset] = useState(0);
  const [result, setResult] = useState<LibraryPage>();
  const [error, setError] = useState(false);
  const query = text.trim();
  useEffect(() => {
    if (!query) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      const q = /^[1-9]\d*$/.test(query) ? 'id:' + query : query;
      const path = 'library?' + new URLSearchParams({ view: 'songs', q, offset: String(offset) });
      try {
        const data = await request<LibraryPage>(path, undefined, AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]));
        if (!controller.signal.aborted) setResult(data);
      } catch {
        if (!controller.signal.aborted) setError(true);
      }
    }, 240);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [query, offset]);
  function search(value: string, next = 0) {
    setText(value);
    if (value.trim() === query && next === offset) return;
    setResult(undefined);
    setError(false);
    setOffset(next);
  }
  const songs = result?.songs ?? [];
  return (
    <div className="favorite-search">
      <Input
        autoFocus
        aria-label="搜索最爱舞曲"
        placeholder="输入曲名或歌曲 ID"
        maxLength={300}
        value={text}
        onChange={(_, data) => search(data.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.nativeEvent.isComposing && songs.length === 1) choose(songs[0]);
        }}
      />
      {query && (
        <div className="favorite-results" key={offset}>
          {!songs.length && (
            <p role="status">{error ? '暂时无法搜索曲库' : result ? '没有找到这首歌' : '正在搜索…'}</p>
          )}
          {songs.map((song) => (
            <button type="button" key={song.id} onClick={() => choose(song)}>
              <b>{song.title || '#' + song.id}</b>
              <span>{['#' + song.id, song.artist, song.dancer || song.group].filter(Boolean).join(' · ')}</span>
            </button>
          ))}
          {offset > 0 && <button onClick={() => search(text, offset - 50)}>上一页</button>}
          {result && offset + songs.length < result.total && <button onClick={() => search(text, offset + 50)}>下一页</button>}
        </div>
      )}
    </div>
  );
}

interface PosterProps {
  report: Report;
  logo: HTMLImageElement | undefined;
  envelope: HTMLCanvasElement;
  showName: boolean;
  onShowName: (show: boolean) => void;
  favorite?: Song;
  onFavorite: (song?: Song) => void;
}

function Poster({ report, logo, envelope, showName, onShowName, favorite, onFavorite }: PosterProps) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [custom, setCustom] = useState(false);
  const pictures = useContext(Pictures);
  const [name, setName] = useState<string>();
  const [message, setMessage] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    request<{ name: string }>(
      api + '/nickname',
      { vrcx: !!report.music },
      AbortSignal.any([controller.signal, AbortSignal.timeout(4500)])
    )
      .then((result) => setName(result.name))
      .catch(() => {
        if (!controller.signal.aborted) setName('');
      });
    return () => controller.abort();
  }, [report]);
  // Book repaints the envelope in its layout effect. Copy it only after
  // all layout effects for this set of covers have finished.
  useEffect(() => {
    drawPoster(canvas.current!, report, envelope, logo, pictures, showName && name ? name : '', favorite);
  }, [report, envelope, logo, pictures, name, showName, favorite]);
  function save() {
    const image = canvas.current!;
    setMessage('');
    image.toBlob((blob) => {
      if (!blob) {
        setMessage('海报生成失败，请重试');
        return;
      }
      const link = document.createElement('a');
      link.download = 'WannaDance-2026.png';
      link.href = URL.createObjectURL(blob);
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 30000);
    }, 'image/png');
  }
  return (
    <>
      <canvas
        ref={canvas}
        role="img"
        aria-label="2026 年度海报预览"
        width={posterWidth}
        height={posterHeight(report)}
        className="poster-preview"
      />
      <div className="postactions">
        <p className="poster-format">
          PNG · {posterWidth} × {posterHeight(report)}
        </p>
        <div className="poster-identity">
          {name ? (
            <>
              <Checkbox
                checked={showName}
                onChange={(_, data) => onShowName(data.checked === true)}
                label="显示 VRChat 昵称"
              />
              <p className="name-note">{showName ? <bdi>{name}</bdi> : '海报将不显示昵称'}</p>
            </>
          ) : (
            <p className="name-note" role="status">
              {name === undefined ? '正在识别 VRChat 昵称…' : '未识别到 VRChat 昵称，海报将不署名'}
            </p>
          )}
        </div>
        <div className="poster-favorite">
          <Checkbox
            label="自定义我的最爱舞曲"
            checked={custom}
            onChange={(_, data) => {
              setCustom(!!data.checked);
              if (!data.checked) onFavorite();
            }}
          />
          {custom && (favorite ? (
            <button type="button" className="chosen-song" onClick={() => onFavorite()}>
              <b>{favorite.title || '#' + favorite.id}</b>
              <span>换一首</span>
            </button>
          ) : <FavoriteSearch choose={onFavorite} />)}
        </div>
        <div className="save-message" role="status">
          {message}
        </div>
        <Button
          disabled={name === undefined || (custom && (!favorite || !pictures.has(favorite.id)))}
          className="save"
          icon={<ArrowDownloadRegular />}
          onClick={save}
        >
          保存海报
        </Button>
      </div>
    </>
  );
}

const titles: Record<Panel, string> = {
  letter: '作者寄语',
  poster: '我的年度海报',
  responses: '响应时间分布',
};
export function Panels({ kind, close, ...props }: PosterProps & { kind: Panel | null; close: () => void }) {
  return (
    <Dialog
      open={!!kind}
      inertTrapFocus
      surfaceMotion={null}
      onOpenChange={(_, data) => {
        if (!data.open) close();
      }}
    >
      <DialogSurface
        mountNode={document.getElementById('annual')!}
        backdrop={kind === 'poster' ? { className: 'poster-backdrop' } : undefined}
        data-kind={kind}
        className="sheet"
        style={kind === 'poster' ? vars({ '--poster-ratio': posterWidth / posterHeight(props.report) }) : undefined}
        aria-labelledby="sheet-title"
      >
        <div className="sheetheader">
          <DialogTitle id="sheet-title" as="h2">
            {kind && titles[kind]}
            {kind === 'poster' && <span className="poster-stars" aria-hidden="true" />}
          </DialogTitle>
          <Button appearance="transparent" className="close" aria-label="关闭" onClick={close}>
            <DismissRegular />
          </Button>
        </div>
        {kind === 'letter' && props.report.letterTicket && <Letter ticket={props.report.letterTicket} />}
        {kind === 'poster' && <Poster {...props} />}
        {kind === 'responses' && props.report.swd && <Responses s={props.report.swd} />}
      </DialogSurface>
    </Dialog>
  );
}
