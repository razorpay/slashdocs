import { resolveAnchor } from "./anchoring/index.ts";
import { renderedTextOf } from "./anchoring/rendered-text.ts";
import { reducedMotion, scrollBehavior, textLines } from "./dom.ts";
import { AGENT_PATHS, ARROW_PATH, ICON_SPARK } from "./agent-icons.ts";
import { createAgentSelection } from "./agent-selection.ts";
import { agentCSS } from "./agent-styles.ts";

export type AgentCursor = {
  session: string;
  name: string;
  owner: string;
  agent?: keyof typeof AGENT_PATHS;
  color: string;
  state: "looking" | "editing" | "edited" | "done";
  element_id?: string;
  text?: string;
  message?: string;
  seq: number;
  version_id: string;
};

type AgentTarget = { el: Element; range?: Range };

function agentTarget(
  d: Document,
  { element_id, text }: AgentCursor,
): AgentTarget | null {
  if (element_id) {
    const matches = d.querySelectorAll(`#${CSS.escape(element_id)}`);
    return matches.length === 1 ? textTarget(matches[0]) : null;
  }
  if (!text) return null;
  const rendered = renderedTextOf(d.body);
  const first = rendered.text.indexOf(text);
  if (first < 0 || first !== rendered.text.lastIndexOf(text)) return null;
  const range = resolveAnchor(d.body, { quote: text }, () => rendered);
  const el = range?.startContainer.parentElement;
  return range && el ? { el, range } : null;
}

function textTarget(el: Element): AgentTarget {
  if (!el.matches("h1,h2,h3,h4,h5,h6,p,li,blockquote")) return { el };
  const children = Array.from(el.childNodes).filter((node) =>
    node.nodeType === Node.TEXT_NODE
      ? node.textContent?.trim()
      : !(node.nodeType === Node.ELEMENT_NODE && (node as Element).matches("button")),
  );
  if (children.length !== 1 || children[0].nodeType !== Node.TEXT_NODE) return { el };
  const range = el.ownerDocument.createRange();
  range.selectNodeContents(children[0]);
  return { el, range };
}

const agentLabels = {
  claude: "Claude Code",
  codex: "Codex",
  cursor: "Cursor",
  grok: "Grok Build",
};
export function agentBadge(el: HTMLElement, agent: AgentCursor["agent"]) {
  const key = agent && Object.hasOwn(agentLabels, agent) ? agent : undefined;
  const tool = key ? agentLabels[key] : "Agent";
  el.innerHTML = key
    ? `<svg viewBox="0 0 24 24" width="12" height="12" aria-hidden="true"><path fill="currentColor" d="${AGENT_PATHS[key]}"/></svg>`
    : ICON_SPARK;
  return tool;
}

const statuses = { editing: "Editing", looking: "Looking here", edited: "Edited" };
const icons = {
  looking: '<circle cx="8" cy="8" r="3"/>',
  editing: Array.from(
    { length: 10 },
    (_, i) =>
      `<circle cx="8" cy="2" r="${0.55 + i / 14}" opacity="${0.16 + i * 0.09}" transform="rotate(${36 * i} 8 8)"/>`,
  ).join(""),
  edited:
    '<path d="M5 8.2 7.1 10.3 11.4 5.8" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>',
};

function createPointer(
  layer: HTMLElement,
  target: AgentTarget,
  stopFollowing: () => void,
) {
  const el = document.createElement("div");
  el.className = "slashdocs-agent";
  el.innerHTML = `<svg aria-hidden="true" width="20" height="20" viewBox="0 0 20 20">
      <path d="${ARROW_PATH}" fill="var(--agent-color)" stroke="white" stroke-width="1.5" stroke-linejoin="round"/>
    </svg>
    <button type="button" disabled></button>
    <div role="status"><svg aria-hidden="true" viewBox="0 0 16 16" fill="currentColor"></svg><span></span></div>`;
  const tag = el.querySelector("button")!;
  const status = el.querySelector<HTMLElement>("[role=status]")!;
  const cursor = {
    el,
    tag,
    status,
    target,
    x: innerWidth - 60,
    y: innerHeight - 60,
    since: performance.now(),
    width: 0,
    placement: "",
    lift: 0,
  };
  tag.onclick = () => {
    stopFollowing();
    cursor.target.el.scrollIntoView({
      block: "center",
      behavior: scrollBehavior(cursor.target.el.ownerDocument),
    });
  };
  layer.appendChild(el);
  return cursor;
}

type Pointer = ReturnType<typeof createPointer> & { event: AgentCursor };

function update(cursor: Pointer) {
  const {
    el,
    tag,
    status,
    event: { name, color, state, message, agent },
  } = cursor;
  if (state === "done") return;
  el.style.setProperty("--agent-color", color);
  const tool = agentBadge(tag, agent);
  const user = document.createElement("span");
  user.textContent = name.endsWith(".bot") ? name.split("@")[0] : name;
  tag.append(tool, user);
  tag.title = `${tool} · ${name}`;
  if (!tag.disabled) tag.setAttribute("aria-label", `Jump to ${name}’s agent`);
  status.dataset.state = state;
  status.querySelector("svg")!.innerHTML = icons[state];
  status.querySelector("span")!.textContent = message || statuses[state];
  cursor.width = Math.max(status.offsetWidth, tag.offsetWidth);
}

