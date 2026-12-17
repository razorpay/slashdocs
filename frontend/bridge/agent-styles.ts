export const agentCSS = `
.slashdocs-agents {
  position: fixed; inset: 0; z-index: 2147483647; pointer-events: none;
  overflow: hidden; contain: strict;
  --sd-paper: white; --sd-ink: #171717;
  --sd-relief: inset 0 -1px 1px #0000001a;
  --sd-shadow: 0 0 0 1px #0000000f, 0 2px 6px #0000000d, 0 4px 42px #0000000f;
}
.slashdocs-agents[data-dark] {
  --sd-paper: #1b1b1b; --sd-ink: #fff;
  --sd-relief: inset 0 1px 1px #ffffff4d;
  --sd-shadow: 0 0 0 1px #ffffff0f, 0 2px 6px #0003, 0 4px 42px #00000052;
}
.slashdocs-agent {
  position: absolute; left: 0; top: 0; z-index: 1; color: white;
  font: 500 12px/14px Inter, -apple-system, system-ui, "Segoe UI", sans-serif;
  opacity: 0; transition: opacity 250ms cubic-bezier(.22,1,.36,1);
}
.slashdocs-agent[data-visible] { opacity: 1 }
.slashdocs-agent > svg { display: block; filter: drop-shadow(0 1px 2px #00000038) }
.slashdocs-agent[data-flip] > svg { transform: scaleY(-1) }
.slashdocs-agent button, .slashdocs-agent [role=status] {
  position: absolute; left: 14px; display: flex; align-items: center;
  width: max-content; box-sizing: border-box; font: inherit; white-space: nowrap;
}
.slashdocs-agent button {
  top: 19px; padding: 4px 8px 4px 7px; gap: 5px; border: 0;
  border-radius: 4px 10px 10px 10px; color: inherit; background: var(--agent-color);
  max-width: min(260px, 100vw - 32px); appearance: none;
  box-shadow: 0 1px 2px #0000001f, 0 4px 12px #00000014, var(--sd-relief);
}
.slashdocs-agent button svg { flex: none }
.slashdocs-agent button span, .slashdocs-agent [role=status] span {
  min-width: 0; overflow: hidden; text-overflow: ellipsis;
}
.slashdocs-agent button span { opacity: .78 }
.slashdocs-agent button span::before {
  content: ""; display: inline-block; width: 3px; height: 3px;
  margin: 0 7px 3px 0; border-radius: 50%; background: currentColor; opacity: .7;
}
.slashdocs-agent[data-visible] button:enabled { pointer-events: auto; cursor: pointer }
.slashdocs-agent button:enabled::after { content: attr(data-direction); margin-left: 2px }
.slashdocs-agent button:enabled::before { content: ""; position: absolute; inset: -10px 0 }
.slashdocs-agent button:focus-visible { outline-offset: 2px; outline: 2px solid var(--agent-color) }
.slashdocs-agent [role=status] {
  top: 44px; height: 26px; gap: 6px; max-width: min(280px, 100vw - 32px);
  padding: 0 10px 0 6px; border-radius: 60px; background: var(--sd-paper);
  color: var(--sd-ink); box-shadow: var(--sd-shadow); transform-origin: top left;
}
.slashdocs-agent [role=status] svg { flex: none; width: 16px; height: 16px }
.slashdocs-agent [data-state=looking] svg { color: var(--agent-color) }
.slashdocs-agent [data-state=edited] svg { background: #35ba00; border-radius: 50%; color: white }
@media (prefers-reduced-motion: no-preference) {
  .slashdocs-agent [role=status] { animation: sd-agent-enter 250ms cubic-bezier(.22,1,.36,1) both }
  .slashdocs-agent [data-state=editing] span {
    mask: linear-gradient(105deg, #0009 34%, black 50%, #0009 66%) 100% 0 / 260% 100%;
    animation: sd-agent-light 2s linear infinite;
  }
  .slashdocs-agent [data-state=editing] svg { animation: sd-agent-spin 1.1s linear infinite }
  .slashdocs-agent [data-state=edited] svg { animation: sd-agent-enter 250ms cubic-bezier(.22,1,.36,1) both }
}
@keyframes sd-agent-enter { from { opacity: 0; transform: translateY(-3px) scale(.92) } }
@keyframes sd-agent-light { to { mask-position: 0 0 } }
@keyframes sd-agent-spin { to { transform: rotate(360deg) } }
@media (prefers-reduced-motion: reduce) { .slashdocs-agent { transition: none } }
`;
