import { agentBadge, type AgentCursor } from "./agent-cursors.ts";
import { ARROW_PATH } from "./agent-icons.ts";
import type { PointerTracker } from "./cursors.ts";
import { isEditableTarget } from "./dom.ts";

export const MAX_CURSOR_MESSAGE = 100;
const MESSAGE_LINGER = 5000;
type Speaker = { name: string; owner?: string };

export const chatCSS = `
.sd-cursor-label, .sd-chat-bubble {
  color:white; font:500 12px/14px Inter,-apple-system,system-ui,sans-serif;
  width:max-content; box-sizing:border-box; max-width:min(260px,100vw - 28px);
  overflow:hidden; text-overflow:ellipsis; white-space:nowrap;
  padding:4px 8px 4px 7px; border-radius:4px 10px 10px 10px;
  box-shadow:0 1px 2px #0000001f,0 4px 12px #00000014,inset 0 -1px 1px #0000001a;
}
.sd-chat-bubble {
  background:var(--c); font-size:13px; line-height:17px; white-space:pre-wrap;
  overflow-wrap:anywhere; padding:6px 10px 7px; border-radius:4px 14px 14px 14px;
  box-shadow:0 2px 3px #00000014,0 6px 18px #00000014,inset 0 1px 1px #ffffff50;
}
.sd-chat-bubble small {display:flex;align-items:center;gap:4px;font:500 11px/14px Inter,-apple-system,system-ui,sans-serif;opacity:.81;margin-bottom:2px;white-space:nowrap}
.sd-chat-bubble small span {overflow:hidden;text-overflow:ellipsis}
.sd-chat-bubble small i {display:flex;align-items:center;gap:3px;font-style:normal}
.sd-chat-bubble small i::before {content:"•";opacity:.65;margin-right:1px}
#slashdocs-cursor-chat {position:fixed;inset:0;z-index:2147483647;pointer-events:none}
#slashdocs-cursor-chat > svg, #slashdocs-cursor-chat .sd-chat-bubble {position:absolute;left:0;top:0}
#slashdocs-cursor-chat > svg {filter:drop-shadow(0 1px 2px #0004)}
.sd-chat-bubble textarea:not([hidden]) {all:unset;display:block;field-sizing:content;box-sizing:border-box;min-width:112px;max-width:min(240px,100vw - 48px);white-space:pre-wrap;overflow-wrap:anywhere;resize:none;caret-color:white}
.sd-chat-bubble textarea::placeholder{color:#ffffffc9}
.sd-chat-keys:not([hidden]) {
  position:absolute;left:50%;translate:-50% 0;bottom:max(18px,env(safe-area-inset-bottom));
  display:flex;gap:4px;pointer-events:auto;padding:5px 7px;white-space:nowrap;
  background:#141414;box-shadow:0 0 0 1px #ffffff14 inset,0 1px 3px #0002,0 6px 22px #0002;
  border-radius:16px;
}
.sd-chat-keys button {all:unset;display:flex;align-items:center;gap:7px;padding:6px 8px;cursor:pointer;
  color:#a1a1a1;border-radius:10px;font:400 13px/18px Inter,-apple-system,system-ui,sans-serif}
.sd-chat-keys button:focus-visible {outline:2px solid #58aaff}
.sd-chat-keys button:hover {background:#ffffff0f;color:white}
.sd-chat-keys button[aria-pressed=true] {color:#eee}
.sd-chat-keys kbd {display:grid;place-items:center;min-width:24px;height:25px;padding:0 5px;
  box-sizing:border-box;background:#212121;box-shadow:inset 0 0 0 1px #373737,inset 0 -2px #373737;
  border-radius:7px;font:500 12px/1 Inter,-apple-system,system-ui,sans-serif;color:#ddd}
.sd-chat-keys [aria-pressed=true] kbd {background:#122235;box-shadow:inset 0 0 0 1px #245785,inset 0 -2px #245785;color:#53aaff}
@media(max-width:360px){.sd-chat-keys button{padding:6px 4px;gap:4px}.sd-chat-keys:not([hidden]){gap:1px}}
@media print {#slashdocs-cursor-chat{display:none}}
`;

export function chatName(who: HTMLElement, name: string, agent?: AgentCursor["agent"]) {
  if (who.title === name && who.dataset.tool === (agent ?? "")) return;
  who.title = name;
  who.dataset.tool = agent ?? "";
  const user = document.createElement("span");
  user.textContent = name.endsWith(".bot") ? name.split("@")[0] : name;
  who.replaceChildren(user);
  if (agent) {
    const tool = document.createElement("i");
    tool.append(agentBadge(tool, agent));
    who.append(tool);
  }
}

