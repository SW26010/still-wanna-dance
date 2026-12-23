import { circle, seeded, skyGrad, fade, sparkle, paperNoise, tau } from './canvas';
import { good } from './envelope';
import {
  type Report,
  type Song,
  fileSize,
  units,
  num,
  pad,
  date,
  farewell,
  reportPeriod,
  elapsed,
  sourceLabel,
  compactSongs,
  hasRanking,
  shortPlaylist,
  shortTransfers,
} from './model';

export const posterWidth = 1080;

function favoriteCaption(g: CanvasRenderingContext2D, title: string, family: string, width: number) {
  const measure = (text: string) => g.measureText(text).width;
  function wrap(limit: number) {
    const lines: string[] = [];
    let line = '';
    for (const word of title.split(/\s+/u)) {
      const next = line ? line + ' ' + word : word;
      if (measure(next) <= limit) {
        line = next;
        continue;
      }
      if (line) lines.push(line);
      line = word;
      if (measure(word) <= limit) continue;
      // A title without spaces can still wrap between visible characters.
      line = '';
      for (const { segment } of new Intl.Segmenter().segment(word)) {
        if (line && measure(line + segment) > limit) {
          lines.push(line);
          line = '';
        }
        line += segment;
      }
    }
    if (line) lines.push(line);
    return lines;
  }
  for (const size of [45, 40]) {
    g.font = '850 ' + size + 'px ' + family;
    if (measure(title) <= width) return { lines: [title], size };
  }
  let size = 36;
  g.font = '850 ' + size + 'px ' + family;
  let lines = wrap(width);
  if (lines.length > 2) {
    size = 32;
    g.font = '850 ' + size + 'px ' + family;
    lines = wrap(width);
  }
  if (lines.length > 3) {
    let last = '';
    for (const { segment } of new Intl.Segmenter().segment(lines[2])) {
      if (measure(last + segment + '…') > width) break;
      last += segment;
    }
    lines = [...lines.slice(0, 2), last.trimEnd() + '…'];
  } else if (lines.length > 1 && measure(lines[lines.length - 1]) < width / 2) {
    const balanced = wrap(Math.min(width, measure(title) / lines.length + size * 2));
    if (balanced.length === lines.length) lines = balanced;
  }
  return { lines, size };
}

function playTime(seconds: number) {
  const label = '累计播放时长';
  if (!seconds) return ['—', '', label];
  if (seconds < 60) return [num(seconds), '秒', label];
  if (seconds < 3600) return [num(Math.floor(seconds / 60)), '分钟', label];
  return [num(Math.round(seconds / 360) / 10), '小时', label];
}
export function posterHeight(report: Report) {
  const n = compactSongs(report).length;
  if (n) return 1620 + (n - 1) * 130;
  const { music } = report;
  return music && hasRanking(music) ? 1920 - (5 - music.rank.length) * 89 : 1620;
}

