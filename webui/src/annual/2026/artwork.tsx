import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { songHref } from '../../library-query';
import { requestBlob } from '../../api';
import { categoryCover } from '../../category-covers';
import { compactSongs, hasCalendar, hasRanking, type Report, type Song } from './model';

export const Pictures = createContext<ReadonlyMap<string, HTMLImageElement>>(new Map());

export function album(report: Report): Song[] {
  const compact = compactSongs(report);
  if (compact.length) return compact.slice(0, 2);
  const { music, swd } = report;
  const candidates = [
    music?.rank[0],
    music?.repeat,
    music?.rank[1],
    music?.firstSong,
    ...(music?.coda?.editions ?? []),
    ...(swd?.posterSongs ?? []),
  ];
  const photos: Song[] = [];
  for (const song of candidates) {
    if (song?.id && !photos.some((p) => p.id === song.id)) photos.push(song);
    if (photos.length === 2) break;
  }
  return photos;
}

// Keep decoded images in memory for the current report only. A chapter only
// requests the covers it can display, through the existing library endpoint.
export function usePictures(report: Report, page: string, poster: boolean, favorite?: Song) {
  const cache = useMemo(() => new Map<string, HTMLImageElement>(), [report]);
  const [pictures, setPictures] = useState<ReadonlyMap<string, HTMLImageElement>>(cache);
  useEffect(() => {
    setPictures(new Map(cache));
    return () => {
      for (const image of cache.values()) if (image.src.startsWith('blob:')) URL.revokeObjectURL(image.src);
    };
  }, [cache]);
  useEffect(() => {
    const { swd: s, music: v } = report;
    const wanted: (Song | undefined)[] = [favorite, ...album(report)];
    if (poster) wanted.push(...compactSongs(report));
    if (v && (poster || page === 'track') && hasRanking(v)) wanted.push(...v.rank);
    if (page === 'meet') wanted.push(s ? s.firstPlay : v?.firstSong);
    if (page === 'calendar' && v && hasCalendar(v)) wanted.push(v.firstSong, ...v.months.map((m) => m.highlight));
    if (page === 'repeat') wanted.push(v?.repeat);
    if (page === 'warmup' && v?.warmUp) wanted.push(...v.warmUp.rank);
    if (page === 'series' && v?.series) wanted.push(...v.series.map((entry) => entry.highlight));
    if (page === 'pulse') wanted.push(s?.example);
    if (page === 'coda') wanted.push(...(v?.coda?.editions ?? []));
    const queue = new Map<string, Song>();
    for (const song of wanted) if (song?.id && !cache.has(song.id)) queue.set(song.id, song);
    const controller = new AbortController(),
      { signal } = controller;
    const tasks = queue.values();
    // The user can jump straight to the poster and save it before a network
    // request finishes. Decode embedded category art in parallel for that case.
    const previews = new Map<string, HTMLImageElement>();
    const publish = () => setPictures(new Map([...previews, ...cache]));
    if (poster) {
      for (const song of queue.values()) {
        if (song.id === favorite?.id) continue;
        const image = new Image();
        image.onload = () => {
          if (signal.aborted || cache.has(song.id)) return;
          previews.set(song.id, image);
          publish();
        };
        image.src = categoryCover(song.group ?? '');
      }
    }
    async function load() {
      for (const song of tasks) {
        if (signal.aborted) return;
        const image = new Image();
        let url = '';
        try {
          const blob = await requestBlob(
            'library/cover?' + new URLSearchParams({ id: song.id }),
            AbortSignal.any([signal, AbortSignal.timeout(15000)])
          );
          if (signal.aborted) return;
          url = URL.createObjectURL(blob);
          image.src = url;
          await image.decode();
        } catch {
          if (url) URL.revokeObjectURL(url);
          if (signal.aborted) return;
          image.src = categoryCover(song.group ?? '');
          try {
            await image.decode();
          } catch {
            continue;
          }
        }
        if (signal.aborted) {
          if (url) URL.revokeObjectURL(url);
          return;
        }
        cache.set(song.id, image);
        publish();
      }
    }
    for (let i = 0; i < Math.min(4, queue.size); i++) void load();
    return () => controller.abort();
  }, [cache, report, page, poster, favorite]);
  return pictures;
}

export function SongLink({
  id,
  label,
  className = '',
  children,
}: {
  id?: string;
  label?: string;
  className?: string;
  children?: ReactNode;
}) {
  if (!id) return <>{children}</>;
  return (
    <a
      className={'song-link ' + className}
      href={'/' + songHref(id)}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={label}
      title="在曲库中查看（新标签页）"
    >
      {children}
    </a>
  );
}

export function Photo({ song, className, alt = '' }: { song: Song; className?: string; alt?: string }) {
  const images = useContext(Pictures);
  return <img className={className} src={images.get(song.id)?.src ?? categoryCover(song.group ?? '')} alt={alt} />;
}
export function Tile({ song }: { song: Song }) {
  return (
    <SongLink id={song.id} label={song.title} className="tile">
      <Photo song={song} />
    </SongLink>
  );
}
export function Illustrated({ song, children }: { song?: Song; children: ReactNode }) {
  return (
    <p className={song?.id ? 'pictured' : ''}>
      {song?.id && <Tile song={song} />}
      <span className="caption">{children}</span>
    </p>
  );
}
export function Eye({ children }: { children: ReactNode }) {
  return (
    <div className="eyeline">
      <i />
      {children}
    </div>
  );
}
export function Thought({ children }: { children: ReactNode }) {
  return <p className="thought">{children}</p>;
}
export function Sparks({ third = false }: { third?: boolean }) {
  return (
    <>
      <div className="spark spark1" />
      <div className="spark spark2" />
      {third && <div className="spark spark3" />}
    </>
  );
}
