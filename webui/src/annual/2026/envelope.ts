import { type Ink, circle, seeded, sparkle, paperNoise, tau } from './canvas';

export function good(img?: HTMLImageElement): img is HTMLImageElement {
  return !!img && img.complete && img.naturalWidth > 0;
}
export function printEnvelope(
  c: HTMLCanvasElement,
  logo: HTMLImageElement,
  images: (HTMLImageElement | undefined)[],
  firstDate: string
) {
  const g = c.getContext('2d')!,
    accent = '#c5ff82',
    dark = '#2a2351';
  const rand = seeded(941);
  const sans = '"Segoe UI","Microsoft YaHei UI",sans-serif',
    big = '"Arial Black","Segoe UI Black","Segoe UI",sans-serif';
  const grad = (x: number, y: number, X: number, Y: number, stops: string[]) => {
    const f = g.createLinearGradient(x, y, X, Y);
    stops.forEach((c, i) => f.addColorStop(i / (stops.length - 1), c));
    return f;
  };
  function shape(ps: number[][], fill?: Ink, edge?: Ink, lw = 1) {
    g.beginPath();
    g.moveTo(ps[0][0], ps[0][1]);
    ps.slice(1).forEach((z) => g.lineTo(z[0], z[1]));
    g.closePath();
    if (fill) {
      g.fillStyle = fill;
      g.fill();
    }
    if (edge) {
      g.strokeStyle = edge;
      g.lineWidth = lw;
      g.stroke();
    }
  }
  function box(x: number, y: number, w: number, h: number, r: number, clr: Ink) {
    g.beginPath();
    g.roundRect(x, y, w, h, r);
    g.fillStyle = clr;
    g.fill();
  }
  function shadow(blur: number, dy: number, tint = '#160e3b77', dx = 0) {
    g.shadowColor = tint;
    g.shadowOffsetX = (dx * c.width) / 1000;
    g.shadowOffsetY = (dy * c.width) / 1000;
    g.shadowBlur = (blur * c.width) / 1000;
  }
  function label(t: string, x: number, y: number, f: string, col: Ink, a: CanvasTextAlign = 'left', limit = 920) {
    g.font = f;
    g.fillStyle = col;
    g.textAlign = a;
    g.textBaseline = 'alphabetic';
    g.fillText(t, x, y, limit);
  }
  function ticket(
    x: number,
    y: number,
    w: number,
    h: number,
    rotation: number,
    img: HTMLImageElement | undefined,
    alt: boolean
  ) {
    g.save();
    g.translate(x, y);
    g.rotate(rotation);
    shadow(19, 13, '#0b093c6c', -6);
    box(-w / 2, -h / 2, w, h, 7, '#fffbf0');
    shadow(0, 0, '#0000');
    const W = w - 30,
      H = h - 40;
    g.save();
    g.beginPath();
    g.rect(-W / 2, -h / 2 + 15, W, H);
    g.clip();
    if (good(img)) {
      const fw = img.naturalWidth,
        fh = img.naturalHeight,
        r = Math.max(W / fw, H / fh),
        vw = fw * r,
        vh = fh * r;
      g.drawImage(img, -vw / 2, -h / 2 + 15 - (vh - H) * 0.28, vw, vh);
    } else {
      const sky = grad(
        0,
        -h / 2,
        0,
        h / 2,
        alt ? ['#173458', '#6637ae', '#fe8eb9', '#ffce83'] : ['#a5defe', '#7064c1', '#081849']
      );
      g.fillStyle = sky;
      g.fillRect(-w / 2, -h / 2, w, h);
      for (let i = 0; i < 50; i++) circle(g, -0.5 * w + rand() * w, -0.5 * h + rand() * h, 1 + rand() * 2, '#fff8ee77');
      if (alt) {
        circle(g, 25, 34, 119, grad(0, -93, 0, 130, ['#fffdb7', '#ffcb82', '#ff815f']));
        for (let i = 0; i < 13; i++) {
          g.fillStyle = '#e18387';
          g.fillRect(-100, 16 + i * 11, 251, 1 + i * 0.58);
        }
        for (let n = 0; n < 2; n++) {
          const points = Array.from({ length: 55 }, (_, j) => [
            -w / 2 + (j * w) / 54,
            48 + 28 * n + 37 * Math.sin(j * 0.173 + 2 * n) + rand() * 18,
          ]);
          shape([[-w / 2, h / 2], ...points, [w / 2, h / 2]], n ? '#25173a' : '#552750');
        }
        label('STILL WANNA', 0, -83, 'italic 950 41px ' + big, '#fff', 'center', w * 0.85);
        label('DANCE?', 0, -14, 'italic 950 71px ' + big, '#faffb1', 'center', w * 0.86);
      } else {
        label('SWD', -w * 0.41, -76, 'italic 1000 48px ' + big, dark);
        label(firstDate || '2026', -w * 0.41, 26, '900 92px ' + big, '#fffcd8', 'left', w * 0.86);
        for (let i = 0; i < 37; i++) box(-w * 0.41 + i * 9.7, 82 - rand() * 28, 5, 58, 2, '#ceff97');
      }
    }
    g.restore();
    g.restore();
  }
  function grain(ps: number[][]) {
    g.save();
    shape(ps);
    g.clip();
    g.globalCompositeOperation = 'multiply';
    g.globalAlpha = 0.096;
    g.fillStyle = g.createPattern(paperNoise, 'repeat')!;
    g.fillRect(0, 0, 1000, 1000);
    g.restore();
  }
  g.setTransform(c.width / 1000, 0, 0, c.height / 1000, 0, 0);
  g.clearRect(0, 0, 1000, 1000);
  g.save();
  g.translate(497, 518);
  g.rotate(-0.107);
  g.translate(-497, -518);
  const flap = [
    [92, 400],
    [480, 129],
    [511, 124],
    [540, 141],
    [912, 400],
    [912, 885],
    [92, 885],
  ];
  shadow(33, 30, '#0f082def', -13);
  shape(flap, '#ada0e5');
  shadow(0, 0, '#0000');
  shape(flap, grad(45, 340, 946, 592, ['#b6cbff', '#e2e6ff', '#d2b2f8', '#8584d8', '#dab5f5']), '#fff4ffcc', 3);
  shape(
    [
      [91, 399],
      [498, 137],
      [912, 399],
      [512, 735],
    ],
    grad(235, 225, 662, 667, ['#ab8ccb', '#776dc0', '#533f95'])
  );
  g.save();
  g.beginPath();
  g.rect(-64, -80, 1128, 930);
  g.clip();
  ticket(321, 344, 433, 395, -0.221, images[0], false);
  ticket(662, 321, 447, 395, 0.272, images[1], true);
  g.restore();
  const left = [
      [92, 397],
      [540, 661],
      [91, 885],
    ],
    right = [
      [912, 397],
      [462, 661],
      [912, 885],
    ];
  const bottom = [
    [92, 885],
    [476, 609],
    [504, 602],
    [530, 610],
    [912, 885],
  ];
  shadow(18, -1, '#3d1d6a54', 4);
  shape(left, grad(52, 400, 462, 845, ['#f6f8ff', '#bac8fa', '#a29bdc', '#f1deff', '#9f86d1']), '#fffaffb8', 2.2);
  shape(right, grad(950, 448, 565, 883, ['#f4fafd', '#b2bef5', '#ebc8ff', '#b798e4', '#b380d3']), '#fffaffb8', 2.2);
  shadow(16, -3, '#37236756');
  shape(
    bottom,
    grad(203, 679, 851, 950, ['#b5aff2', '#e5d2fc', '#fff2d4', '#ccf9ec', '#afdbff', '#d0bafa', '#fee4ff']),
    '#fff6ffc5',
    2.5
  );
  shadow(0, 0, '#0000');
  [left, right, bottom].forEach(grain);
  g.save();
  shape([
    [91, 401],
    [502, 644],
    [912, 401],
    [912, 886],
    [91, 886],
  ]);
  g.clip();
  g.globalAlpha = 0.35;
  g.globalCompositeOperation = 'screen';
  for (let i = 0; i < 7; i++) {
    const q = 125 * i - 220;
    shape(
      [
        [q, 892],
        [q + 316, 393],
        [q + 325, 392],
        [q + 83, 892],
      ],
      grad(0, 443, 0, 904, ['#ffffff00', '#f4fffabd', '#ffffff0e'])
    );
  }
  for (let i = 0; i < 28; i++) {
    g.beginPath();
    g.ellipse(748, 990, 490 + i * 14, 151 + i * 9, -0.45, 0, tau);
    g.strokeStyle = '#fff9ff';
    g.lineWidth = 1.35;
    g.stroke();
  }
  g.restore();
  g.save();
  g.translate(504, 641);
  g.rotate(0.086);
  shadow(7, 9, '#26034248');
  circle(g, 0, 0, 94, '#f5ffe4');
  shadow(0, 0, '#0000');
  circle(g, 0, 0, 87, '#10361d');
  if (good(logo)) {
    g.save();
    g.beginPath();
    g.arc(0, 0, 84, 0, tau);
    g.clip();
    g.drawImage(logo, -84, -84, 168, 168);
    g.restore();
  }
  g.restore();
  g.save();
  g.translate(825, 760);
  g.rotate(0.23);
  const ink = '#372652b5';
  circle(g, 0, 0, 63, null, ink, 3.2);
  circle(g, 0, 0, 54, null, ink, 1.7);
  label('SWD', 0, -11, 'italic 1000 25px ' + big, ink, 'center');
  label('2026', 0, 20, '800 27px ' + sans, ink, 'center');
  sparkle(g, 0, 38, 8, ink);
  for (let i = 0; i < 4; i++) {
    g.beginPath();
    g.moveTo(-160, 15 * i);
    g.bezierCurveTo(-127, 15 * i - 40, -94, 15 * i + 11, -47, 15 * i - 19);
    g.strokeStyle = ink;
    g.lineWidth = 2;
    g.stroke();
  }
  g.restore();
  g.save();
  g.translate(42, 762);
  g.rotate(-0.078);
  shadow(15, 13, '#2513404d', -2);
  box(0, 0, 471, 126, 13, accent);
  shadow(0, 0, '#0000');
  for (let k = 0; k < 11; k++) box(26 + 6 * k, 23, k % 4 === 1 ? 4 : 2, 80, 0, dark);
  label('2026', 99, 94, 'italic 1000 81px ' + big, '#201834', 'left', 210);
  label('YEAR IN', 346, 53, '950 24px ' + sans, dark);
  label('DANCE', 346, 85, '950 24px ' + sans, dark);
  g.restore();
  g.restore();
  sparkle(g, 919, 399, 30, '#ffffe2');
  sparkle(g, 145, 412, 18, '#ffffe7');
}
