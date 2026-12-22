import type { Principal } from "@/api";

export function samePrincipal(a?: Principal, b?: Principal) {
  return !!a && !!b && a.type === b.type && a.id === b.id;
}

export function isAgent(p?: Principal): boolean {
  if (!p) return false;
  return (
    p.agent === true ||
    p.type === "service_account" ||
    p.via === "cli" ||
    p.via === "mcp" ||
    p.via === "service_account"
  );
}

// sameActor distinguishes a person acting in the browser from an agent acting
// on their behalf via MCP or CLI.
export function sameActor(a?: Principal, b?: Principal): boolean {
  return samePrincipal(a, b) && isAgent(a) === isAgent(b);
}

export function actorViaLabel(p?: Principal): string | undefined {
  if (!p) return undefined;
  switch (p.via) {
    case "mcp":
      return "MCP";
    case "cli":
      return "CLI";
    case "service_account":
      return "Service account";
    default:
      return p.type === "service_account" ? "Service account" : undefined;
  }
}

export function principalLabel(p?: Principal) {
  if (!p) return "Unknown owner";
  if (p.name?.trim()) return p.name.trim();
  if (p.email?.trim()) return p.email.trim();
  if (p.type === "service_account") return p.id || "Service account";
  return p.id || "Unknown owner";
}

// actorLabel names a person or their agent clearly in inline text contexts
// (history, reactions, toasts).
export function actorLabel(p?: Principal): string {
  const base = principalLabel(p);
  if (!p || !isAgent(p)) return base;
  if (p.type === "service_account") return base;
  if (p.agent_name?.trim()) return `${p.agent_name.trim()} (${base}’s agent)`;
  return `${base}’s agent`;
}

// shortActorLabel returns a compact, personal label for tight single-line UI
// slots (status banners, inbox rows, tooltips) so verbs and titles never clip.
export function shortActorLabel(p?: Principal, self?: Principal): string {
  if (!p) return "Unknown";
  if (!isAgent(p)) return principalLabel(p);
  if (p.type === "service_account") return principalLabel(p);
  const first = principalLabel(p).split(/\s+/)[0] || principalLabel(p);
  if (p.agent_name?.trim()) {
    const name = p.agent_name.trim();
    if (self && !samePrincipal(p, self)) return `${name} (${first}’s)`;
    return name;
  }
  if (self && samePrincipal(p, self)) return "Your agent";
  return `${first}’s agent`;
}

// agentTooltip describes an agent actor concisely for hover tooltips and
// accessible descriptions, including the transport when known.
export function agentTooltip(p?: Principal): string {
  if (!p || !isAgent(p)) return principalLabel(p);
  const via = actorViaLabel(p);
  if (p.type === "service_account") {
    return via ? `${principalLabel(p)} · ${via}` : principalLabel(p);
  }
  const owner = principalLabel(p);
  const head = p.agent_name?.trim()
    ? `${p.agent_name.trim()} (${owner}’s agent)`
    : `${owner}’s agent`;
  return via ? `${head} · via ${via}` : head;
}

// principalNames lists people (and agents) by name, as in "Asha, Ravi, and Ana".
export function principalNames(people: Principal[]) {
  return new Intl.ListFormat("en").format(people.map(actorLabel));
}

// Ten hues, each at least 4.5:1 with white text, so initials stay readable
// in light and dark. None is a blue near the accent color or the selection
// color of the browser: the selection of another person must not look like
// the selection of the reader.
const PRINCIPAL_COLORS = [
  "#ce2c31",
  "#cc4e00",
  "#a35829",
  "#5c7c2f",
  "#218358",
  "#008573",
  "#107d98",
  "#6550b9",
  "#ab4aba",
  "#c2298a",
];

// principalColor gives each person one color, the same in every session, for
// their cursor and the ring of their avatar. The hash is FNV-1a with a final
// mix, so ids that differ in a few characters still get different colors.
export function principalColor(p: Principal) {
  let hash = 0x811c9dc5;
  for (const char of `${p.type}:${p.id}`) {
    hash = Math.imul(hash ^ char.charCodeAt(0), 0x01000193);
  }
  hash = Math.imul(hash ^ (hash >>> 16), 0x85ebca6b);
  hash = Math.imul(hash ^ (hash >>> 13), 0xc2b2ae35);
  return PRINCIPAL_COLORS[((hash ^ (hash >>> 16)) >>> 0) % PRINCIPAL_COLORS.length];
}
