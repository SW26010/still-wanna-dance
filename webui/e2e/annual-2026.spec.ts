import { test, expect, type Page } from '@playwright/test';
import { buffer } from 'node:stream/consumers';
import { mockAPI } from './api';
import { navigate } from './navigation';
import type { Music, Report, Timeline, Transfers } from '../src/annual/2026/model';

const path = '/annual-report/2026';
const api = '/api' + path;
const song = { id: '1', title: 'Morning', artist: 'Artist', group: 'Other', size: 4096 };
const second = { ...song, id: '2', title: 'Evening' };
const timeline: Timeline = {
  first: '2026-01-01 05:30:00',
  last: '2026-12-01 21:00:00',
  firstTitle: song.title,
  count: 12,
  days: 6,
  peak: { date: '2026-01-02', count: 5 },
  streak: { days: 3, from: '2026-01-01', to: '2026-01-03' },
  months: [
    { key: '2026-01', count: 8, days: 4 },
    { key: '2026-12', count: 4, days: 2 },
  ],
  hours: Array.from({ length: 24 }, (_, h) =>
    h === 20
      ? { count: 8, days: 5 }
      : h === 5
        ? { count: 3, days: 2 }
        : h === 21
          ? { count: 1, days: 1 }
          : { count: 0, days: 0 }
  ),
};
const swd: Transfers = {
  ...timeline,
  bytes: 35000,
  firstID: song.id,
  firstBytes: 512,
  cache: true,
  file: false,
  tagged: 12,
  readyBytes: 32768,
  readyCount: 8,
  timed: 12,
  median: 13,
  responses: [1, 6, 3, 2],
  whole: {
    count: 3,
    total: 5,
    files: 0,
    days: [
      { date: '2026-01-02', count: 2 },
      { date: '2026-01-03', count: 1 },
    ],
  },
};
const music: Music = {
  playSeconds: 2380,
  playCounts: { 1: 5, 2: 3, 10329: 2 },
  ...timeline,
  songs: 6,
  firstDaySongs: 1,
  firstSong: song,
  rank: [
    { ...song, count: 5, days: 3, months: { '2026-01': 3, '2026-12': 2 } },
    { ...second, count: 3, days: 2, months: { '2026-01': 2, '2026-12': 1 } },
  ],
  repeat: { ...song, date: timeline.peak.date, times: ['05:20:01', '05:35:04', '20:03:05'], ties: 1 },
  moment: { ...song, at: '2026-01-02 05:35:04', first: '2026-01-02 05:20:01', dayCount: 5, count: 2, distinct: 1 },
  coda: {
    days: 3,
    count: 4,
    afterNine: 1,
    editions: ['A', 'B', 'C', 'D'].map((dancer, i) => ({
      id: String(10 + i),
      title: 'Permission To Dance',
      artist: 'BTS',
      count: 1,
      dancer,
    })),
  },
};
const base: Report = {
  through: '2026-12-31 23:59:59',
  swd,
  music: null,
  vrcxAvailable: true,
  historyUnavailable: false,
};

async function consoleWithInvitation(page: Page, eligible = () => true) {
  await mockAPI(page);
  const check = path.slice(1) + '/invitation';
  await page.route('**' + api + '/invitation', (route) => route.fulfill({ json: eligible() }));
  const title = 'WannaDance 2026 年度报告';
  const linkUntilMS = { home: +new Date(2027, 0, 20), timeline: +new Date(2027, 1, 1) };
  // Only this year's tests need an invitation. A plain fixture has no optional pages.
  await page.route('**/', async (route) => {
    const response = await route.fetch();
    const data = JSON.stringify({ [path]: { title, check, linkUntilMS } });
    const body = (await response.text()).replace(
      '"settingsDefaults":',
      '"standalonePages":' + data + ',"settingsDefaults":'
    );
    await route.fulfill({ response, body });
  });
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1, name: '加速' })).toBeVisible();
  return page.getByRole('link', { name: title, exact: true });
}

test('both invitations stay hidden until a new check succeeds', async ({ page }) => {
  await page.clock.setFixedTime(new Date(2026, 11, 21));
  let eligible = false;
  const probe = () => page.waitForResponse('**' + api + '/invitation');
  const home = probe();
  const link = await consoleWithInvitation(page, () => eligible);
  await (await home).finished();
  await expect(link).toHaveCount(0);
  const history = probe();
  await navigate(page, '历史');
  await (await history).finished();
  await expect(link).toHaveCount(0);
  eligible = true;
  await navigate(page, '加速');
  await expect(link).toBeVisible();
});

test('both invitations open the report separately and only on demand', async ({ page, context }) => {
  await page.clock.setFixedTime(new Date(2026, 11, 21));
  const requests: string[] = [];
  context.on('request', (req) => {
    if (req.url().includes('annual-')) requests.push(req.url());
  });
  await context.route('**' + api, (route) => route.fulfill({ json: base }));
  const link = await consoleWithInvitation(page);
  await expect(link).toBeVisible();
  await expect(link).toHaveAttribute('href', path);
  expect(requests.map((url) => new URL(url).pathname)).toEqual([api + '/invitation']);
  for (const tab of ['加速', '历史']) {
    if (tab === '历史') await navigate(page, tab);
    const previous = page.url();
    const popup = page.waitForEvent('popup');
    await link.press('Enter');
    const report = await popup;
    await expect(report.getByRole('heading', { name: 'WannaDance' })).toBeVisible();
    expect(await report.evaluate(() => window.opener === null)).toBe(true);
    await report.close();
    await expect(page).toHaveURL(previous);
    await expect(page.getByRole('heading', { level: 1, name: tab })).toBeVisible();
  }
  await navigate(page, '曲库');
  await expect(link).toHaveCount(0);
});

test('home lights animate only transforms and pause outside the viewport', async ({ page }) => {
  await page.clock.setFixedTime(new Date(2026, 11, 21));
  await page.emulateMedia({ reducedMotion: 'no-preference', forcedColors: 'none' });
  const link = await consoleWithInvitation(page);
  const lights = link.locator('.invitation-lights > span');
  await expect(lights).toHaveCount(3);
  const playback = () =>
    lights.evaluateAll((elements) => [
      ...new Set(elements.flatMap((el) => el.getAnimations().map((animation) => animation.playState))),
    ]);
  await expect.poll(playback).toEqual(['running']);
  const properties = await lights
    .first()
    .evaluate((el) =>
      el
        .getAnimations()
        .flatMap((animation) =>
          (animation.effect as KeyframeEffect).getKeyframes().flatMap((frame) => Object.keys(frame))
        )
    );
  expect(properties).toContain('transform');
  expect(properties.some((key) => key.startsWith('background'))).toBe(false);
  const gradients = () =>
    lights.evaluateAll((elements) => elements.map((el) => getComputedStyle(el, '::before').backgroundImage));
  const original = await gradients();
  for (const image of original) expect(image).toContain('radial-gradient(');
  await page.addStyleTag({ content: 'main { min-height: 250vh }' });
  await page.evaluate(() => scrollTo(0, innerHeight));
  await expect(link).not.toBeInViewport();
  await expect.poll(playback).toEqual(['paused']);
  await page.evaluate(() => scrollTo(0, 0));
  await expect.poll(playback).toEqual(['running']);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect.poll(playback).toEqual([]);
  expect(await gradients()).toEqual(original);
  await page.emulateMedia({ reducedMotion: 'no-preference', forcedColors: 'active' });
  await expect(link.locator('.invitation-lights')).toBeHidden();
  await page.emulateMedia({ forcedColors: 'none' });
  await navigate(page, '历史');
  await expect(lights).toHaveCount(0);
});