export function createAgentLayer(
  doc: () => Document | null,
  refresh: () => void,
  stopFollowing: () => void,
) {
  const layer = document.createElement("div");
  layer.className = "slashdocs-agents";
  const style = document.createElement("style");
  style.textContent = agentCSS;
  document.head.appendChild(style);
  document.body.appendChild(layer);
  const selection = createAgentSelection(layer);
  const pointers = new Map<string, Pointer>();
  const showing = new Set<string>();
  let lastFrame = 0;
  let wake = 0;
  let width = innerWidth,
    height = innerHeight;

  function clear() {
    window.clearTimeout(wake);
    for (const pointer of pointers.values()) pointer.el.remove();
    pointers.clear();
    selection.clear();
    showing.clear();
    lastFrame = 0;
  }

  function receive(event: AgentCursor, element?: Element) {
    const d = doc();
    const prior = pointers.get(event.session);
    const target =
      event.state !== "done" &&
      d?.body &&
      (element ? textTarget(element) : agentTarget(d, event));
    if (!target) {
      prior?.el.remove();
      pointers.delete(event.session);
      if (!pointers.size) clear();
    } else {
      const pointer = prior ?? {
        ...createPointer(layer, target, stopFollowing),
        event,
      };
      if (pointer.target.el !== target.el) pointer.since = performance.now();
      pointer.event = event;
      pointer.target = target;
      pointers.set(event.session, pointer);
      update(pointer);
    }
    refresh();
  }

  function tick(now: number, activePeople: Set<string>) {
    window.clearTimeout(wake);
    let animate = false;
    const d = doc();
    if (!d?.body) {
      clear();
      return false;
    }
    const reduced = reducedMotion(d);
    const dark =
      d.documentElement.dataset.slashdocsSurface === "dark" ||
      (!d.documentElement.dataset.slashdocsSurface &&
        matchMedia("(prefers-color-scheme: dark)").matches);
    layer.toggleAttribute("data-dark", dark);
    const resized = width !== innerWidth || height !== innerHeight;
    width = innerWidth;
    height = innerHeight;
    const factor =
      reduced || resized
        ? 1
        : 1 - Math.exp(-Math.min(64, lastFrame ? now - lastFrame : 16) / 130);
    lastFrame = now;
    let moving = false;
    showing.clear();
    selection.begin();
    for (const pointer of pointers.values()) {
      const { el, tag, target, event } = pointer;
      const visible =
        d.body.contains(target.el) &&
        target.el.checkVisibility?.({
          checkOpacity: true,
          checkVisibilityCSS: true,
        }) !== false;
      const box = visible && (target.range ?? target.el).getBoundingClientRect();
      if (!box || !box.width || !box.height) {
        el.hidden = true;
        continue;
      }
      const elapsed = now - pointer.since;
      const working = event.state === "editing";
      if (
        box.bottom >= 0 &&
        box.top <= innerHeight &&
        box.right >= 0 &&
        box.left <= innerWidth
      ) {
        selection.draw(box, event.color, working, elapsed, reduced, dark);
        animate ||= !reduced && (working || elapsed < 650);
      }
      el.hidden = activePeople.has(event.owner);
      if (el.hidden) {
        animate = true;
        continue;
      }
      showing.add(event.owner);
      const x = box.right - 2;
      const y = box.bottom - 3;
      const direction = box.bottom <= 0 ? "↑" : box.top >= innerHeight ? "↓" : "";
      if (resized || (tag.dataset.direction ?? "") !== direction) {
        tag.dataset.direction = direction;
        tag.disabled = !direction;
        if (direction) tag.setAttribute("aria-label", `Jump to ${event.name}’s agent`);
        else tag.removeAttribute("aria-label");
        pointer.width = Math.max(pointer.status.offsetWidth, tag.offsetWidth);
      }
      const tx = Math.max(8, Math.min(innerWidth - pointer.width - 22, x));
      const nearBottom = !direction && y > innerHeight - 90 && box.top > 80;
      let ty = nearBottom ? box.top - 15 : Math.max(8, Math.min(innerHeight - 90, y));
      const placement = [
        tx,
        ty,
        pointer.width,
        innerWidth,
        innerHeight,
        direction,
      ].join("/");
      if (pointer.placement !== placement) {
        pointer.placement = placement;
        const covered =
          !direction &&
          textLines(d, new DOMRect(tx + 14, ty + 19, pointer.width, 51)).length > 0;
        const beside = !nearBottom && covered && tx + 14 > box.right && ty > 65;
        const above = !nearBottom && covered && !beside && box.top > 78;
        pointer.lift = beside ? 23 : above ? ty - box.top + 15 : 0;
        const offset = beside ? "-43px" : above || nearBottom ? "-71px" : "";
        tag.style.translate = pointer.status.style.translate = offset
          ? "0 " + offset
          : "";
        el.toggleAttribute("data-flip", !!offset);
      }
      ty -= pointer.lift;
      pointer.x += (tx - pointer.x) * factor;
      pointer.y += (ty - pointer.y) * factor;
      moving ||= Math.abs(tx - pointer.x) > 0.1 || Math.abs(ty - pointer.y) > 0.1;
      el.style.transform = `translate3d(${pointer.x.toFixed(1)}px,${pointer.y.toFixed(1)}px,0)`;
      el.toggleAttribute("data-visible", true);
    }
    if (animate && !moving) wake = window.setTimeout(refresh, 32);
    return moving;
  }
  return {
    receive,
    tick,
    clear,
    size: () => pointers.size,
    agentFor(owner?: string) {
      if (!owner) return;
      for (const { event } of pointers.values())
        if (event.owner === owner && event.agent) return event.agent;
    },
    showing: (id: string) => showing.has(id),
  };
}
