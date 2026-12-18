import type { AgentCursor } from "./agent-cursors.ts";
import { blockOf } from "./dom.ts";

const ACTIVE_MS = 30_000;
const EDITED_MS = 5_000;
const MAX_AGENTS = 32;

export function createAgentActivity(
  draw: (cursor: AgentCursor, target?: Element) => void,
) {
  const active = new Map<string, { cursor: AgentCursor; timer: number }>();
  let shown: number | undefined;
  let version = "";
  let change: { seq: number; target: Element } | undefined;

  function remove(session: string) {
    const entry = active.get(session);
    if (!entry) return;
    clearTimeout(entry.timer);
    active.delete(session);
    draw({ ...entry.cursor, state: "done" });
  }

  function show(cursor: AgentCursor) {
    if (cursor.seq !== shown || cursor.version_id !== version) return;
    if (cursor.state !== "edited") draw(cursor);
    else if (change?.seq === shown) draw(cursor, change.target);
  }

  function receive(cursor: AgentCursor) {
    const { session, seq, state } = cursor;
    if (shown === undefined || seq < shown) return;
    const prior = active.get(session);
    if (prior && prior.cursor.seq > seq) return;
    if (state === "done") return remove(session);
    if (prior && prior.cursor.seq !== seq) remove(session);
    else if (prior) clearTimeout(prior.timer);
    if (!prior && active.size >= MAX_AGENTS) return;
    const timer = window.setTimeout(
      () => remove(session),
      state === "edited" ? EDITED_MS : ACTIVE_MS,
    );
    active.set(session, { cursor, timer });
    show(cursor);
  }

  function revision(seq: number | undefined, id: string) {
    if (shown === seq && version === id) return;
    shown = seq;
    version = id;
    if (change?.seq !== seq) change = undefined;
    for (const [session, { cursor }] of active) {
      if (seq === undefined || cursor.seq < seq) remove(session);
      else show(cursor);
    }
  }

  function patched(ranges: Range[]) {
    change = undefined;
    if (shown === undefined || !ranges.length) return;
    const target = blockOf(ranges[0].commonAncestorContainer);
    if (
      target &&
      target !== target.ownerDocument.body &&
      ranges.every((r) => blockOf(r.commonAncestorContainer) === target)
    )
      change = { seq: shown + 1, target };
  }

  function clear() {
    for (const session of active.keys()) remove(session);
    change = undefined;
  }

  return { receive, revision, patched, clear };
}
