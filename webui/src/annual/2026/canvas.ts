// Original artwork shared by the animated story, envelope and poster.
export type Pen = CanvasRenderingContext2D;
type Stops = [number, string][];
export type Ink = string | CanvasGradient;
export type Random = () => number;

export const pi = Math.PI,
  tau = pi * 2;
export function seeded(seed: number) {
  return () => {
    seed = (Math.imul(1664525, seed) + 1013904223) >>> 0;
    return seed / 4294967296;
  };
}
export function circle(ctx: Pen, x: number, y: number, r: number, fill: Ink | null, stroke?: string, w = 1) {
  ctx.beginPath();
  ctx.arc(x, y, r, 0, tau);
  if (fill) {
    ctx.fillStyle = fill;
    ctx.fill();
  }
  if (stroke) {
    ctx.strokeStyle = stroke;
    ctx.lineWidth = w;
    ctx.stroke();
  }
}
export function fade(ctx: Pen, x: number, y: number, r: number, stops: Stops) {
  const g = ctx.createRadialGradient(x, y, 0, x, y, r);
  for (const [p, col] of stops) g.addColorStop(p, col);
  return g;
}
export function skyGrad(ctx: Pen, height: number, stops: Stops) {
  const g = ctx.createLinearGradient(0, 0, 0, height);
  for (const [p, col] of stops) g.addColorStop(p, col);
  return g;
}
export function sparkle(ctx: Pen, x: number, y: number, s: number, c: string) {
  ctx.save();
  ctx.translate(x, y);
  ctx.beginPath();
  ctx.moveTo(0, -s);
  for (let i = 0; i < 4; i++) {
    ctx.quadraticCurveTo(0.075 * s, -0.075 * s, s, 0);
    ctx.rotate(pi / 2);
  }
  ctx.fillStyle = c;
  ctx.fill();
  ctx.restore();
}
function noise() {
  const g = document.createElement('canvas');
  g.width = g.height = 142;
  const ctx = g.getContext('2d')!,
    rnd = seeded(19),
    pixels = ctx.createImageData(142, 142);
  for (let i = 0; i < pixels.data.length; i += 4) {
    let v = 255 * rnd();
    pixels.data[i] = v;
    pixels.data[i + 1] = v;
    pixels.data[i + 2] = v;
    pixels.data[i + 3] = 185;
  }
  ctx.putImageData(pixels, 0, 0);
  return g;
}
export const paperNoise = noise();
export function paperTexture(onReady: (url: string) => void) {
  let alive = true;
  let url: string | undefined;
  paperNoise.toBlob((blob) => {
    if (alive && blob) {
      url = URL.createObjectURL(blob);
      onReady('url(' + url + ')');
    }
  });
  return () => {
    alive = false;
    if (url) URL.revokeObjectURL(url);
  };
}
