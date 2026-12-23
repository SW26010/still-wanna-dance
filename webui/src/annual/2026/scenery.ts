import { type Pen, type Random, circle, seeded, fade, skyGrad, sparkle, pi, tau } from './canvas';

interface Area {
  width: number;
  mobile: boolean;
  at: (fraction: number) => number;
}

// The vinyl is etched once. Its soft reflection and cast shadow stay in the page's coordinate space.
export function etchRecord(disc: HTMLCanvasElement) {
  const g = disc.getContext('2d')!,
    rnd = seeded(154697);
  const radius = disc.width / 2;
  g.setTransform(1, 0, 0, 1, radius, radius);
  g.clearRect(-radius, -radius, disc.width, disc.height);
  g.lineCap = 'round';
  function arc(r: number, a: number, span: number, width: number, tint: string, alpha: number) {
    g.beginPath();
    g.arc(0, 0, r, a, a + span);
    g.lineWidth = width;
    g.strokeStyle = tint;
    g.globalAlpha = alpha;
    g.stroke();
  }
  const pale = '#f2efff',
    dark = '#03040d';
  for (let r = radius * 0.378; r < radius * 0.95; r += 5.3 + 1.9 * rnd()) {
    // Very short, uneven changes in a groove's reflectivity show the movement of the surface.
    for (let a = rnd() * 0.16; a < tau; a += 0.039 + rnd() * 0.24) {
      const light = rnd() > 0.46;
      arc(
        r + 0.94,
        a,
        0.006 + rnd() ** 2 * 0.085,
        1.1 + rnd() * 1.15,
        light ? pale : dark,
        light ? 0.066 + rnd() * 0.169 : 0.2 + rnd() * 0.32
      );
    }
  }
  for (let i = 0; i < 76; i++) {
    const start = rnd() * tau,
      run = 0.025 + rnd() ** 2 * 0.19,
      r = radius * (0.39 + rnd() * 0.54);
    arc(r, start, run, 1.85, dark, 0.5);
    arc(r + 1.82, start, run * 0.93, 1.65, pale, 0.16 + rnd() * 0.225);
  }
  for (let i = 0; i < 215; i++) {
    const a = rnd() * tau,
      r = radius * (0.405 + rnd() * 0.54);
    arc(r, a, 0.0018 + rnd() * 0.005, 1 + rnd() * 0.9, pale, 0.14 + rnd() * 0.28);
  }
  for (const frac of [0.405, 0.562, 0.81, 0.932, 0.968]) {
    const r = radius * frac;
    for (let j = 0; j < 5; j++) arc(r + 2, rnd() * tau, 0.07 + rnd() * 0.25, 1.75, pale, 0.16);
  }
}
function city(ctx: Pen, w: number, h: number, last: boolean, rnd: Random, area: Area) {
  const small = area.mobile,
    x = area.at(small ? 0.733 : 0.757),
    y = h * (small ? 0.783 : 0.71);
  const vertical = small ? h : Math.min(h, area.width * 0.77),
    span = Math.min(w, area.width * 1.2);
  const radius = (small ? area.width : vertical) * (last ? 0.204 : 0.139);
  const bg = skyGrad(
    ctx,
    h,
    last
      ? [
          [0, '#201737'],
          [0.3, '#543778'],
          [0.54, '#ac4c7d'],
          [0.72, '#ff996a'],
          [1, '#33143e'],
        ]
      : [
          [0, '#0a0926'],
          [0.22, '#201851'],
          [0.52, '#583c99'],
          [0.67, '#e27ca0'],
          [0.79, '#ffc594'],
          [1, '#201336'],
        ]
  );
  ctx.fillStyle = bg;
  ctx.fillRect(0, 0, w, h);
  const cy = last ? y - radius * (small ? 0.44 : 0.2) : small ? y - h * 0.175 : h * 0.403;
  circle(
    ctx,
    x,
    cy,
    radius * 3.45,
    fade(ctx, x, cy, radius * 3.45, [
      [0, last ? '#fffa8fbc' : '#ffd7e5bb'],
      [0.38, last ? '#ffbd695e' : '#e9aefb70'],
      [1, '#fd7a8b00'],
    ])
  );
  ctx.save();
  ctx.translate(x, cy);
  if (last) {
    ctx.fillStyle = skyGrad(ctx, radius * 2, [
      [0, '#ffe1ae'],
      [0.5, '#ff9c91'],
      [1, '#ffa9ae'],
    ]);
    ctx.beginPath();
    ctx.arc(0, 0, radius, 0, tau);
    ctx.clip();
    for (let yy = -radius; yy <= radius; yy += radius * 0.105) {
      let hh = radius * (0.113 - 0.034 * (yy / radius + 1));
      ctx.fillRect(-radius, yy, radius * 2, hh);
    }
  } else {
    circle(
      ctx,
      0,
      0,
      radius,
      skyGrad(ctx, radius, [
        [0, '#fff8dc'],
        [1, '#ffd4bf'],
      ])
    );
    circle(ctx, 0, 0, radius * 1.22, null, '#ffe6e444', 1);
    circle(ctx, 0, 0, radius * 1.58, null, '#ffefd128', 0.9);
    ctx.beginPath();
    ctx.ellipse(0, 0, radius * 1.95, radius * 0.45, -0.25, 0, pi);
    ctx.strokeStyle = '#faf1eebd';
    ctx.lineWidth = 1;
    ctx.stroke();
    sparkle(ctx, radius * 1.36, -radius * 0.035, radius * 0.13, '#fffce1');
  }
  ctx.restore();
  for (let k = 0; k < 3; k++) {
    ctx.fillStyle = ['#80518bbb', '#573970de', '#39265dec'][k];
    ctx.beginPath();
    ctx.moveTo(0, y);
    const shift = rnd() * tau;
    for (let i = 0; i <= 124; i++) {
      const xx = i / 124,
        yn =
          y -
          h * (0.106 - 0.032 * k) -
          h * ((0.042 - 0.008 * k) * Math.sin(shift + xx * 12) + 0.012 * Math.sin(xx * 37 + shift) + 0.015 * rnd());
      ctx.lineTo(xx * w, yn);
    }
    ctx.lineTo(w, y);
    ctx.closePath();
    ctx.fill();
  }
  const lights = [];
  for (let layer = 0; layer < 2; layer++) {
    for (let b = 0; b < w; ) {
      const bw = (0.005 + 0.021 * rnd()) * span;
      const bh =
        (0.016 + 0.076 * rnd() ** 1.55 + 0.066 * (Math.abs(b - x) > span * 0.14 ? rnd() : 0.02)) *
        vertical *
        (layer === 0 ? 1.22 : 0.74);
      const top = y - bh,
        shade = layer === 0 ? '#251b49' : '#171337';
      ctx.fillStyle = shade;
      ctx.fillRect(b, top, bw + 0.5, bh);
      if (rnd() > 0.78) {
        ctx.fillRect(b + bw * 0.2, top - bh * 0.12, bw * 0.5, bh * 0.14);
        ctx.fillRect(b + bw * 0.43, top - bh * 0.27, 1, bh * 0.2);
      }
      for (let ix = b + 2; ix < b + bw - 1; ix += 3.5)
        for (let iy = top + 3; iy < y - 2; iy += 4.8) {
          if (rnd() > 0.18) continue;
          ctx.fillStyle = rnd() > 0.4 ? '#ffdf937f' : '#f69fc28a';
          ctx.fillRect(ix, iy, 1.45, 1.6);
        }
      if (rnd() > 0.38) lights.push(b + bw * 0.5);
      b += bw;
    }
  }
  ctx.fillStyle = skyGrad(ctx, h, [
    [0, '#945294'],
    [y / h, last ? '#a24e77' : '#5a3a81'],
    [1, '#0b0b23'],
  ]);
  ctx.fillRect(0, y, w, h - y);
  for (const ll of lights) {
    ctx.fillStyle = '#ffd6be';
    ctx.fillRect(ll, y - 1, 2, 1.4);
    for (let j = 0; j < 17; j++) {
      ctx.fillStyle = 'rgba(255,183,180,' + 0.26 * rnd() + ')';
      ctx.fillRect(ll + rnd() * 7 - 4, y + (h - y) * 0.7 * rnd() ** 2, 0.6 + rnd() * 4, 0.8 + rnd());
    }
  }
  for (let k = 0; k < w * 1.18; k++) {
    const yy = rnd(),
      u = yy > 0.45 ? 0.34 : 0.16;
    const xx = k % 2 === 0 ? x + (rnd() - 0.5) * span * u : rnd() * w;
    ctx.fillStyle =
      Math.abs(xx - x) < (0.063 + yy * 0.07) * span
        ? 'rgba(255,212,169,' + (1 - yy) * rnd() * 0.85 + ')'
        : 'rgba(188,148,255,' + rnd() * 0.21 + ')';
    ctx.fillRect(xx - span * 0.011, y + yy * (h - y), 0.6 + rnd() * span * 0.03, 0.4 + rnd() * 0.96);
  }
  const screen = small
    ? skyGrad(ctx, h, [
        [0, '#100c2680'],
        [0.27, '#0b0d27aa'],
        [0.48, '#100c2896'],
        [0.65, '#140a3611'],
        [0.79, '#0c092205'],
        [1, '#0a0822b0'],
      ])
    : ctx.createLinearGradient(0, 0, w, 0);
  if (!small) {
    screen.addColorStop(0, '#100b29b5');
    screen.addColorStop(area.at(0.105) / w, '#0b0823ef');
    screen.addColorStop(area.at(0.345) / w, '#100a2ddd');
    screen.addColorStop(area.at(0.607) / w, '#170e3a42');
    screen.addColorStop(area.at(0.87) / w, '#1d1b3c00');
    screen.addColorStop(1, '#0b09242b');
  }
  ctx.fillStyle = screen;
  ctx.fillRect(0, 0, w, h);
  ctx.fillStyle = skyGrad(ctx, h, [
    [0, '#0a071900'],
    [0.78, '#0a071900'],
    [1, '#0b081eae'],
  ]);
  ctx.fillRect(0, 0, w, h);
}

