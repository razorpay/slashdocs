import { expect, it } from "vitest";
import { gradientMapStops, type GradientMapKind } from "./brand-gradient";

const kinds: GradientMapKind[] = ["outer", "outerDark", "center", "centerDark"];

it("runs every gradient map from 0 to 1 in order", () => {
  for (const kind of kinds) {
    const positions = gradientMapStops(kind, "#003542", "#006a8b").map(([p]) => p);
    expect(positions[0]).toBe(0);
    expect(positions.at(-1)).toBe(1);
    expect([...positions].sort((a, b) => a - b)).toEqual(positions);
  }
});

it("puts the brand's deep and bright stops into the light map", () => {
  const colors = gradientMapStops("outer", "#003542", "#006a8b").map(([, c]) => c);
  expect(colors).toContain("rgb(0, 53, 66)");
  expect(colors).toContain("rgb(0, 106, 139)");
});

it("keeps the dark map black in the middle, so text over it reads", () => {
  const stops = gradientMapStops("outerDark", "#003542", "#006a8b");
  expect(stops.filter(([p]) => p >= 0.5 && p <= 0.875).map(([, c]) => c)).toEqual([
    "rgb(0, 0, 0)",
    "rgb(0, 0, 0)",
  ]);
});