test('time offscreen counts toward the first minute on the home page', async ({ page }) => {
  await page.clock.install({ time: new Date(2026, 11, 21) });
  await page.emulateMedia({ reducedMotion: 'no-preference', forcedColors: 'none' });
  const link = await consoleWithInvitation(page);
  const lights = link.locator('.invitation-lights');
  const playback = () =>
    lights.evaluate((el) => el.getAnimations({ subtree: true }).map((animation) => animation.playState));
  await expect.poll(playback).toEqual(['running', 'running', 'running']);
  await page.addStyleTag({ content: 'main { min-height: 250vh }' });
  await page.evaluate(() => scrollTo(0, innerHeight));
  await expect.poll(playback).toEqual(['paused', 'paused', 'paused']);
  await page.clock.fastForward(61_000);
  await page.evaluate(() => scrollTo(0, 0));
  await expect(link).toBeInViewport();
  await expect.poll(playback).toEqual([]);
});

test('the home lights move for one minute and then settle after pointer and keyboard feedback', async ({ page }) => {
  await page.clock.setFixedTime(new Date(2026, 11, 21));
  await page.emulateMedia({ reducedMotion: 'no-preference', forcedColors: 'none' });
  const link = await consoleWithInvitation(page);
  const lights = link.locator('.invitation-lights > span');
  await expect(lights).toHaveCount(3);
  const idle = () => link.evaluate((el) => el.getAnimations({ subtree: true }).length === 0);
  const positions = () => lights.evaluateAll((items) => items.map((el) => el.getBoundingClientRect().x));
  const durations = () =>
    lights.evaluateAll((items) =>
      items.flatMap((el) => el.getAnimations().map((animation) => animation.effect!.getComputedTiming().endTime))
    );
  expect(await durations()).toEqual([60_000, 60_000, 60_000]);
  // Seek through the minute without making the suite wait for it in real time.
  const seek = (ms: number) =>
    lights.evaluateAll((items, time) => {
      for (const el of items) for (const animation of el.getAnimations()) animation.currentTime = time;
    }, ms);
  await seek(15_000);
  const moving = await positions();
  await seek(55_000);
  expect(await positions()).not.toEqual(moving);
  await seek(59_700);
  await expect.poll(idle).toBe(true);
  const rest = await positions();
  await link.hover();
  await expect.poll(positions).not.toEqual(rest);
  await expect.poll(idle).toBe(true);
  const open = await positions();
  expect(open).not.toEqual(rest);
  await page.mouse.move(0, 0);
  await expect.poll(positions).toEqual(rest);
  await page.locator('main').focus();
  await page.keyboard.press('Tab');
  await expect(link).toBeFocused();
  await expect.poll(positions).toEqual(open);
  await expect.poll(idle).toBe(true);
  await page.keyboard.press('Tab');
  await expect.poll(positions).toEqual(rest);
  await expect.poll(idle).toBe(true);
  await navigate(page, '历史');
  await navigate(page, '加速');
  expect(await durations()).toEqual([60_000, 60_000, 60_000]);
});

test('the home envelope opens on hover or keyboard focus and closes on leave', async ({ page }) => {
  await page.clock.setFixedTime(new Date(2026, 11, 21));
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const link = await consoleWithInvitation(page);
  const letter = link.locator('.invitation-letter');
  const flap = link.locator('.invitation-flap');
  await expect(letter).toHaveCSS('opacity', '0');
  await expect(flap).toHaveCSS('transform', 'none');
  await expect(flap).not.toHaveCSS('transition-duration', '0s');
  const before = await link.boundingBox();
  await link.hover();
  await expect(letter).toHaveCSS('opacity', '1');
  await expect(flap).not.toHaveCSS('transform', 'none');
  expect(await link.boundingBox()).toEqual(before);
  await page.mouse.move(0, 0);
  await expect(letter).toHaveCSS('opacity', '0');
  await expect(flap).toHaveCSS('transform', 'none');
  await page.locator('main').focus();
  await page.keyboard.press('Tab');
  await expect(link).toBeFocused();
  await expect(letter).toHaveCSS('opacity', '1');
  await page.keyboard.press('Tab');
  await expect(letter).toHaveCSS('opacity', '0');
});

test('home and history invitations expire independently on a narrow screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 760 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.clock.setFixedTime(new Date(2027, 0, 19, 23, 59, 59));
  const link = await consoleWithInvitation(page);
  await expect(link).toBeVisible();
  const sameLine = () =>
    page.locator('.page-heading').evaluate((heading) => {
      const rect = (sel: string) => heading.querySelector(sel)!.getBoundingClientRect();
      const title = rect('h1'),
        button = rect('a');
      return title.right < button.left && button.right <= innerWidth && title.bottom > button.top;
    });
  expect(await sameLine()).toBe(true);
  await expect(link).toHaveCSS('animation-name', 'none');
  await expect(link.locator('.fui-Button__icon')).toHaveCSS('animation-name', 'none');
  await link.hover();
  await expect(link.locator('.invitation-letter')).toHaveCSS('opacity', '1');
  expect(await link.evaluate((el) => el.getAnimations({ subtree: true }).length)).toBe(0);
  await page.clock.setFixedTime(new Date(2027, 0, 20));
  await navigate(page, '历史');
  await expect(link).toBeVisible();
  expect(await sameLine()).toBe(true);
  await navigate(page, '加速');
  await expect(link).toHaveCount(0);
  await page.clock.setFixedTime(new Date(2027, 0, 31, 23, 59, 59));
  await navigate(page, '历史');
  await expect(link).toBeVisible();
  await page.clock.setFixedTime(new Date(2027, 1, 1));
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: '历史' })).toBeVisible();
  await expect(link).toHaveCount(0);
});

async function mockReport(page: Page, initial: Report = base, name = 'Test Dancer', extra: Music | null = music) {
  const calls: { path: string; body: unknown }[] = [];
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.route('**/api/library/cover?*', (route) => route.fulfill({ status: 404 }));
  await page.route('**' + api + '**', (route) => {
    const req = route.request();
    expect(req.headers()['x-swd-token']).toBe('browser-fixture-token');
    const path = new URL(req.url()).pathname;
    const body = req.method() === 'POST' ? req.postDataJSON() : null;
    calls.push({ path, body });
    if (path === api + '/letter') {
      expect(body).toEqual({ ticket: 'fixture-ticket' });
      return route.fulfill({ json: ['Greeting', 'Paragraph one\nSecond line', 'Paragraph two', 'Signed\nDate'] });
    }
    if (path === api + '/nickname') return route.fulfill({ json: { name } });
    if (body) expect(body).toEqual({ vrcx: true });
    const report = body ? { ...initial, music: extra, vrcxAvailable: !!extra } : initial;
    const eligible = (report.music?.count ?? 0) >= 3 || (report.swd?.count ?? 0) >= 3;
    return route.fulfill({ json: { ...report, letterTicket: eligible ? 'fixture-ticket' : undefined } });
  });
  await page.goto(path);
  await expect(page.getByRole('heading', { name: 'WannaDance' })).toBeVisible();
  return { calls, errors };
}

const go = (page: Page, id: string) => page.locator('[data-target="' + id + '"]').click();
const startReview = (page: Page) => page.getByRole('button', { name: '开启回顾', exact: true }).click();