export function watchScene(deck: HTMLDivElement) {
  const can = deck.querySelector<HTMLCanvasElement>('.scenery')!;
  const layout = deck.querySelector<HTMLElement>('.layout')!;
  let previousPaint = '';
  function paint() {
    const r = deck.getBoundingClientRect(),
      w = Math.round(r.width),
      h = Math.round(r.height),
      page = deck.dataset.chapter || 'cover';
    if (!w || !h) return;
    const bounds = layout.getBoundingClientRect();
    const area: Area = {
      width: bounds.width,
      mobile: bounds.width <= 660,
      at: (frac) => bounds.left - r.left + bounds.width * frac,
    };
    const ratio = Math.min(2.25, window.devicePixelRatio || 1, Math.sqrt(9600000 / (w * h)), 8192 / Math.max(w, h));
    const key = [page, w, h, area.width, ratio, deck.dataset.sun].join('-');
    if (key === previousPaint) return;
    deck.style.setProperty('--light-x', area.at(0.82) + 'px');
    previousPaint = key;
    can.width = Math.round(w * ratio);
    can.height = Math.round(h * ratio);
    const ctx = can.getContext('2d')!,
      rnd = seeded(239 + page.charCodeAt(0));
    ctx.scale(can.width / w, can.height / h);
    const skyline = page === 'night' || page === 'end';
    if (skyline) city(ctx, w, h, page === 'end' || deck.dataset.sun === 'yes', rnd, area);
    drawAtmosphere(ctx, w, h, page, rnd, area);
    if (page === 'pulse') {
      for (let n = 0; n < 13; n++) {
        ctx.beginPath();
        for (let x = 0; x <= w; x += 4) {
          const yf =
            0.67 + 0.08 * Math.sin(n * 0.11 + (x / w) * 6) + 0.045 * Math.sin(n * 0.12 + (x / w) * 10) + n * 0.012;
          ctx.lineTo(x, yf * h);
        }
        ctx.strokeStyle = '#7cf3c417';
        ctx.lineWidth = 0.6;
        ctx.stroke();
      }
    }
    if (page === 'cover' || page === 'meet' || page === 'volume') {
      const many = page === 'cover';
      ctx.save();
      ctx.translate(area.at(area.mobile ? 0.66 : 0.82), h * (area.mobile ? 0.64 : 0.52));
      ctx.rotate(-0.42);
      for (let i = 0; i < (many ? 7 : 4); i++) {
        ctx.strokeStyle = 'rgba(207,201,255,' + (i === 0 ? 0.36 : 0.15 - i * 0.015) + ')';
        ctx.lineWidth = i === 0 ? 0.9 : 0.65;
        ctx.beginPath();
        ctx.ellipse(
          0,
          0,
          area.width * (0.61 + i * 0.033),
          Math.min(h, area.width * 1.18) * (0.245 + i * 0.047),
          0,
          0,
          tau
        );
        ctx.stroke();
      }
      ctx.restore();
    }
    for (let i = 0; i < Math.round(w * h * (skyline ? 0.00032 : 0.00017)); i++) {
      const px = rnd() * w,
        py = rnd() * h * (skyline ? 0.56 : 1);
      if (page === 'series' && py > h * 0.79) continue;
      if (px > area.at(0) && px < area.at(0.43) && py > h * 0.14 && py < h * 0.84 && rnd() > 0.14) continue;
      const s = rnd(),
        r = 1.05 * s * s + 0.25;
      if (s > 0.964 && !(page === 'calendar' || page === 'track')) {
        sparkle(ctx, px, py, r * (rnd() * 4 + 2), '#fffaffaa');
      } else circle(ctx, px, py, r, 'rgba(255,251,245,' + (0.12 + rnd() * 0.65) + ')');
    }
  }
  const observer = new ResizeObserver(() => paint());
  observer.observe(deck);
  observer.observe(layout);
  paint();
  return () => observer.disconnect();
}

