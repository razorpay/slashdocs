// The deployment's brand, which the server injects into index.html when an
// operator sets SLASHDOCS_BRAND_*. Without it, the app keeps the slashdocs
// name and wordmark.
declare global {
  interface Window {
    __SLASHDOCS_BRAND__?: {
      name?: string;
      logo?: string;
      logoDark?: string;
      gradient?: string[];
    };
  }
}

export const DEFAULT_PRODUCT_NAME = "slashdocs";

function injectedBrand() {
  return typeof window !== "undefined" ? window.__SLASHDOCS_BRAND__ : undefined;
}

// isBranded reports whether the operator set a brand. A branded deployment is
// an organization's own workspace: it skips the slashdocs marketing pages.
export function isBranded(): boolean {
  return injectedBrand() !== undefined;
}

// productName is the name people see for this deployment.
export function productName(): string {
  return injectedBrand()?.name?.trim() || DEFAULT_PRODUCT_NAME;
}

// productSlug is productName as a lowercase identifier ("Acme Artifacts" →
// "acme-artifacts"), for MCP server names in commands and config files.
export function productSlug(): string {
  const slug = productName()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return slug || DEFAULT_PRODUCT_NAME;
}

// brandLogo returns the URLs of the operator's logo, or null for the
// slashdocs wordmark. dark is the logo for the dark theme, when there is one.
export function brandLogo(): { light: string; dark?: string } | null {
  const brand = injectedBrand();
  if (!brand?.logo) {
    return null;
  }
  return { light: brand.logo, dark: brand.logoDark };
}

const HEX_COLOR = /^#[0-9a-f]{6}$/i;

// brandGradient returns the deep and the bright stop of the operator's hero
// gradient (SLASHDOCS_BRAND_GRADIENT), or null for the slashdocs blues.
export function brandGradient(): { deep: string; bright: string } | null {
  const stops = injectedBrand()?.gradient;
  if (
    !Array.isArray(stops) ||
    stops.length !== 2 ||
    !stops.every((c) => HEX_COLOR.test(c))
  ) {
    return null;
  }
  return { deep: stops[0].toLowerCase(), bright: stops[1].toLowerCase() };
}
