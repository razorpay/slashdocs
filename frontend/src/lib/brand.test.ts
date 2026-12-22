import { afterEach, expect, it } from "vitest";
import { brandGradient, brandLogo, isBranded, productName, productSlug } from "./brand";

afterEach(() => {
  delete window.__SLASHDOCS_BRAND__;
});

it("keeps the slashdocs name and wordmark without a brand", () => {
  expect(productName()).toBe("slashdocs");
  expect(productSlug()).toBe("slashdocs");
  expect(brandLogo()).toBeNull();
  expect(isBranded()).toBe(false);
  expect(brandGradient()).toBeNull();
});

it("uses the brand that the server injects", () => {
  window.__SLASHDOCS_BRAND__ = {
    name: "Acme Artifacts",
    logo: "/brand/logo.svg?v=1",
    logoDark: "/brand/logo-dark.svg?v=2",
  };
  expect(productName()).toBe("Acme Artifacts");
  expect(productSlug()).toBe("acme-artifacts");
  expect(isBranded()).toBe(true);
  expect(brandLogo()).toEqual({
    light: "/brand/logo.svg?v=1",
    dark: "/brand/logo-dark.svg?v=2",
  });
});

it("falls back to slashdocs for a name without letters or digits", () => {
  window.__SLASHDOCS_BRAND__ = { name: " ✦ " };
  expect(productSlug()).toBe("slashdocs");
});

it("reads a brand gradient of two hex colors, and ignores anything else", () => {
  window.__SLASHDOCS_BRAND__ = { gradient: ["#003542", "#006A8B"] };
  expect(brandGradient()).toEqual({ deep: "#003542", bright: "#006a8b" });
  window.__SLASHDOCS_BRAND__ = { gradient: ["#003542"] };
  expect(brandGradient()).toBeNull();
  window.__SLASHDOCS_BRAND__ = { gradient: ["#003542", "teal"] };
  expect(brandGradient()).toBeNull();
});
