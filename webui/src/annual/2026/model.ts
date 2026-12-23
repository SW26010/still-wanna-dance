import type { CSSProperties } from 'react';

export interface Bin {
  count: number;
  days: number;
}
export interface Day {
  date: string;
  count: number;
}
export interface Month extends Bin {
  key: string;
  bytes?: number;
  distinct?: number;
  highlight?: Edition;
}
export interface Timeline extends Bin {
  first: string;
  last: string;
  firstTitle?: string;
  peak: Day;
  streak: { from: string; to: string; days: number };
  months: Month[];
  daily?: Day[];
  hours: Bin[];
}
export interface Song {
  id: string;
  title: string;
  artist?: string;
  group?: string;
  dancer?: string;
  size?: number;
}
export interface Edition extends Song {
  count: number;
}
export interface Ranked extends Edition {
  days: number;
  months: Record<string, number>;
}
export interface Moment extends Song {
  at: string;
  first: string;
  count: number;
  distinct: number;
  dayCount: number;
}
export interface Repetition extends Song {
  date: string;
  times: string[];
  ties: number;
}
export interface Closing extends Bin {
  afterNine: number;
  editions: Edition[];
}
export interface DanceSeries {
  major: string;
  count: number;
  songs: number;
  group?: string;
  groupCount?: number;
  highlight: Edition;
}
export interface Music extends Timeline {
  playCounts: Record<string, number>;
  playSeconds: number;
  songs: number;
  firstDaySongs: number;
  firstSong?: Song;
  rank: Ranked[];
  series?: DanceSeries[];
  warmUp?: Bin & { firstDays: number; rank: Edition[] };
  repeat?: Repetition;
  moment?: Moment;
  coda?: Closing;
}
export interface Transfers extends Timeline {
  bytes: number;
  firstBytes: number;
  firstPlay?: Song;
  posterSongs?: Song[];
  firstID?: string;
  lastID?: string;
  lastTitle?: string;
  tagged: number;
  readyBytes: number;
  readyCount: number;
  cache: boolean;
  file: boolean;
  timed: number;
  median: number;
  responses: [number, number, number, number];
  example?: Song & { at: string; source: string; bytes: number; ms: number };
  whole: { count: number; files: number; total: number; days: Day[] | null };
}
export interface Report {
  through: string;
  swd: Transfers | null;
  music: Music | null;
  vrcxAvailable: boolean;
  historyUnavailable: boolean;
  letterTicket?: string;
}
export type Panel = 'letter' | 'poster' | 'responses';
export const api = 'annual-report/2026';
export const num = (n: number) => n.toLocaleString('en-US');
export const pad = (n: number) => String(n).padStart(2, '0');
export const month = (key: string) => Number(key.slice(5, 7)) + ' 月';
export const date = (d: string) => month(d) + ' ' + Number(d.slice(8, 10)) + ' 日';
export const reportPeriod = (through: string) => '1 月 1 日至 ' + date(through);
export const isReportYear = () => new Date().getFullYear() === 2026;
export const farewell = () => (isReportYear() ? '明年，舞池见！' : '舞池见！');
export const hour = (time: string) => Number(time.slice(11, 13));
export const time12 = (time: string) => {
  const h = hour(time);
  return (h > 12 ? h - 12 : h) + time.slice(13, 16);
};
export const period = (h: number) => (h < 6 ? '凌晨' : h < 12 ? '上午' : h < 14 ? '中午' : h < 18 ? '下午' : '晚上');
export const when = (time: string) => period(hour(time));
export const clock = (h: number) =>
  h === 0 ? '午夜 12 点' : h === 12 ? '中午 12 点' : period(h) + ' ' + (h % 12) + ' 点';
export const units = (n: number) => {
  const k = n >= 1e12 ? 4 : n >= 1e9 ? 3 : n >= 1e6 ? 2 : n >= 1e3 ? 1 : 0;
  return [(n / 1000 ** k).toFixed(k ? 2 : 0), ['B', 'KB', 'MB', 'GB', 'TB'][k]];
};
export const fileSize = (n: number) => units(n).join(' ');
export const elapsed = (ms: number) =>
  ms >= 1000 ? (ms / 1000).toFixed(2) + ' 秒' : (ms < 0.005 ? '不到 0.01' : ms.toFixed(2)) + ' 毫秒';
export const sourceLabel = (s: Transfers) => (s.cache ? (s.file ? '临时缓存和本地视频' : '临时缓存') : '本地视频');
export const vars = (values: Record<`--${string}`, string | number>) => values as CSSProperties;
export const titleWidth = (s: string) => Array.from(s).reduce((n, c) => n + (c.charCodeAt(0) > 255 ? 1.65 : 1), 0);
export const motionOK = () => !matchMedia('(prefers-reduced-motion: reduce)').matches;

export const hasCalendar = (t: Timeline) => t.days >= 5 || t.months.length >= 2;
export const hasRanking = (v: Music) => v.rank.length >= 2 && v.rank[0].count >= 2;
export const shortPlaylist = (v: Music) => v.days === 1 && v.count <= 3;
export const shortTransfers = (s: Transfers) => s.days === 1 && s.count <= 12;
export const focusOnPlays = ({ swd, music }: Report) => !!music && (!swd || (swd.days === 1 && music.days > 1));

function compactReport({ music: v, swd: s }: Report) {
  return (
    (!s || !v || s.first.slice(0, 10) === v.first.slice(0, 10)) &&
    (!v || shortPlaylist(v)) &&
    (!s || shortTransfers(s))
  );
}

export function compactSongs(report: Report): (Song & { count?: number })[] {
  if (!compactReport(report)) return [];
  const { music, swd } = report;
  const played = [...(music?.rank ?? []), ...(music?.coda?.editions ?? [])];
  const sent = (swd?.posterSongs ?? []).filter((song) => !played.some((r) => r.id === song.id));
  return [...played, ...sent].slice(0, 3);
}

export function chapters(report: Report) {
  const { music: v, swd: s } = report;
  // Prefer plays only when they can support this particular chart. Never
  // combine plays and transfers in a single series or its denominator.
  const sources = [v, s].filter((t) => t !== null);
  const calendar = sources.find(hasCalendar);
  const hours = sources.find((t) => t.days >= 2 && t.count >= 3);
  const pages = ['cover'];
  if (compactReport(report)) {
    if (v?.repeat) pages.push('repeat');
    return { pages, calendar, hours };
  }
  if (sources.length > 1 || sources[0].days > 1) pages.push('meet');
  if (calendar) pages.push('calendar');
  if (hours) pages.push('hours');
  if (v?.warmUp?.rank.length) pages.push('warmup');
  if (v?.series?.length && v.series[0].count >= 2 && (v.series.length > 1 || v.series[0].songs > 1))
    pages.push('series');
  if (v?.repeat) pages.push('repeat');
  if (v && hasRanking(v)) pages.push('track');
  if (v?.moment && v.count > 2 && (v.days > 1 || v.count >= 8) && (hour(v.moment.at) < 6 || v.moment.dayCount > 1))
    pages.push('night');
  if (s?.timed) pages.push('pulse');
  if (s?.whole.count) pages.push('ready');
  if (s?.bytes) pages.push('volume');
  if (v?.coda && v.coda.count >= 2) pages.push('coda');
  pages.push('end');
  return { pages, calendar, hours };
}