export function drawPoster(
  cv: HTMLCanvasElement,
  report: Report,
  envelope: HTMLCanvasElement,
  logo: HTMLImageElement | undefined,
  pictures: ReadonlyMap<string, HTMLImageElement>,
  name: string,
  favorite?: Song
) {
  const { music: v, swd: s } = report;
  if (!v && !s) return;
  cv.width = posterWidth;
  cv.height = posterHeight(report);
  const g = cv.getContext('2d')!,
    rnd = seeded(907);
  const body = '"Microsoft YaHei UI","PingFang SC",sans-serif',
    latin = '"Segoe UI","Microsoft YaHei UI",sans-serif',
    big = '"Arial Black","Segoe UI Black",sans-serif';
  const white = '#fffaff',
    green = '#c8ff91',
    soft = '#d6cfee',
    gray = '#ddd6ff53';
  function print(
    t: string,
    x: number,
    y: number,
    size: number,
    color = white,
    weight = 650,
    family = body,
    width = 936,
    align: CanvasTextAlign = 'left',
    skew = 0
  ) {
    g.save();
    g.translate(x, y);
    g.transform(1, 0, skew, 1, 0, 0);
    g.font = weight + ' ' + size + 'px ' + family;
    g.fillStyle = color;
    g.textAlign = align;
    g.fillText(t, 0, 0, width);
    g.restore();
  }
  const rule = (x: number, y: number, c = gray) => {
    g.beginPath();
    g.moveTo(x, y);
    g.lineTo(1006, y);
    g.lineWidth = 1.7;
    g.strokeStyle = c;
    g.stroke();
  };
  function cover(id: string, x: number, y: number, w: number, h: number) {
    g.save();
    g.beginPath();
    g.roundRect(x, y, w, h, h * 0.09);
    g.clip();
    const im = pictures.get(id);
    if (good(im)) {
      const scale = Math.max(w / im.naturalWidth, h / im.naturalHeight);
      const iw = im.naturalWidth * scale, ih = im.naturalHeight * scale;
      g.drawImage(im, x + (w - iw) / 2, y + (h - ih) / 2, iw, ih);
    } else if (good(logo)) {
      g.drawImage(logo, x + (w - h) / 2, y, h, h);
    }
    g.restore();
  }
  g.fillStyle = skyGrad(g, cv.height, [
    [0, '#19152e'],
    [0.35, '#362758'],
    [0.7, '#1e1539'],
    [1, '#100f23'],
  ]);
  g.fillRect(0, 0, 1080, cv.height);
  g.fillStyle = fade(g, 700, 457, 669, [
    [0, '#d7acffd1'],
    [0.62, '#8374ff4c'],
    [1, '#713cdb00'],
  ]);
  g.fillRect(0, 0, 1080, 1200);
  for (let j = 0; j < 315; j++) {
    let x = rnd() * 1080,
      y = 126 + rnd() * 819;
    if (j % 39 === 0) sparkle(g, x, y, 5 + 10 * rnd(), '#fffdf5a8');
    else circle(g, x, y, rnd() * 1.5 + 0.4, '#f8ffeed4');
  }
  for (let j = 0; j < 7; j++) {
    g.beginPath();
    g.ellipse(598, 535, 800 + 12 * j, 179 + 42 * j, -0.4, 0, tau);
    g.strokeStyle = j ? '#e3e3ff33' : '#fffaff65';
    g.lineWidth = 1.6;
    g.stroke();
  }
  g.save();
  g.globalAlpha = 0.064;
  g.fillStyle = g.createPattern(paperNoise, 'repeat')!;
  g.fillRect(0, 0, 1080, cv.height);
  g.restore();
  if (favorite) {
    const plays = v?.playCounts[favorite.id] ?? 0;
    g.save();
    const count = num(plays);
    g.font = '750 60px ' + latin;
    const numberWidth = g.measureText(count).width;
    // Keep the caption clear of the play badge as the count grows toward the photo.
    const captionWidth = v ? Math.min(632, 660 - numberWidth * 0.85) : 632;
    const caption = favoriteCaption(g, favorite.title || '#' + favorite.id, latin, captionWidth);
    g.translate(540, 434);
    g.rotate(-0.075);
    g.shadowColor = '#090322a8';
    g.shadowBlur = 38;
    g.shadowOffsetY = 24;
    g.fillStyle = '#9983ea';
    g.save();
    g.rotate(0.14);
    g.beginPath();
    g.roundRect(-337, -227, 674, 454, 18);
    g.fill();
    g.restore();
    g.fillStyle = '#fff5de';
    g.beginPath();
    g.roundRect(-347, -243, 694, 486, 16);
    g.fill();
    g.shadowColor = 'transparent';
    const lineHeight = caption.size + 4;
    const extraHeight = (caption.lines.length - 1) * lineHeight;
    cover(favorite.id, -325, -221, 650, 366 - Math.max(0, extraHeight - 20));
    caption.lines.forEach((line, i) => {
      print(line, -320, 210 - extraHeight + i * lineHeight, caption.size, '#221738', 850, latin, captionWidth);
    });
    g.restore();
    g.save();
    g.translate(71, 179);
    g.rotate(-0.075);
    g.scale(0.85, 0.85);
    g.shadowColor = '#28152c55';
    g.shadowBlur = 14;
    g.shadowOffsetY = 7;
    g.fillStyle = '#f3dcdc';
    g.beginPath();
    g.roundRect(0, 0, 420, 98, 9);
    g.fill();
    g.shadowColor = 'transparent';
    g.fillStyle = '#db8388';
    g.beginPath();
    g.moveTo(49, 65);
    g.bezierCurveTo(6, 39, 33, 15, 49, 38);
    g.bezierCurveTo(65, 15, 92, 39, 49, 65);
    g.fill();
    print('我的年度最爱', 90, 66, 50, '#573e46', 750, body, 305);
    g.restore();
    if (v) {
      g.save();
      const width = 158 + numberWidth;
      // Anchor the right end so larger counts grow toward the photo.
      g.translate(1009, 627);
      g.rotate(-0.19);
      g.scale(0.85, 0.85);
      g.translate(-width, 0);
      g.beginPath();
      g.roundRect(0, -51, width, 102, 51);
      g.shadowColor = '#150f294a';
      g.shadowBlur = 12;
      g.shadowOffsetY = 4;
      g.fillStyle = '#382944';
      g.fill();
      g.shadowColor = 'transparent';
      g.strokeStyle = '#ffefdd80';
      g.lineWidth = 2;
      g.stroke();
      g.fillStyle = '#efcfb8';
      g.beginPath();
      g.moveTo(36, -18);
      g.lineTo(64, 0);
      g.lineTo(36, 18);
      g.fill();
      print(count, 80, 21, 60, white, 750, latin);
      print('次', 90 + numberWidth, 16, 34, '#f0dfef', 500, body);
      g.restore();
    }
  } else {
    g.drawImage(envelope, 251, 102, 657, 657);
  }
  sparkle(g, favorite ? 120 : 230, 298, 57, '#ffffe4');
  sparkle(g, favorite ? 72 : 173, 348, 22, green);
  sparkle(g, favorite ? 955 : 927, 511, 48, '#fffee9');
  g.save();
  g.beginPath();
  g.roundRect(67, 50, 70, 70, 16);
  g.clip();
  if (good(logo)) g.drawImage(logo, 67, 50, 70, 70);
  g.restore();
  print('SWD', 153, 106, 57, white, 950, big, 154, 'left', -0.17);
  print('STILL WANNA DANCE', 345, 94, 23, soft, 720, latin, 350);

  g.save();
  g.shadowColor = '#120c248f';
  g.shadowOffsetY = 6;
  g.shadowBlur = 23;
  g.save();
  g.translate(53, 838);
  g.transform(1, 0, -0.182, 1, 0, 0);
  g.font = '950 157px ' + big;
  g.letterSpacing = '-8px';
  g.textAlign = 'left';
  const a = g.measureText('Wanna').width,
    b = g.measureText('Dance').width;
  g.scale(923 / (a + b), 1);
  g.fillStyle = white;
  g.fillText('Wanna', 0, 0);
  g.fillStyle = green;
  g.fillText('Dance', a + 1, 0);
  g.restore();
  sparkle(g, 1001, 735, 38, green);
  print('2026', 510, 933, 74, green, 950, big, 196, 'right', -0.15);
  print('年度报告', 537, 931, 63, white, 900, body, 254, 'left', -0.12);
  g.restore();
  for (const side of [1, -1]) {
    g.save();
    g.translate(540, 908);
    g.scale(side, 1);
    g.fillStyle = green;
    g.beginPath();
    g.moveTo(285, -7);
    g.lineTo(470, 0);
    g.lineTo(281, 7);
    g.fill();
    g.restore();
  }
  const showPlays = v && (!shortPlaylist(v) || !s || shortTransfers(s));
  const stats = showPlays
    ? [
        [num(v.days), '天', '播放天数'],
        [num(v.songs), '首', '播放过的舞曲'],
        playTime(v.playSeconds),
      ]
    : [
        [num(s!.days), '天', '使用 SWD 的天数'],
        [num(s!.count), '次', '视频请求'],
        units(s!.bytes).concat('视频传送量'),
      ];
  stats.forEach(([value, unit, name], j) => {
    const x = 70 + j * 329,
      sz = value.length >= 6 ? 70 : 79;
    print(value, x, 1054, sz, white, 900, latin, 240);
    g.font = '900 ' + sz + 'px ' + latin;
    print(unit, x + Math.min(240, g.measureText(value).width) + 8, 1054, 29, green);
    print(name, x + 1, 1115, 29, soft, 450);
  });
  rule(74, 1170);
  const songs = compactSongs(report);
  if (songs.length) {
    const single = songs.length === 1;
    const w = single ? 272 : 208, h = single ? 153 : 117;
    const onlyTransfers = !songs.some((song) => song.count);
    const heading = onlyTransfers ? 'SWD 传送过的舞曲视频' : '那天的舞曲';
    print(date((v ?? s!).first) + ' · ' + heading, 74, 1246, 35, green, 700);
    songs.forEach((song, j) => {
      const y = 1280 + j * 144, x = 74 + w + 32;
      cover(song.id, 74, y, w, h);
      print(song.title, x, y + h / 2 + (onlyTransfers ? 15 : -2), single ? 50 : 43, white, 750, latin, 1006 - x);
      if (!onlyTransfers) {
        const label = song.count ? '舞池里播放了 ' + num(song.count) + ' 次' : 'SWD 传送过的视频';
        print(label, x, y + h / 2 + 45, 30, soft, 500, body, 1006 - x);
      }
    });
  } else if (v && hasRanking(v)) {
    print('舞曲播放排行', 74, 1247, 36, green, 800);
    v.rank.forEach((r, j) => {
      const y = 1334 + j * 89,
        ink = j ? white : green;
      print(pad(j + 1), 72, y, 35, j ? soft : green, 800, latin, 62, 'left', -0.12);
      cover(r.id, 156, y - 47, 84, 63);
      print(r.title, 263, y, j ? 41 : 49, ink, 750, latin, 588);
      print(num(r.count) + ' 次', 1004, y, 35, ink, 700, body, 143, 'right');
      if (j + 1 < v.rank.length) rule(260, y + 30, '#e9dfff29');
    });
  } else if (v && !showPlays) {
    print('我的舞池时光', 74, 1246, 35, green, 700);
    print(date(v.first) + '，舞池里播放了 ' + num(v.count) + ' 次舞曲', 74, 1331, 36, white, 650);
    if (v.firstSong) print('记录里的第一首是《' + v.firstSong.title + '》', 74, 1401, 34, soft, 600);
  } else if (s) {
    print(!s.readyBytes && s.days > 1 ? '视频请求最多的一天' : 'SWD 的视频传送记录', 74, 1246, 35, green, 700);
    const fact = s.whole.count
      ? '有 ' + num(s.whole.count) + ' 次，SWD 无需等待下载就传完了整支舞曲视频'
      : s.readyBytes
        ? '有 ' + fileSize(s.readyBytes) + ' 的视频来自' + sourceLabel(s)
        : date(s.peak.date) + '，SWD 响应了 ' + num(s.peak.count) + ' 次视频请求';
    print(fact, 74, 1331, 36, white, 650);
    if (s.timed) print('SWD 的响应时间中位数是 ' + elapsed(s.median), 74, 1401, 34, soft, 600);
  } else if (v) {
    print('我的舞池时光', 74, 1246, 35, green, 700);
    print(date(v.peak.date) + '，舞池里播放了 ' + num(v.peak.count) + ' 次舞曲', 74, 1331, 36, white, 650);
  }
  rule(74, cv.height - 161);
  const closing = farewell();
  print(s ? '这一年，有 ' + num(s.days) + ' 天和 SWD 一起' : closing, 74, cv.height - 81, 36, white, 700);
  print('STILL WANNA DANCE?', 74, cv.height - 32, 24, green, 900, big, 537, 'left', -0.16);
  print(reportPeriod(report.through), 1004, cv.height - 32, 23, soft, 500, body, 376, 'right');
  g.textAlign = 'right';
  g.textBaseline = 'alphabetic';
  const family = '"Microsoft YaHei UI","PingFang SC","Segoe UI",sans-serif';
  if (name) {
    let size = 37;
    do {
      g.font = '700 ' + size + 'px ' + family;
      if (g.measureText(name).width <= 392 || size <= 20) break;
      size--;
    } while (size > 20);
    g.save();
    g.beginPath();
    g.rect(598, 35, 417, 96);
    g.clip();
    g.fillStyle = '#c8ff91';
    g.fillText(name, 1007, 99, 392);
    g.restore();
  }
}