// Paint a curtain of light behind the photos once per viewport, with the
// same seed on each visit so that changing the selection leaves the sky still.
function aurora(g: Pen, w: number, h: number, area: Area, rnd: Random) {
  const { mobile, width, at } = area;
  const x = at(mobile ? 0.62 : 0.8),
    y = h * (mobile ? 0.75 : 0.66);
  const span = Math.min(h, width * 1.35);
  g.fillStyle = fade(g, x, y, span * 0.84, [
    [0, '#77d1ee66'],
    [0.56, '#5c50da38'],
    [1, '#48349d00'],
  ]);
  g.fillRect(0, 0, w, h);
  const light = skyGrad(g, 1, [
    [0, '#697bfd00'],
    [0.48, '#498df92e'],
    [0.78, '#39edee74'],
    [0.9, '#6effc9bd'],
    [1, '#64cffe00'],
  ]);
  const step = Math.max(1, width / 920);
  g.save();
  g.globalCompositeOperation = 'screen';
  g.fillStyle = light;
  for (let px = 0; px < w + span * 0.2; px += step) {
    const u = (px - x) / width;
    const fold = 0.04 * Math.sin(24 * u) + 0.018 * Math.cos(49 * u);
    const base = y - span * (0.14 + 0.19 * Math.tanh(u * 6) + fold);
    const length = span * (0.58 + fold + 0.12 * Math.sin(15 * u) + 0.1 * rnd());
    const strength = (0.5 + 0.07 * Math.sin(112 * u) + 0.23 * rnd()) * Math.exp(-12 * u ** 2);
    g.save();
    g.transform(1, 0, length * 0.23, length, px - length * 0.23, base - length);
    g.globalAlpha = strength * 0.66;
    g.fillRect(0, 0, step + 0.8, 1);
    g.restore();
  }
  g.restore();
  for (let layer = 0; layer < 3; layer++) {
    g.beginPath();
    g.moveTo(0, h);
    for (let i = 0; i <= 480; i++) {
      const u = i / 480;
      const ridge = Math.sin(11 * u + layer) * 0.043 + Math.cos(27 * u - layer * 2) * 0.016 + rnd() * 0.006;
      g.lineTo(u * w, h * 0.854 + span * ((layer - 1) * 0.064 + ridge + 0.04 * Math.sin(u * 6 - 3)));
    }
    g.lineTo(w, h);
    g.fillStyle = ['#22205585', '#14153ede', '#0d0e29f2'][layer];
    g.fill();
  }
}