test('music is prepared before the report arrives and fades in on start and resume', async ({ page }) => {
  await page.addInitScript(() => {
    const copy = AudioBuffer.prototype.copyToChannel;
    AudioBuffer.prototype.copyToChannel = function (...args) {
      copy.apply(this, args);
      if (args[1] === 1) performance.mark('loop-ready');
    };
    const set = AudioParam.prototype.setValueAtTime;
    let start = NaN,
      at = NaN;
    AudioParam.prototype.setValueAtTime = function (value, time) {
      start = value;
      at = time;
      return set.call(this, value, time);
    };
    const ramp = AudioParam.prototype.linearRampToValueAtTime;
    AudioParam.prototype.linearRampToValueAtTime = function (...args) {
      performance.mark('fade', { detail: [start, args[0], args[1] - at] });
      return ramp.apply(this, args);
    };
  });
  let release!: () => void;
  const gate = new Promise<void>((done) => {
    release = done;
  });
  await page.route('**' + api, async (route) => {
    await gate;
    await route.fulfill({ json: base });
  });
  await page.goto(path);
  await page.waitForFunction(() => performance.getEntriesByName('loop-ready').length > 0);
  release();
  const control = page.locator('.tone');
  await expect(control).toBeVisible();
  await expect(page.getByRole('button', { name: '查看数据说明' })).toHaveCount(0);
  await expect(control).toHaveText('');
  await expect(control.locator('svg')).toBeVisible();
  if ((await control.getAttribute('aria-pressed')) !== 'true') await control.click();
  await expect(control).toHaveAccessibleName('暂停配乐《Ember》');
  await expect(control.locator('.beats i')).toHaveCount(5);
  await control.click();
  await expect(control).toHaveAccessibleName('播放配乐《Ember》');
  await control.click();
  await expect(control).toHaveAccessibleName('暂停配乐《Ember》');
  const fades = await page.evaluate(() =>
    performance.getEntriesByName('fade').map((m) => (m as PerformanceMark).detail)
  );
  expect(fades).toHaveLength(2);
  expect(fades[0][2]).toBeCloseTo(2.4);
  expect(fades[1][2]).toBeCloseTo(1.2);
  for (const [start, end] of fades) {
    expect(start).toBe(0);
    expect(end).toBeGreaterThan(0);
  }
});

test('series covers select all five categories including ties without leaving the chapter', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const series = [
    { major: 'Major in Fitness Dance', count: 8, songs: 5, group: 'Mylee Dance', groupCount: 6 },
    { major: 'Just Dance Series', count: 8, songs: 4, group: 'Just Dance Solo', groupCount: 8 },
    { major: 'Major in K-POP', count: 6, songs: 3 },
    { major: 'Major in ACGN Dance', count: 4, songs: 2 },
    { major: 'else', count: 1, songs: 1 },
  ].map((item, i) => ({ ...item, highlight: { ...song, group: item.group, id: String(20 + i), count: 1 } }));
  // The four closing plays in the report do not contribute to the 27 classified plays.
  await mockReport(page, base, 'Test Dancer', { ...music, count: 31, series });
  await startReview(page);
  await go(page, 'series');
  const scene = page.locator('.scene.series');
  const ring = scene.locator('svg.series-ring');
  await expect(ring.locator('.series-arc')).toHaveCount(5);
  // The space reserved for the gaps must not skew the relative play counts.
  const lengths = await ring
    .locator('.series-arc')
    .evaluateAll((paths: SVGPathElement[]) => paths.map((path) => path.getTotalLength()));
  const total = lengths.reduce((sum, length) => sum + length, 0);
  series.forEach(({ count }, i) => expect(lengths[i] / total).toBeCloseTo(count / 27, 3));
  await expect(ring.locator('[tabindex="0"]')).toHaveCount(0);
  await expect(scene.getByRole('button')).toHaveCount(5);
  await expect(scene.getByRole('link')).toHaveCount(0);
  await expect(scene.locator('h2')).toHaveText('健身舞');
  await expect(scene.locator('.copy')).toContainText('6 次 来自 Mylee Dance');
  await expect(scene.locator('.eyeline')).toContainText('并列第一');
  await expect(scene.locator('.series-share')).toHaveText('29.6%');
  // Hit the painted arc, not the center of the SVG path's bounding box.
  const arc = ring.locator('.series-arc').nth(1);
  const point = await arc.evaluate(async (path: SVGPathElement) => {
    await Promise.all(path.getAnimations().map((animation) => animation.finished));
    const middle = path.getPointAtLength(path.getTotalLength() / 2).matrixTransform(path.getScreenCTM()!);
    return { x: middle.x, y: middle.y };
  });
  // The second sector and its caption are both below and to the right.
  await page.mouse.move(point.x, point.y);
  const option = scene.getByRole('button', { name: /Just Dance/ }).locator('.series-option');
  for (const target of [arc, option]) {
    await expect
      .poll(() =>
        target.evaluate((el) => {
          const [x, y] = getComputedStyle(el).translate.split(' ').map(parseFloat);
          return x > 0 && y > 0 && Math.hypot(x, y) > 5.9;
        })
      )
      .toBe(true);
  }
  await expect(scene.locator('h2')).toHaveText('健身舞');
  await page.mouse.click(point.x, point.y);
  await expect(scene.locator('h2')).toHaveText('Just Dance');
  await expect(scene.locator('.series-center img')).toHaveAttribute('src', /just-dance-solo\.webp$/);
  await expect(arc).toHaveAttribute('data-active', 'true');
  await page.mouse.move(0, 0);
  await expect(option).toHaveCSS('translate', 'none');
  // Selection keeps the radial offset after the pointer leaves, at the original scale.
  await expect(ring.locator('.series-arc').first()).toHaveCSS('translate', 'none');
  const selected = await arc.evaluate((path: SVGPathElement) => {
    const delta = path.closest('g')!.getScreenCTM()!.inverse().multiply(path.getScreenCTM()!);
    return { x: delta.e, y: delta.f, scale: Math.hypot(delta.a, delta.b) };
  });
  expect(selected.x).toBeGreaterThan(0);
  expect(selected.y).toBeGreaterThan(0);
  expect(Math.hypot(selected.x, selected.y)).toBeCloseTo(6, 2);
  expect(selected.scale).toBeCloseTo(1, 5);
  await page.setViewportSize({ width: 320, height: 568 });
  const notes = new Set<string>();
  const shares = ['29.6%', '29.6%', '22.2%', '14.8%', '3.7%'];
  for (const [i, name] of ['健身舞', 'Just Dance', 'K-POP', '宅舞', '其他舞曲'].entries()) {
    const button = scene.getByRole('button', { name: new RegExp(name) });
    const cover = button.locator('img');
    await expect(cover).toHaveAttribute('alt', '');
    if (i === 0) await expect(cover).toHaveAttribute('src', /mylee-dance\.webp$/);
    if (i === 1) await expect(cover).toHaveAttribute('src', /just-dance-solo\.webp$/);
    await expect(cover).toBeInViewport({ ratio: 1 });
    await cover.click();
    await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'series');
    await expect(button).toHaveAttribute('aria-pressed', 'true');
    await expect(scene.getByRole('button', { pressed: true })).toHaveCount(1);
    await expect(scene.locator('h2')).toHaveText(name);
    await expect(scene.locator('.eyeline')).toContainText(i < 2 ? '并列第一' : '第 ' + (i + 1) + ' 名');
    await expect(scene.locator('.series-share')).toHaveText(shares[i]);
    await expect(page.locator('.forward')).toBeInViewport({ ratio: 1 });
    notes.add(await scene.locator('.thought').innerText());
  }
  expect(notes.size).toBe(5);
});

