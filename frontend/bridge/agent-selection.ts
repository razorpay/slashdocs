// Adapted from the Friends.dev selection in client/mp.js. See Friends-LICENSE.txt.
const PAD = 8;
const GAP = 5;
const MAX_GLOW_DOTS = 24_000;

function hash(n: number) {
  const s = Math.sin(n * 127.1 + 311.7) * 43758.5453;
  return s - Math.floor(s);
}

function ease(x: number, first = 0.22, second = 0.36) {
  if (x <= 0 || x >= 1) return x <= 0 ? 0 : 1;
  let t = x;
  for (let i = 0; i < 5; i++) {
    const r = 1 - t;
    const error = 3 * t * r * (first * r + second * t) + t ** 3 - x;
    const slope = first * r * r + 2 * (second - first) * r * t + (1 - second) * t * t;
    t -= error / (3 * slope);
  }
  return 1 - (1 - t) ** 3;
}

function flicker(seed: number, time: number) {
  const phase = time * 3 + hash(seed) * 50;
  const step = Math.floor(phase);
  const f = phase - step;
  const dim = (n: number) =>
    hash(seed * 0.731 + n * 17.17) < 0.39
      ? 0.33 + 0.27 * hash(seed * 1.913 + n * 5.71)
      : 0.072 * hash(seed * 1.913 + n * 5.71);
  const a = dim(step);
  return 1 - a - (dim(step + 1) - a) * f * f * (3 - 2 * f);
}

function trails(
  ctx: CanvasRenderingContext2D,
  side: number,
  length: number,
  time: number,
) {
  const latest = Math.floor(time * 14);
  for (let i = latest; i >= Math.max(0, latest - 36); i--) {
    if (Math.floor(hash(i) * 4) !== side) continue;
    const distance =
      GAP * Math.max(1, Math.round((hash(i + 19) * Math.min(480, length / 2)) / GAP));
    const age = time - i / 14;
    const life = 0.3 + distance / 290;
    const fromEnd = hash(i + 31) < 0.5;
    if (age > life) {
      const flash = 1 - (age - life) / 0.6;
      if (flash <= 0) continue;
      const size = 1.5 + 1.8 * flash;
      ctx.globalAlpha = flash;
      ctx.fillRect(
        (fromEnd ? length - distance : distance) - size / 2,
        -size / 2,
        size,
        size,
      );
      continue;
    }
    const head = distance * ease(age / life, 0.16, 0.3);
    for (let j = 0; j <= 8 && head >= j * 4; j++) {
      const x = head - j * 4;
      const size = j ? 1.5 * (1 - (0.6 * j) / 9) : 2.4;
      ctx.globalAlpha = j ? 0.55 * (1 - j / 9) : 1;
      ctx.fillRect((fromEnd ? length - x : x) - size / 2, -size / 2, size, size);
    }
  }
}

