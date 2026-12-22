// Gradient maps for RazorSense in a deployment's brand colors. The shader
// colors each pixel by looking up its brightness, left to right, in a gradient
// map image. The slashdocs maps in public/razorsense run grey → blue → white →
// grey (light) and blue → black → blue (dark); these follow the same shape
// with the brand's deep and bright stops, so the backdrop keeps its look.

type RGB = [number, number, number];
export type GradientStop = [position: number, color: string];

const WHITE: RGB = [255, 255, 255];
const BLACK: RGB = [0, 0, 0];

function parseHex(hex: string): RGB {
  const n = Number.parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

// mix returns a in proportion amount, and b for the rest, as an rgb() color.
function mix(a: RGB, b: RGB, amount: number): string {
  const c = a.map((v, i) => Math.round(v * amount + b[i] * (1 - amount)));
  return `rgb(${c[0]}, ${c[1]}, ${c[2]})`;
}

function rgb(c: RGB): string {
  return `rgb(${c[0]}, ${c[1]}, ${c[2]})`;
}

export type GradientMapKind = "outer" | "outerDark" | "center" | "centerDark";

// gradientMapStops returns the color stops of one gradient map, from 0 to 1.
export function gradientMapStops(
  kind: GradientMapKind,
  deepHex: string,
  brightHex: string,
): GradientStop[] {
  const deep = parseHex(deepHex);
  const bright = parseHex(brightHex);
  const grey: RGB = [131, 133, 141];
  switch (kind) {
    case "outer":
      return [
        [0, rgb(grey)],
        [0.12, mix(deep, grey, 0.5)],
        [0.25, rgb(deep)],
        [0.36, rgb(bright)],
        [0.5, mix(bright, WHITE, 0.5)],
        [0.58, mix(bright, WHITE, 0.15)],
        [0.64, "rgb(238, 242, 241)"],
        [0.75, "rgb(220, 223, 225)"],
        [0.88, "rgb(235, 237, 238)"],
        [0.94, "rgb(190, 191, 195)"],
        [1, "rgb(144, 146, 151)"],
      ];
    case "outerDark":
      return [
        [0, rgb(bright)],
        [0.06, mix(bright, deep, 0.5)],
        [0.125, rgb(deep)],
        [0.19, mix(deep, BLACK, 0.5)],
        [0.25, mix(deep, BLACK, 0.2)],
        [0.31, mix(deep, BLACK, 0.45)],
        [0.375, mix(deep, BLACK, 0.55)],
        [0.44, mix(deep, BLACK, 0.08)],
        [0.5, rgb(BLACK)],
        [0.875, rgb(BLACK)],
        [0.94, mix(deep, BLACK, 0.7)],
        [1, mix(bright, WHITE, 0.7)],
      ];
    case "center":
      return [
        [0, mix(bright, WHITE, 0.22)],
        [0.19, mix(bright, WHITE, 0.22)],
        [0.31, mix(bright, WHITE, 0.1)],
        [0.47, rgb(WHITE)],
        [0.62, mix(bright, WHITE, 0.1)],
        [0.94, mix(bright, WHITE, 0.22)],
        [1, mix(bright, WHITE, 0.22)],
      ];
    case "centerDark":
      return [
        [0, mix(deep, BLACK, 0.15)],
        [0.5, mix(deep, BLACK, 0.05)],
        [0.75, mix(deep, BLACK, 0.05)],
        [1, mix(deep, BLACK, 0.15)],
      ];
  }
}

const cache = new Map<string, string | null>();

// gradientMapURL draws a gradient map and returns it as a data: URL, or null
// when the browser cannot draw on a canvas.
export function gradientMapURL(
  kind: GradientMapKind,
  deep: string,
  bright: string,
): string | null {
  const key = `${kind}:${deep}:${bright}`;
  const cached = cache.get(key);
  if (cached !== undefined) return cached;
  let url: string | null = null;
  try {
    const canvas = document.createElement("canvas");
    canvas.width = 256;
    canvas.height = 4;
    const ctx = canvas.getContext("2d");
    if (ctx) {
      const gradient = ctx.createLinearGradient(0, 0, canvas.width, 0);
      for (const [position, color] of gradientMapStops(kind, deep, bright)) {
        gradient.addColorStop(position, color);
      }
      ctx.fillStyle = gradient;
      ctx.fillRect(0, 0, canvas.width, canvas.height);
      url = canvas.toDataURL("image/png");
    }
  } catch {
    url = null;
  }
  cache.set(key, url);
  return url;
}