test('a tiny series segment remains selectable from its keyboard-accessible label', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const series = [
    { major: 'Just Dance Series', count: 1200, songs: 4, highlight: { ...song, count: 500 } },
    { major: 'Major in Fitness Dance', count: 799, songs: 2, highlight: { ...song, id: '3', count: 400 } },
    { major: 'Major in K-POP', count: 1, songs: 1, highlight: { ...second, count: 1 } },
  ];
  await mockReport(page, base, 'Test Dancer', { ...music, count: 2004, series });
  await startReview(page);
  await go(page, 'series');
  const scene = page.locator('.scene.series');
  await expect(scene.locator('.series-share')).toHaveText('60%');
  await expect(scene.locator('.series-arc').first()).toHaveCSS('animation-name', 'none');
  const tiny = scene.locator('.series-arc').last();
  expect(await tiny.evaluate((path: SVGPathElement) => path.getTotalLength())).toBeGreaterThan(1);
  const label = scene.getByRole('button', { name: /K-POP/ });
  await label.hover();
  await expect(label.locator('.series-option')).toHaveCSS('translate', 'none');
  await label.press('Enter');
  await expect(label).toHaveAttribute('aria-pressed', 'true');
  await expect(scene.locator('.series-share')).toHaveText('<0.1%');
  await expect(tiny).not.toHaveCSS('translate', 'none');
  await expect(scene.getByRole('link')).toHaveCount(0);
});

test('one series shows a representative song, while one repeated version alone skips the chapter', async ({ page }) => {
  const only = { major: 'New Dance', count: 4, songs: 2, highlight: { ...song, count: 3 } };
  await mockReport(page, base, 'Test Dancer', { ...music, series: [only] });
  await startReview(page);
  await go(page, 'series');
  await expect(page.locator('.series h2')).toHaveText('New Dance');
  await expect(page.locator('.series-ring .series-arc')).toHaveCount(1);
  await expect(page.locator('.series-ring .series-arc')).toHaveCSS('translate', 'none');
  await expect(page.locator('.series-share')).toHaveText('100%');
  const scene = page.locator('.scene.series');
  await expect(scene.getByRole('link')).toHaveCount(0);
  await expect(scene.getByRole('button')).toHaveCount(1);
  await expect(scene.getByRole('button', { name: /New Dance/, pressed: true }).locator('img')).toBeVisible();
  await mockReport(page, base, 'Test Dancer', { ...music, series: [{ ...only, songs: 1 }] });
  await startReview(page);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'meet');
  await expect(page.locator('[data-target=series]')).toHaveCount(0);
});

test('song covers and titles open the matching library ID without leaving the report', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await mockReport(page);
  await startReview(page);
  const link = (id: string) => '/#/library?view=songs&q=id%3A' + id;
  await expect(page.locator('.meet .copy a')).toHaveAttribute('href', link(song.id));
  await go(page, 'repeat');
  const sleeve = page.locator('.sleeve');
  await sleeve.hover();
  await expect(sleeve).toHaveCSS('translate', '0px -6px');
  await expect(sleeve).toHaveAttribute('href', link(song.id));
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(sleeve).toHaveCSS('translate', 'none');
  await go(page, 'track');
  const row = page.locator('.rankrow').last();
  await expect(row.locator('.tile')).toHaveAttribute('href', link(second.id));
  const opened = page.waitForEvent('popup');
  await row.locator('.songtitle').click();
  const library = await opened;
  await expect(library).toHaveURL(new URL(link(second.id), page.url()).href);
  await library.close();
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'track');
  await go(page, 'coda');
  await expect(page.locator('.edition-photo').last()).toHaveAttribute('href', link('13'));
  await page.locator('.edition-line').last().click();
  await expect(page.locator('.closing-song a')).toHaveAttribute('href', link('13'));
});

test('warm-up highlights recorded openers and lets players browse tied songs', async ({ page }) => {
  const rank = [
    { ...song, count: 4 },
    { ...second, count: 4 },
    { ...song, id: '3', title: 'A very long song title for the final warm-up track', count: 2 },
  ];
  const { errors } = await mockReport(page, base, '', {
    ...music,
    warmUp: { count: 10, days: 5, firstDays: 3, rank },
  });
  await expect(page.locator('[data-target=warmup]')).toHaveCount(0);
  await startReview(page);
  await go(page, 'warmup');
  const chapter = page.locator('.scene.warmup');
  await expect(chapter).toContainText('播放次数并列第一的热身曲');
  await expect(chapter).toContainText('有 3 天，记录里的第一首歌就是热身曲');
  await expect(chapter.locator('h2')).toHaveText('Morning');
  await chapter.getByRole('button', { name: 'Evening，4 次' }).click();
  await expect(chapter.locator('.warm-photo')).toHaveAttribute('href', '/#/library?view=songs&q=id%3A2');
  await page.setViewportSize({ width: 360, height: 760 });
  await chapter.getByRole('button', { name: /very long/ }).click();
  await expect(chapter.locator('h2')).toHaveText(rank[2].title);
  await expect(chapter).toContainText('其中有 2 次 是这首歌');
  expect(await chapter.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);
  expect(errors).toEqual([]);
});

test('the standalone report asks once per view and only loads the letter on demand', async ({ page }) => {
  const { calls, errors } = await mockReport(page);
  expect(calls).toEqual([{ path: api, body: null }]);
  await expect(page.locator('script[src*="app.js"]')).toHaveCount(0);
  const consent = page.getByRole('checkbox', { name: '加入 VRCX 播放记录' });
  await expect(consent).toBeChecked();
  await expect(consent).toBeVisible();
  await page.keyboard.press('End');
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'cover');
  await consent.uncheck();
  await expect(page.locator('[data-target=repeat]')).toHaveCount(0);
  await expect(page.locator('.cutoff')).toHaveText('1 月 1 日至 12 月 31 日');
  await go(page, 'hours');
  await expect(page.getByRole('slider', { name: /视频请求次数/ })).toHaveValue('20');
  await page.keyboard.press('Home');
  await consent.check();
  expect(calls).toEqual([{ path: api, body: null }]);
  await startReview(page);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'meet');
  expect(calls.at(-1)).toEqual({ path: api, body: { vrcx: true } });
  await expect(page.locator('.markers button')).toHaveCount(12);
  await expect(page.getByText('这一年，SWD 记得的第一次相遇', { exact: true })).toBeVisible();
  await go(page, 'hours');
  const slider = page.getByRole('slider', { name: /播放次数和天数/ });
  await slider.press('Home');
  await expect(slider).toHaveAttribute('aria-valuetext', /0 点到 1 点/);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'hours');
  await go(page, 'repeat');
  await page.getByRole('slider').press('Home');
  await expect(page.locator('.burst')).toHaveText('×1');
  await expect(page.locator('.play-time')).toContainText('05:20:01');
  await go(page, 'track');
  await page.getByRole('button', { name: /第 2 名/ }).click();
  await page.locator('.frequencies button').last().click();
  await expect(page.locator('.month-hint')).toHaveText(/12 月共播放了 1 次/);
  await go(page, 'night');
  await expect(page.getByText('那天清晨的这支舞，你还记得吗？', { exact: true })).toBeVisible();
  await go(page, 'volume');
  await expect(page.getByText('直接从本地读取的视频量', { exact: true })).toBeVisible();
  await go(page, 'ready');
  await expect(page.getByText('这些视频，刚好都准备好了', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: '后一个有记录的日子' }).click();
  await expect(page.locator('.pad-date')).toContainText('1 月 3 日');
  await go(page, 'pulse');
  await expect(page.getByRole('heading', { name: /为了让你\s*少等一会儿/ })).toBeVisible();
  await page.getByRole('button', { name: '查看响应时间分布' }).click();
  await expect(page.getByRole('dialog').getByRole('listitem')).toHaveCount(4);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: '查看响应时间分布' })).toBeFocused();
  await go(page, 'coda');
  await expect(page.locator('.editions img')).toHaveCount(4);
  await page.locator('.edition-line').last().click();
  await expect(page.locator('.edition').last()).toHaveAttribute('data-place', '0');
  await go(page, 'end');
  expect(calls).toHaveLength(2);
  await page.getByRole('button', { name: '作者寄语' }).click();
  await expect(page.getByRole('dialog', { name: '作者寄语' }).locator('.lettertext p')).toHaveCount(2);
  await expect(page.locator('.signoff')).toHaveCSS('white-space', 'pre-line');
  await page.getByRole('button', { name: '关闭' }).click();
  expect(calls.at(-1)).toEqual({ path: api + '/letter', body: { ticket: 'fixture-ticket' } });
  await expect(page.locator('.navkeys .forward')).toHaveText('我的年度海报');
  await go(page, 'cover');
  await consent.uncheck();
  await expect(page.locator('[data-target=repeat]')).toHaveCount(0);
  expect(calls).toHaveLength(3);
  await page.reload();
  await expect(consent).toBeChecked();
  expect(calls).toHaveLength(4);
  expect(calls.at(-1)).toEqual({ path: api, body: null });
  expect(errors).toEqual([]);
});