export function createCursorChat(
  d: Document,
  pointer: PointerTracker,
  host: {
    speaker: () => Speaker | undefined;
    chatOwner: (owner?: string) => void;
    agentFor: (owner?: string) => AgentCursor["agent"];
    place: (on: boolean, body?: string) => void;
  },
) {
  document.getElementById("slashdocs-cursor-chat")?.remove();
  const root = document.createElement("div");
  root.id = "slashdocs-cursor-chat";
  root.style.setProperty("--c", "#2176ff");
  root.innerHTML = `<svg width="20" height="20" viewBox="0 0 20 20" aria-hidden="true">
    <path d="${ARROW_PATH}" fill="var(--c)" stroke="white" stroke-width="1.5" stroke-linejoin="round"/>
  </svg>
  <div class="sd-chat-bubble" hidden><small></small><textarea rows="1" maxlength="${MAX_CURSOR_MESSAGE}" placeholder="Say something" aria-label="Cursor chat message"></textarea><span></span></div>
  <div class="sd-chat-keys" role="group" aria-label="Cursor actions" hidden>
    <button type="button" aria-label="Chat" aria-keyshortcuts="/"><kbd aria-hidden="true">/</kbd>Chat</button>
    <button type="button" aria-label="Comment" aria-keyshortcuts="C"><kbd aria-hidden="true">C</kbd>Comment</button>
    <button type="button" aria-label="Close" aria-keyshortcuts="Escape"><kbd aria-hidden="true">esc</kbd>Close</button>
  </div>`;
  const arrow = root.querySelector("svg")!;
  const box = root.querySelector<HTMLElement>(".sd-chat-bubble")!;
  const who = box.querySelector("small")!;
  const input = box.querySelector("textarea")!;
  const sent = box.querySelector("span")!;
  const keys = root.querySelector<HTMLElement>(".sd-chat-keys")!;
  const [chat, comment, cancel] = keys.querySelectorAll("button");
  const style = d.createElement("style");
  style.setAttribute("data-slashdocs-injected", "");
  style.textContent = "html,html *{cursor:none!important}";
  document.body.appendChild(root);
  let linger = 0;
  let placing = false;
  function actions() {
    arrow.style.display = box.hidden ? "none" : "";
    keys.hidden = !host.speaker() || (box.hidden && !placing);
    chat.setAttribute("aria-pressed", String(!box.hidden));
    comment.setAttribute("aria-pressed", String(placing));
  }
  actions();

  function position() {
    if (box.hidden) return;
    const { x, y } = pointer.position() ?? { x: innerWidth / 2, y: innerHeight / 2 };
    arrow.style.transform = `translate(${x - 2}px,${y - 2}px)`;
    const w = box.offsetWidth,
      h = box.offsetHeight;
    const left = x + 14 + w > innerWidth - 8 ? x - 6 - w : x + 14;
    const top = y + 18 + h > innerHeight - 88 ? y - 6 - h : y + 18;
    box.style.transform = `translate(${Math.max(8, left)}px,${Math.max(8, top)}px)`;
  }
  function close() {
    window.clearTimeout(linger);
    box.hidden = true;
    style.remove();
    host.chatOwner();
    input.value = "";
    sent.textContent = "";
    pointer.setMessage("");
    actions();
  }
  function open(fromPanel = false) {
    const own = host.speaker();
    if (!own || (!fromPanel && !pointer.position())) return false;
    if (placing) host.place(false);
    window.clearTimeout(linger);
    if (box.hidden) d.head.appendChild(style);
    if (input.hidden) {
      input.value = "";
      pointer.setMessage("");
    }
    host.chatOwner(own.owner);
    chatName(who, own.name, host.agentFor(own.owner));
    box.hidden = input.hidden = false;
    sent.textContent = "";
    actions();
    position();
    input.focus({ preventScroll: true });
    return true;
  }
  function startComment() {
    if (placing) return;
    const text = input.value.trim();
    close();
    host.place(true, text || undefined);
    d.defaultView?.focus();
  }
  function escape() {
    if (keys.hidden) return false;
    if (placing) host.place(false);
    close();
    d.defaultView?.focus();
    return true;
  }
  function submit() {
    const text = input.value.trim();
    if (!text) return escape();
    sent.textContent = text;
    input.hidden = true;
    pointer.setMessage(text);
    position();
    d.defaultView?.focus();
    linger = window.setTimeout(close, MESSAGE_LINGER);
  }
  keys.addEventListener("pointerdown", (e) => e.preventDefault());
  chat.onclick = () => open(true);
  comment.onclick = startComment;
  cancel.onclick = escape;
  root.addEventListener("keydown", (e) => {
    e.stopPropagation();
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Escape") {
      e.preventDefault();
      escape();
    } else if (e.key === "Enter" && e.target === input) {
      e.preventDefault();
      submit();
    }
  });
  root.addEventListener("focusout", (e) => {
    if (!box.hidden && !input.hidden && !root.contains(e.relatedTarget as Node | null))
      close();
  });
  d.defaultView?.addEventListener("keydown", (e) => {
    if (
      e.key !== "/" ||
      e.metaKey ||
      e.ctrlKey ||
      e.altKey ||
      e.defaultPrevented ||
      e.isComposing ||
      isEditableTarget(d, e.target)
    )
      return;
    if (open(placing)) e.preventDefault();
  });
  d.addEventListener("pointermove", position, { capture: true, passive: true });
  d.addEventListener(
    "pointerdown",
    () => {
      if (!box.hidden) close();
    },
    true,
  );
  d.defaultView?.addEventListener("resize", position);
  input.addEventListener("input", () => {
    if (/[\r\n]/.test(input.value)) input.value = input.value.replace(/[\r\n]+/g, " ");
    pointer.setMessage(input.value);
    position();
  });
  return {
    open,
    close,
    escape,
    promote() {
      if (box.hidden || !input.hidden) return false;
      startComment();
      return true;
    },
    placingChanged(on: boolean, move?: string) {
      placing = on && !move;
      if (on && !box.hidden) close();
      actions();
    },
  };
}