function drawAtmosphere(g: Pen, w: number, h: number, id: string, rnd: Random, area: Area) {
  const mobile = area.mobile;
  if (id === 'series') aurora(g, w, h, area, rnd);
  if (id === 'hours') {
    const x = area.at(mobile ? 0.33 : 0.73),
      y = h * (mobile ? 0.66 : 0.52),
      r = Math.max(area.width, h);
    g.fillStyle = skyGrad(g, h, [
      [0, '#10102c'],
      [0.31, '#262350'],
      [0.64, '#4a305a'],
      [1, '#291d3c'],
    ]);
    g.fillRect(0, 0, w, h);
    g.fillStyle = fade(g, x, y, r * 0.58, [
      [0, '#ed8e8126'],
      [0.48, '#ca687a23'],
      [1, '#57479f00'],
    ]);
    g.fillRect(0, 0, w, h);
    for (let j = 0; j < 7; j++) {
      g.beginPath();
      g.moveTo(-1, h);
      const y0 = 0.84 + j * 0.043;
      for (let k = -1; k <= 160; k++) {
        const u = k / 160;
        g.lineTo(w * u, h * (y0 + 0.038 * Math.sin(10 * u + 0.9 * j) + 0.002 * rnd()));
      }
      g.lineTo(w + 1, h * 0.96);
      g.lineTo(w + 1, h);
      g.closePath();
      g.fillStyle = j % 2 ? '#ffb7820b' : '#ff916716';
      g.fill();
    }
    for (let j = 0; j < 3; j++) {
      g.strokeStyle = '#ffe9c92a';
      g.lineWidth = 0.7;
      g.beginPath();
      g.ellipse(x, y, w * 0.74 + j * 16, h * 0.42 + j * 14, -0.31, Math.PI * 1.05, Math.PI * 1.94);
      g.stroke();
    }
    sparkle(g, w * 0.834, h * 0.194, 7, '#ffedc882');
  }
  if (id === 'ready') {
    const x = area.at(mobile ? 0.51 : 0.741),
      y = h * (mobile ? 0.56 : 0.423),
      r = Math.min(w, h);
    g.fillStyle = fade(g, x, y, r * 0.62, [
      [0, '#57fbcf42'],
      [0.47, '#16636164'],
      [1, '#11233400'],
    ]);
    g.fillRect(0, 0, w, h);
    for (let j = 0; j < 22; j++) {
      g.strokeStyle = 'rgba(112,244,211,' + (0.035 + 0.053 * Math.sin((Math.PI * j) / 22)) + ')';
      g.lineWidth = 0.85;
      g.beginPath();
      g.moveTo(-2, h * (0.7 + j * 0.01));
      g.bezierCurveTo(
        w * 0.48,
        h * (0.45 + j * 0.03),
        w * 0.56,
        h * (1.23 - j * 0.018),
        w * 1.06,
        h * (0.16 + j * 0.011)
      );
      g.stroke();
    }
    for (let j = 0; j < 54; j++) {
      const a = rnd() * tau,
        rad = r * (0.22 + rnd() * 0.19);
      circle(g, x + Math.cos(a) * rad, y + Math.sin(a) * rad, 0.38 + rnd(), j % 3 ? '#bdfde8a0' : '#6dfee660');
    }
  }
  if (id === 'track' || id === 'calendar') {
    const wave = id === 'track';
    g.save();
    g.globalAlpha = wave ? 0.7 : 0.45;
    g.lineWidth = 0.72;
    for (let i = 0; i < 18; i++) {
      g.strokeStyle = wave ? '#adcdff25' : '#91f5dd24';
      g.beginPath();
      g.moveTo(-20, h * (wave ? 0.91 : 0.05) + i * 4);
      if (wave) g.bezierCurveTo(w * 0.26, h * 0.43 + i * 17, w * 0.6, h * 1.57 - i * 5, w * 1.07, h * 0.65 + i * 7);
      else
        g.bezierCurveTo(
          w * 0.3,
          h * (0.38 - i * 0.009),
          w * 0.67,
          h * (-0.04 - i * 0.013),
          w * 1.2,
          h * (0.33 + i * 0.02)
        );
      g.stroke();
    }
    g.restore();
  }
  if (id === 'repeat' || id === 'coda') {
    const x = area.at(mobile ? 0.61 : 0.79),
      y = h * (mobile ? 0.65 : 0.46),
      rad = Math.min(area.width * 0.74, h) * 0.52;
    const repeat = id === 'repeat';
    g.fillStyle = fade(g, x, y, rad * 1.17, [
      [0, repeat ? '#ff93618c' : '#ffc47172'],
      [0.63, repeat ? '#ff8d401c' : '#ff80491e'],
      [1, '#321b3300'],
    ]);
    g.fillRect(0, 0, w, h);
    for (let j = 0; j < 24; j++) {
      const xx = x + rad * (rnd() - 0.5) * 1.8,
        yy = y + rad * (rnd() - 0.5) * 2,
        sz = rad * (0.012 + rnd() ** 3 * 0.17);
      circle(
        g,
        xx,
        yy,
        sz,
        fade(g, xx, yy, sz, [
          [0, '#ffcf9842'],
          [0.81, '#ffb7821c'],
          [1, '#ffb87000'],
        ])
      );
    }
    if (!repeat) {
      for (let n = 0; n < 5; n++) {
        g.strokeStyle = 'rgba(255,224,176,' + (0.21 - n * 0.024) + ')';
        g.lineWidth = 0.85;
        g.beginPath();
        g.ellipse(x, y, rad * (1.1 + n * 0.04), rad * (0.54 + n * 0.046), 0.37, 0, tau);
        g.stroke();
      }
    }
  }
}