test('unchecking before starting keeps the report and poster on SWD alone', async ({ page }) => {
  const { calls } = await mockReport(page);
  await page.getByText('加入 VRCX 播放记录', { exact: true }).click();
  await expect(page.getByRole('checkbox')).not.toBeChecked();
  await startReview(page);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'meet');
  await go(page, 'end');
  await page.locator('.poster-btn').click();
  await expect(page.locator('.save')).toBeEnabled();
  expect(calls).toEqual([
    { path: api, body: null },
    { path: api + '/nickname', body: { vrcx: false } },
  ]);
});

test('unchecking during a read cancels it and keeps the SWD cover', async ({ page }) => {
  await mockReport(page);
  await page.route('**' + api, () => {});
  const aborted = page.waitForEvent('requestfailed', (r) => r.url().endsWith(api));
  await startReview(page);
  await expect(page.locator('.forward')).toBeDisabled();
  await page.getByRole('checkbox').uncheck();
  await aborted;
  await expect(page.locator('.warning')).toHaveCount(0);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'cover');
  await startReview(page);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'meet');
});

test('the poster fills the landscape dialog and stacks on phones', async ({ page }) => {
  await mockReport(page, base, '舞者的长昵称 1234567890-0507');
  await startReview(page);
  await go(page, 'end');
  await page.locator('.poster-btn').click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.locator('.save')).toBeEnabled();
  for (const [width, height] of [
    [2560, 1440],
    [1366, 768],
    [844, 390],
    [568, 320],
    [480, 320],
    [390, 844],
    [320, 568],
  ]) {
    await page.setViewportSize({ width, height });
    const preview = (await dialog.locator('canvas').boundingBox())!;
    const save = (await dialog.locator('.save').boundingBox())!;
    expect(
      await dialog.evaluate((el) => Math.max(el.scrollHeight - el.clientHeight, el.scrollWidth - el.clientWidth))
    ).toBeLessThanOrEqual(1);
    expect(save.y + save.height).toBeLessThan(height);
    if (width > height) {
      expect(preview.height).toBeGreaterThan(height * 0.79);
      expect(preview.x + preview.width).toBeLessThan(save.x);
    } else {
      expect(preview.y + preview.height).toBeLessThan(save.y);
    }
  }
  await dialog.getByRole('button', { name: '关闭' }).click();
  await expect(dialog).not.toBeVisible();
});

test('the last delayed cover reaches the open poster and its saved PNG', async ({ page }) => {
  await mockReport(page);
  let release!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/library/cover?*', async (route) => {
    if (new URL(route.request().url()).searchParams.get('id') !== song.id) return route.fallback();
    await gate;
    await route.fulfill({
      contentType: 'image/svg+xml',
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="320" height="180"><rect width="320" height="180" fill="#ff00ff"/></svg>',
    });
  });
  await startReview(page);
  await go(page, 'end');
  await page.locator('.poster-btn').click();
  const save = page.locator('.save');
  await expect(save).toBeEnabled();
  // Ignore the ranking thumbnails below the envelope.
  const magenta = (canvas: HTMLCanvasElement) => {
    const { data } = canvas.getContext('2d')!.getImageData(0, 0, canvas.width, canvas.height === 1320 ? 1320 : 760);
    let n = 0;
    for (let i = 0; i < data.length; i += 4) if (data[i] > 225 && data[i + 1] < 30 && data[i + 2] > 225) n++;
    return n;
  };
  const preview = page.locator('.poster-preview');
  expect(await preview.evaluate(magenta)).toBeLessThan(500);
  release();
  await expect.poll(() => page.locator('canvas.envelope').evaluate(magenta)).toBeGreaterThan(2000);
  await expect.poll(() => preview.evaluate(magenta)).toBeGreaterThan(500);
  const [download] = await Promise.all([page.waitForEvent('download'), save.click()]);
  const png = await buffer(await download.createReadStream());
  const url = await preview.evaluate((canvas: HTMLCanvasElement) => canvas.toDataURL());
  expect(png.equals(Buffer.from(url.split(',')[1], 'base64'))).toBe(true);
});

test('the poster uses a fixed nickname, remembers hiding it and saves an anonymous PNG', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const { calls, errors } = await mockReport(page);
  await startReview(page);
  await expect(page.locator('[data-target=track]')).toHaveCount(1);
  await go(page, 'end');
  const poster = page.getByRole('button', { name: '我的年度海报' });
  await poster.click();
  const dialog = page.getByRole('dialog'),
    toggle = dialog.getByRole('checkbox', { name: '显示 VRChat 昵称' });
  await expect(toggle).toBeChecked();
  await expect(dialog.getByRole('textbox')).toHaveCount(0);
  await expect(dialog).toContainText('Test Dancer');
  expect(calls.at(-1)).toEqual({ path: api + '/nickname', body: { vrcx: true } });
  const save = async () => {
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      dialog.getByRole('button', { name: '保存海报' }).click(),
    ]);
    expect(download.suggestedFilename()).toBe('WannaDance-2026.png');
    const png = await buffer(await download.createReadStream());
    expect(png.readUInt32BE(16)).toBe(1080);
    expect(png.readUInt32BE(20)).toBe(1653);
    await expect(dialog.locator('.poster-format')).toHaveText('PNG · 1080 × 1653');
    return png;
  };
  // Compare the signature area, independent of any album covers that finish
  // decoding while the user chooses whether to include their name.
  const signature = () =>
    dialog.locator('canvas').evaluate((canvas: HTMLCanvasElement) => {
      const { data } = canvas.getContext('2d')!.getImageData(600, 35, 417, 93);
      let green = 0;
      for (let i = 0; i < data.length; i += 4) {
        if (data[i] > 170 && data[i + 1] > 225 && data[i + 2] < 175) green++;
      }
      return green;
    });
  const signed = await save(),
    shown = await signature();
  await toggle.uncheck();
  await expect(dialog).not.toContainText('Test Dancer');
  const anonymous = await save(),
    hidden = await signature();
  expect(signed.equals(anonymous)).toBe(false);
  expect(shown - hidden).toBeGreaterThan(100);
  await page.keyboard.press('Escape');
  await poster.click();
  await expect(toggle).toBeVisible();
  await expect(toggle).not.toBeChecked();
  expect(Math.abs((await signature()) - hidden)).toBeLessThan(40);
  expect(errors).toEqual([]);
});