export function createAgentSelection(layer: HTMLElement) {
  let ctx: CanvasRenderingContext2D | null = null;
  let width = 0,
    height = 0;
  let dots = 0;

  function begin() {
    width = window.innerWidth;
    height = window.innerHeight;
    dots = 0;
    ctx?.clearRect(0, 0, width, height);
  }

  function draw(
    bounds: DOMRect,
    color: string,
    working: boolean,
    elapsedMs: number,
    reduced: boolean,
    dark: boolean,
  ) {
    const x = bounds.left - PAD,
      y = bounds.top - PAD;
    const w = bounds.width + 2 * PAD,
      h = bounds.height + 2 * PAD;
    if (x > width || y > height || x + w < 0 || y + h < 0) return;
    if (!ctx) {
      const canvas = document.createElement("canvas");
      ctx = canvas.getContext("2d");
      if (!ctx) return;
      canvas.style.cssText =
        "position:absolute;inset:0;z-index:0;width:100%;height:100%;pointer-events:none";
      canvas.setAttribute("aria-hidden", "true");
      layer.prepend(canvas);
    }
    const { canvas } = ctx;
    const scale = Math.min(2, window.devicePixelRatio || 1);
    if (
      canvas.width !== Math.round(width * scale) ||
      canvas.height !== Math.round(height * scale)
    ) {
      canvas.width = Math.round(width * scale);
      canvas.height = Math.round(height * scale);
    }
    ctx.setTransform(scale, 0, 0, scale, 0, 0);

    const t = reduced ? 1.15 : elapsedMs / 1000;
    const work = working ? ease(t / 0.42) : 0;
    const progress = ease(t / 0.52);
    const reveal = progress * (w + h);
    const fade = ease((t - 0.22) / 0.42);
    const phase = working ? t : 0;
    const pulse = 1 - 0.48 * Math.cos((phase * Math.PI * 2) / 2.8);
    const glow = (dark ? 0.9 : 0.675) * (0.5 + 0.5 * work) * fade * pulse;

    function band(
      c: CanvasRenderingContext2D,
      length: number,
      depth: number,
      start: number,
      end: number,
    ) {
      if (!glow || dots >= MAX_GLOW_DOTS) return;
      c.globalCompositeOperation = dark ? "lighter" : "source-over";
      for (let channel = -1; channel <= 1; channel++) {
        c.fillStyle = channel
          ? `hsl(from ${color} calc(h + ${channel * 34}) s l)`
          : color;
        const shift = channel * 0.91;
        for (let row = 0; row < 10; row++) {
          const d = (row + 0.5) * 3.5 * 0.866;
          if (d > depth / 2) break;
          const mask = 0.3 + 0.7 * Math.max(0, 1 - d / PAD) ** 0.8;
          const strength = glow * mask * Math.min(1, d / 3) * (1 - d / 30) ** 1.4;
          const offset = 1.75 * (1 + (row & 1)) + ((channel + 1 + row) % 3) * 3.5;
          const from = offset + Math.ceil((Math.max(d, start) - offset) / 10.5) * 10.5;
          const to = Math.min(end, length - d);
          for (let u = from; u < to && dots < MAX_GLOW_DOTS; u += 10.5, dots++) {
            const a = Math.sin(u * 0.075 + phase * 1.1 + d * 0.06 + shift);
            const b = Math.cos(u * 0.03 - phase * 0.7 + shift * 0.6);
            c.globalAlpha = strength * (0.16 + 0.84 * (0.5 + 0.5 * a * b) ** 1.6);
            c.fillRect(u - 0.85, d - 0.85, 1.7, 1.7);
          }
        }
      }
      c.fillStyle = color;
      c.globalCompositeOperation = "source-over";
    }

    ctx.save();
    ctx.translate(x, y);
    ctx.fillStyle = color;
    ctx.globalAlpha = 0.02 * progress;
    ctx.beginPath();
    ctx.roundRect(0, 0, w, h, 6);
    ctx.fill();
    const origins = [x, y, width - x - w, height - y - h];
    let along = -w / 2;
    for (let side = 0; side < 4; side++) {
      const length = side % 2 ? h : w;
      const depth = side % 2 ? w : h;
      const start = Math.max(0, -origins[side]);
      const end = Math.min(length, (side % 2 ? height : width) - origins[side]);
      const inset = origins[(side + 1) % 4];
      if (start < end && inset >= -30 && inset <= (side % 2 ? width : height) + 3) {
        band(ctx, length, depth, start, end);
        const first = Math.ceil((start + along) / GAP) * GAP - along;
        for (let u = first; u < end; u += GAP) {
          const s = Math.abs(along + u);
          if (Math.min(s, 2 * (w + h) - s) > reveal) continue;
          const corner = Math.max(0, 6 - Math.min(u, length - u));
          const v = 6 - Math.sqrt(36 - corner * corner);
          ctx.globalAlpha = working ? flicker(s, phase) : 1;
          ctx.fillRect(u - 0.75, v - 0.75, 1.5, 1.5);
        }
        if (working && !reduced && t > 0.52) trails(ctx, side, length, t - 0.52);
      }
      ctx.globalAlpha = fade;
      ctx.fillStyle = dark ? "#171717" : "#fff";
      ctx.fillRect(-2.5, -2.5, 5, 5);
      ctx.fillStyle = ctx.strokeStyle = color;
      ctx.lineWidth = 1.2;
      ctx.strokeRect(-1.9, -1.9, 3.8, 3.8);
      ctx.fillRect(-0.7, -0.7, 1.4, 1.4);
      ctx.translate(length, 0);
      ctx.rotate(Math.PI / 2);
      along += length;
    }
    ctx.restore();
  }

  function clear() {
    ctx?.canvas.remove();
    ctx = null;
  }

  return { begin, draw, clear };
}