test('a missing nickname and a missing VRCX source leave a usable SWD poster', async ({ page }) => {
  const { calls, errors } = await mockReport(page, { ...base, vrcxAvailable: false }, '');
  await expect(page.getByRole('checkbox')).toHaveCount(0);
  await go(page, 'end');
  await page.locator('.poster-btn').click();
  await expect(page.getByRole('dialog')).toContainText('海报将不署名');
  await expect(page.getByRole('checkbox', { name: '显示 VRChat 昵称' })).toHaveCount(0);
  await expect(page.locator('.save')).toBeEnabled();
  expect(calls.at(-1)).toEqual({ path: api + '/nickname', body: { vrcx: false } });
  expect(errors).toEqual([]);
});

test('a welcome closes an empty cover only when history was readable', async ({ page }) => {
  await page.clock.setFixedTime(new Date(2026, 11, 21));
  const empty = { ...base, swd: null, vrcxAvailable: false };
  await mockReport(page, empty);
  await expect(page.locator('.intro')).toContainText('还没有找到今年的视频传送记录');
  await expect(page.getByRole('button', { name: '年度海报' })).toHaveCount(0);
  await expect(page.locator('.front .thought')).toHaveText('期待在舞池里遇见你');
  await expect(page.locator('.forward')).toBeHidden();
  await mockReport(page, { ...empty, historyUnavailable: true });
  await expect(page.locator('.intro')).toContainText('暂时无法读取');
  await expect(page.locator('.front .thought')).toHaveCount(0);
});

test('empty histories mention no letter and leave no dead navigation or identity reads', async ({ page }) => {
  const { calls, errors } = await mockReport(page, { ...base, swd: null }, '', null);
  const closing = page.locator('.front .thought');
  await expect(page.locator('.intro')).not.toContainText('信');
  await expect(closing).toHaveCount(0);
  await page.getByRole('checkbox').uncheck();
  await expect(page.locator('.forward')).toBeHidden();
  await expect(closing).toHaveText('期待在舞池里遇见你');
  await page.getByRole('checkbox').check();
  await expect(closing).toHaveCount(0);
  await startReview(page);
  await expect(page.getByRole('checkbox')).toHaveCount(0);
  await expect(page.locator('.warning')).toBeVisible();
  await expect(closing).toHaveText('期待在舞池里遇见你');
  await expect(page.locator('.markers')).toBeHidden();
  await expect(page.locator('.forward')).toBeHidden();
  await expect(page.getByText(/寄语|写给舞友的信/)).toHaveCount(0);
  expect(calls.map((c) => c.path)).toEqual([api, api]);
  expect(errors).toEqual([]);
});

test('an empty VRCX result can replace a daily SWD calendar with two months', async ({ page }) => {
  const daily = [1, 1, 1, 1, 8].map((count, i) => ({ date: '2026-01-0' + (i + 1), count }));
  const initial = {
    ...swd,
    days: 5,
    last: '2026-01-05 21:00:00',
    peak: daily[4],
    months: [{ key: '2026-01', count: 12, days: 5 }],
    daily,
  };
  const { errors } = await mockReport(page, { ...base, swd: initial });
  await expect(page.locator('.monthLabel')).toHaveText('1 月 5 日');
  const updated = {
    ...swd,
    count: 13,
    peak: daily[4],
    months: [...initial.months, { key: '2026-12', count: 1, days: 1 }],
  };
  await page.route('**' + api, (route) =>
    route.fulfill({ json: { ...base, swd: updated, vrcxAvailable: false, letterTicket: 'fixture-ticket' } })
  );
  await startReview(page);
  await expect(page.locator('.warning')).toContainText('没有找到');
  await go(page, 'calendar');
  await expect(page.locator('.monthLabel')).toHaveText('1 月');
  await expect(page.locator('.monthValue')).toContainText('12 次请求');
  await page.locator('.monthbars button').last().click();
  await expect(page.locator('.monthValue')).toContainText('1 次请求');
  expect(errors).toEqual([]);
});

test('a failed VRCX request leaves the SWD report available', async ({ page }) => {
  const { errors } = await mockReport(page);
  await page.route('**' + api, (route) => route.fulfill({ status: 503 }));
  await startReview(page);
  await expect(page.locator('.warning')).toContainText('暂时无法读取 VRCX 播放记录，刷新后可重试');
  await expect(page.getByRole('checkbox')).toHaveCount(0);
  await go(page, 'calendar');
  await expect(page.locator('.memory .eyeline')).toContainText('使用 SWD 的天数');
  expect(errors).toEqual([]);
});

const onePlay: Music = {
  playSeconds: 215,
  playCounts: { 1: 1 },
  ...timeline,
  first: '2026-01-01 00:05:00',
  last: '2026-01-01 00:05:00',
  days: 1,
  count: 1,
  songs: 1,
  firstDaySongs: 1,
  firstSong: song,
  rank: [{ ...song, count: 1, days: 1, months: { '2026-01': 1 } }],
  months: [{ key: '2026-01', days: 1, count: 1 }],
  peak: { date: '2026-01-01', count: 1 },
  streak: { from: '2026-01-01', to: '2026-01-01', days: 1 },
  hours: timeline.hours.map((_, h) => ({ count: Number(h === 0), days: Number(h === 0) })),
};

test('one VRCX play closes the cover after reading, but a failed read only offers a retry', async ({ page }) => {
  const empty = { ...base, swd: null };
  const closing = page.locator('.front .thought');
  await mockReport(page, empty, '', onePlay);
  const poster = page.getByRole('button', { name: '年度海报' });
  await expect(poster).toHaveCount(0);
  await startReview(page);
  await expect(closing).toHaveText('下次，舞池见！');
  await expect(page.locator('.forward')).toHaveText('我的年度海报');
  await poster.click();
  const [download] = await Promise.all([page.waitForEvent('download'), page.locator('.save').click()]);
  expect((await buffer(await download.createReadStream())).readUInt32BE(20)).toBe(1620);
  await page.keyboard.press('Escape');
  await mockReport(page, empty);
  await page.route('**' + api, (route) => route.fulfill({ status: 503 }));
  await startReview(page);
  await expect(page.locator('.warning')).toContainText('刷新后可重试');
  await expect(poster).toHaveCount(0);
  await expect(closing).toHaveCount(0);
});

test('a VRCX-only letter is offered after reading and disappears on opt-out', async ({ page }) => {
  const { calls, errors } = await mockReport(page, { ...base, swd: null }, '', {
    ...onePlay,
    count: 3,
    songs: 3,
    firstDaySongs: 3,
  });
  await expect(page.getByText(/寄语|写给舞友的信/)).toHaveCount(0);
  await startReview(page);
  const readLetter = page.getByRole('button', { name: '作者寄语' });
  await expect(readLetter).toBeVisible();
  await expect(page.locator('.front .thought')).toHaveCount(0);
  expect(calls.map((c) => c.path)).toEqual([api, api]);
  await readLetter.click();
  await expect(page.locator('.lettertext')).toBeVisible();
  await page.keyboard.press('Escape');
  await page.getByRole('checkbox').uncheck();
  await expect(readLetter).toHaveCount(0);
  await expect(page.locator('.forward')).toBeHidden();
  expect(calls.map((c) => c.path)).toEqual([api, api, api + '/letter']);
  expect(errors).toEqual([]);
});

test('a short SWD report can open the letter without any VRCX read', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const { calls } = await mockReport(page, { ...base, vrcxAvailable: false, swd: { ...swd, count: 3, days: 1 } });
  await expect(page.getByRole('button', { name: '年度海报' })).toBeInViewport({ ratio: 1 });
  await page.getByRole('button', { name: '作者寄语' }).click();
  await expect(page.locator('.lettertext')).toBeVisible();
  expect(calls.map((c) => c.path)).toEqual([api, api + '/letter']);
});

test('the final page keeps the poster when neither history qualifies for a letter', async ({ page }) => {
  const transfer = { ...swd, days: 2, count: 2, timed: 0, whole: { count: 0, files: 0, total: 0, days: null } };
  const { calls, errors } = await mockReport(page, { ...base, swd: transfer }, '', { ...onePlay, count: 2 });
  await startReview(page);
  await go(page, 'end');
  await expect(page.locator('.closecopy')).toContainText('舞池里播放过 1 首舞曲，共播放了 2 次');
  await expect(page.locator('.poster-btn')).toBeVisible();
  await expect(page.locator('.letter-btn')).toHaveCount(0);
  expect(calls.map((c) => c.path)).toEqual([api, api]);
  expect(errors).toEqual([]);
});

async function trackPosterLabels(page: Page) {
  await page.addInitScript(() => {
    const draw = CanvasRenderingContext2D.prototype.fillText;
    CanvasRenderingContext2D.prototype.fillText = function (...args) {
      if (this.canvas.classList.contains('poster-preview')) performance.mark('poster:' + args[0]);
      draw.apply(this, args);
    };
  });
}

test('long bilingual favorite fits the photo caption in up to three lines at natural width', async ({ page }) => {
  const title = 'おおかみは赤ずきんに恋をした, The Wolf That Fell in Love with Little Red Riding Hood';
  await page.addInitScript(() => {
    const draw = CanvasRenderingContext2D.prototype.fillText;
    CanvasRenderingContext2D.prototype.fillText = function (text, x, y, maxWidth) {
      if (this.canvas.classList.contains('poster-preview') && this.fillStyle === '#221738') {
        performance.mark('caption', { detail: { text, fits: this.measureText(text).width <= maxWidth! } });
      }
      draw.call(this, text, x, y, maxWidth);
    };
  });
  await mockReport(page);
  await page.route('**/api/library?*', (r) => r.fulfill({ json: { songs: [{ ...song, title }], total: 1 } }));
  await startReview(page);
  await go(page, 'end');
  await page.locator('.forward').click();
  await page.getByRole('checkbox', { name: '自定义我的最爱舞曲' }).check();
  await page.getByRole('textbox', { name: '搜索最爱舞曲' }).fill(title);
  await page.getByRole('button', { name: new RegExp('The Wolf') }).click();
  await expect.poll(() => page.evaluate(() => {
    const lines = performance.getEntriesByName('caption').map((mark) => (mark as PerformanceMark).detail);
    const first = lines.findIndex((line, i) => i > 0 && line.text === lines[0].text);
    const caption = first < 0 ? lines : lines.slice(0, first);
    return caption.length >= 2 && caption.length <= 3 && caption.every((line) => line.fits)
      ? caption.map((line) => line.text).join(' ') : '';
  })).toBe(title);
});

test('favorite poster uses library search and plays outside the top ranking', async ({ page }) => {
  await trackPosterLabels(page);
  const { errors } = await mockReport(page);
  const queries: string[] = [];
  const numericTitle = { id: '10329', title: '365' };
  const matchingID = { id: '365', title: 'End Of Time', artist: 'Beyoncé', group: 'K-POP' };
  const results: Record<string, (typeof numericTitle)[]> = {
    '365': [numericTitle, matchingID],
    'id:365': [matchingID],
    'End Of Time': [matchingID],
  };
  await page.route('**/api/library?*', (route) => {
    const q = new URL(route.request().url()).searchParams.get('q')!;
    queries.push(q);
    const songs = results[q] ?? [];
    return route.fulfill({ json: { songs, total: songs.length } });
  });
  await startReview(page);
  await go(page, 'end');
  await expect(page.locator('.end-actions button')).toHaveCount(1);
  await page.locator('.forward').click();
  const custom = page.getByRole('checkbox', { name: '自定义我的最爱舞曲' });
  await expect(custom).not.toBeChecked();
  const labels = () => page.evaluate(() => performance.getEntriesByType('mark').map((entry) => entry.name));
  await expect.poll(labels).toContain('poster:累计播放时长');
  expect(await labels()).toContain('poster:年度报告');
  expect(await labels()).not.toContain('poster:我的年度最爱');
  expect(await labels()).not.toContain('poster:舞曲播放次数');
  await custom.check();
  await expect(page.locator('.save')).toBeDisabled();
  const search = page.getByRole('textbox', { name: '搜索最爱舞曲' });
  await search.fill('not found');
  await expect(page.getByText('没有找到这首歌')).toBeVisible();
  await search.fill('365');
  const choices = page.locator('.favorite-results').getByRole('button');
  await expect(choices).toHaveCount(2);
  await expect(choices.filter({ hasText: 'End Of Time' })).toBeVisible();
  await choices.filter({ hasText: '#10329' }).click();
  await expect(page.locator('.chosen-song')).toContainText('365');
  await expect(page.locator('.save')).toBeEnabled();
  await expect.poll(async () => {
    const values = await labels();
    const i = values.lastIndexOf('poster:我的年度最爱');
    return values.slice(i + 1, i + 3);
  }).toEqual(['poster:2', 'poster:次']);
  expect(await labels()).toContain('poster:我的年度最爱');
  await page.locator('.chosen-song').click();
  await search.fill('id:365');
  await expect(choices).toHaveCount(1);
  await page.getByRole('button', { name: /End Of Time/ }).click();
  await page.locator('.chosen-song').click();
  await search.fill('End Of Time');
  await page.getByRole('button', { name: /End Of Time/ }).click();
  expect(queries).toEqual(['not found', '365', 'id:365', 'End Of Time']);
  await custom.uncheck();
  await expect(search).toHaveCount(0);
  await expect(page.locator('.save')).toBeEnabled();
  expect(errors).toEqual([]);
});

test('compact poster prioritizes plays and labels distinct SWD transfers', async ({ page }) => {
  await trackPosterLabels(page);
  const third = { ...song, id: '3', title: 'Noon' };
  const transfer = { ...swd, days: 1, count: 4, posterSongs: [second, song, third] };
  const covers = new Set<string>();
  page.on('request', (req) => {
    if (req.url().includes('/library/cover?')) covers.add(new URL(req.url()).searchParams.get('id')!);
  });
  await mockReport(page, { ...base, swd: transfer }, '', onePlay);
  await expect(page.locator('.insert-0')).toHaveAttribute('href', '/#/library?view=songs&q=id%3A2');
  await expect(page.locator('.insert-1')).toHaveAttribute('href', '/#/library?view=songs&q=id%3A1');
  await startReview(page);
  await expect(page.locator('.insert-0')).toHaveAttribute('href', '/#/library?view=songs&q=id%3A1');
  await expect(page.locator('.insert-1')).toHaveAttribute('href', '/#/library?view=songs&q=id%3A2');
  await page.getByRole('button', { name: '年度海报' }).click();
  await expect(page.locator('.poster-preview')).toHaveAttribute('height', '1880');
  await expect.poll(() => covers.size).toBe(3);
  const labels = await page.evaluate(() => performance.getEntriesByType('mark').map((entry) => entry.name));
  const first = labels.indexOf('poster:Morning');
  expect(first).toBeGreaterThan(0);
  expect(labels.slice(first, first + 6)).toEqual([
    'poster:Morning',
    'poster:舞池里播放了 1 次',
    'poster:Evening',
    'poster:SWD 传送过的视频',
    'poster:Noon',
    'poster:SWD 传送过的视频',
  ]);
});

test('a single play does not replace a long SWD history or create a poster ranking', async ({ page }) => {
  await trackPosterLabels(page);
  await mockReport(page, base, '', onePlay);
  await startReview(page);
  await expect(page.locator('[data-target=calendar]')).toHaveAccessibleName(/SWD 视频请求记录/);
  await go(page, 'calendar');
  await expect(page.locator('.memory .eyeline')).toContainText('使用 SWD 的天数');
  await expect(page.locator('.monthValue')).toContainText('8 次请求');
  await go(page, 'hours');
  await expect(page.getByRole('slider', { name: /视频请求次数/ })).toHaveValue('20');
  await go(page, 'end');
  await expect(page.locator('.closecopy')).toContainText('1 月 1 日，舞池里播放过 1 首舞曲');
  await page.locator('.poster-btn').click();
  await expect(page.locator('.poster-preview')).toHaveAttribute('height', '1620');
  const labels = await page.evaluate(() => performance.getEntriesByType('mark').map((entry) => entry.name));
  expect(labels).toContain('poster:使用 SWD 的天数');
  expect(labels).toContain('poster:这一年，有 6 天和 SWD 一起');
  expect(labels).toContain('poster:1 月 1 日至 12 月 31 日');
  expect(labels).toContain('poster:1 月 1 日，舞池里播放了 1 次舞曲');
  expect(labels).not.toContain('poster:舞曲播放排行');
});

test('calendar and hour chart can use different sources with matching labels', async ({ page }) => {
  const plays = {
    ...onePlay,
    days: 2,
    count: 3,
    last: '2026-01-02 07:45:00',
    months: [{ key: '2026-01', count: 3, days: 2 }],
    hours: timeline.hours.map((_, h) => ({
      count: h === 7 ? 2 : Number(h === 0),
      days: h === 7 ? 2 : Number(h === 0),
    })),
  };
  await mockReport(page, base, '', plays);
  await startReview(page);
  await expect(page.locator('[data-target=calendar]')).toHaveAccessibleName(/SWD 视频请求记录/);
  await expect(page.locator('[data-target=hours]')).toHaveAccessibleName(/播放次数最多的时段/);
  await go(page, 'hours');
  await expect(page.getByRole('slider', { name: /播放次数和天数/ })).toHaveValue('7');
  await expect(page.locator('.hours .copy')).toContainText('66.7%');
});

test('short reports retain counts and bytes without inferring a song or linking unrelated requests', async ({
  page,
}) => {
  const transfer = {
    ...swd,
    firstTitle: undefined,
    days: 1,
    timed: 12,
    responses: [12, 0, 0, 0] as Transfers['responses'],
  };
  const play = { ...onePlay, count: 3, firstSong: undefined, firstTitle: undefined, rank: [] };
  await mockReport(page, { ...base, swd: transfer }, '', play);
  const intro = page.locator('.intro');
  await expect(intro).toContainText('35.00 KB');
  await startReview(page);
  await expect(intro).toContainText('凌晨 0:05');
  await expect(intro).toContainText('3 次舞曲');
  await expect(intro).toContainText('35.00 KB');
  await expect(intro).not.toContainText('1 秒内');
  await expect(page.locator('.letter-btn')).toHaveText('作者寄语');
});

test('response copy uses the example time even if most requests were fast', async ({ page }) => {
  const example = { ...song, at: '2026-01-02 20:30:00', bytes: 1024, ms: 4800, source: '' };
  await mockReport(page, { ...base, swd: { ...swd, example, median: 3 } });
  await startReview(page);
  await go(page, 'pulse');
  await expect(page.locator('.time-summary')).toContainText('4.80 秒');
  await expect(page.locator('.pulse .thought')).not.toContainText('一眨眼');
  await expect(page.locator('.pulse .speed')).toContainText('3.00');
});

test('the final page gives a full playlist its own dates even with a single day of SWD', async ({ page }) => {
  const transfer = { ...swd, first: '2026-09-22 14:05:00', last: '2026-09-22 22:15:00', days: 1 };
  await mockReport(page, { ...base, swd: transfer });
  await startReview(page);
  await go(page, 'end');
  const end = page.locator('.closecopy');
  await expect(end.locator('h2')).toContainText('6 天');
  await expect(end.locator('.eyeline')).toHaveText('1 月 1 日 至 12 月 1 日');
  await expect(end.locator('p').first()).toContainText('9 月 22 日，SWD');
});

test('a missing first title keeps the time tied to the recorded plays', async ({ page }) => {
  const plays = { ...onePlay, firstSong: undefined, firstTitle: undefined, count: 4, songs: 4, firstDaySongs: 4, rank: [] };
  await mockReport(page, { ...base, swd: null }, '', plays);
  await startReview(page);
  await expect(page.locator('.closecopy')).toContainText('记录里的第一首歌，在凌晨 0:05 响起');
});

test('a single day of different songs closes with the first song and keeps the poster available', async ({ page }) => {
  const rank = ['Morning', 'Evening', 'Noon', 'Night'].map((title, i) => ({
    ...onePlay.rank[0],
    title,
    id: String(i + 1),
  }));
  await mockReport(page, { ...base, swd: null }, '', { ...onePlay, rank, songs: 4, count: 4, firstDaySongs: 4 });
  await startReview(page);
  await expect(page.locator('.deck')).toHaveAttribute('data-chapter', 'end');
  await expect(page.locator('.closecopy')).toContainText('舞池里播放过 4 首舞曲');
  await expect(page.locator('.closecopy a')).toHaveText('Morning');
  await page.locator('.poster-btn').click();
  await expect(page.locator('.poster-preview')).toHaveAttribute('height', '1620');
});

test('a short single visit distinguishes a video transfer from a recorded play', async ({ page }) => {
  const transfer: Transfers = { ...swd, count: 1, days: 1, timed: 1, responses: [1, 0, 0, 0] };
  const play = {
    ...timeline,
    count: 1,
    days: 1,
    songs: 1,
    firstDaySongs: 1,
    first: '2026-01-01 18:45:00',
    firstTitle: second.title,
    firstSong: second,
    rank: [],
  };
  const { errors } = await mockReport(page, { ...base, swd: transfer }, '', play);
  const intro = page.locator('.intro');
  await expect(page.locator('.scene')).toHaveCount(1);
  await expect(intro).toContainText(/5:30，SWD 传送了\s*《Morning》/);
  await expect(intro).toContainText('这次请求');
  await expect(intro).not.toContainText('播放');
  const closing = page.locator('.front .thought');
  await expect(closing).toHaveCount(0);
  await startReview(page);
  await expect(intro).toContainText(/6:45，舞池里播放了\s*《Evening》/);
  await expect(page.locator('.forward')).toHaveText('我的年度海报');
  await expect(closing).toHaveText('下次，舞池见！');
  await expect(intro).not.toContainText('Morning');
  await expect(intro).not.toContainText('这次请求');
  await page.getByRole('checkbox').uncheck();
  await expect(intro).toContainText(/5:30，SWD 传送了\s*《Morning》/);
  await expect(closing).toHaveText('下次，舞池见！');
  expect(errors).toEqual([]);
});

test('opening in January keeps the report in 2026', async ({ page }) => {
  await page.clock.setFixedTime(new Date(2027, 0, 6));
  await page.setViewportSize({ width: 320, height: 640 });
  const { errors } = await mockReport(page, { ...base, vrcxAvailable: false });
  await expect(page.locator('.cutoff')).toHaveText('1 月 1 日至 12 月 31 日');
  await go(page, 'calendar');
  const chart = page.getByRole('group', { name: '选择月份', exact: true });
  await expect(chart.getByRole('button', { name: /^1 月，8 次请求/ })).toHaveText('1');
  await chart.getByRole('button', { name: /^12 月，4 次请求/ }).click();
  await expect(page.locator('.monthLabel')).toHaveText('12 月');
  await expect(page.locator('.monthValue')).toContainText('4 次请求');
  expect(errors).toEqual([]);
});
