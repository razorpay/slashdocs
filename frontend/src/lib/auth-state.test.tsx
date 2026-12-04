import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "@/api";
import { useAccountSync, useSignOut } from "./auth-state";
import { readFieldDraft, saveFieldDraft } from "./field-drafts";
import { clearOneTimeKeys, keepOneTimeKey, useOneTimeKeys } from "./one-time-keys";
import { readTextDrafts, writeTextDraft } from "./text-drafts";

// Another tab of the app, on the same channel.
const otherTab = new BroadcastChannel("slashdocs.account");

afterEach(() => {
  cleanup();
  clearOneTimeKeys();
  localStorage.clear();
  vi.restoreAllMocks();
});

function renderTab() {
  vi.spyOn(api, "me").mockResolvedValue({
    principal: { type: "user", id: "admin" },
  } as Awaited<ReturnType<typeof api.me>>);
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={["/app/settings/bots"]}>{children}</MemoryRouter>
    </QueryClientProvider>
  );
  return renderHook(
    () => {
      useAccountSync();
      return {
        keys: useOneTimeKeys(),
        path: useLocation().pathname,
        signOut: useSignOut(),
      };
    },
    { wrapper },
  );
}

// Text that did not save.
const draft = { version: "ver_1", copy: "Words" };

// Renders a tab, and waits until it listens to the other tabs: it starts to
// once it knows its account, in the same render that removes the text that
// other accounts did not save.
async function renderSignedInTab() {
  writeTextDraft("someone", "doc_0", "load_0", draft);
  const tab = renderTab();
  await waitFor(() => expect(readTextDrafts("someone", "doc_0")).toEqual({}));
  return tab;
}

it("tells the other tabs the account that it shows", async () => {
  const heard = vi.fn();
  otherTab.addEventListener("message", ({ data }) => heard(data));
  renderTab();
  await waitFor(() => expect(heard).toHaveBeenCalledWith("admin"));
});

it.each([
  ["a sign-out", null],
  ["a sign-in as someone else", "reviewer"],
])("ends its session after %s in another tab", async (_, account) => {
  const { result } = await renderSignedInTab();
  await act(() =>
    keepOneTimeKey(Promise.resolve("sd_admin"), (token) => ({ bot: "a@b.bot", token })),
  );
  saveFieldDraft("bot-name", "admin words");

  otherTab.postMessage(account);
  await waitFor(() => expect(result.current.keys).toEqual([]));
  expect(result.current.path).toBe("/");
  expect(readFieldDraft("bot-name")).toBeUndefined();
});

it("tells the other tabs of a sign-out", async () => {
  vi.spyOn(api, "logout").mockResolvedValue(undefined as never);
  const heard = vi.fn();
  otherTab.addEventListener("message", ({ data }) => heard(data));
  const { result } = renderTab();
  await act(() => result.current.signOut.mutateAsync());
  await waitFor(() => expect(heard).toHaveBeenCalledWith(null));
});

// Text that did not save, of this account and of the account before.
const keepDrafts = () => {
  writeTextDraft("admin", "doc_1", "load_1", draft);
  writeTextDraft("reviewer", "doc_1", "load_2", draft);
};

it("removes the text that other accounts did not save, and keeps its own", async () => {
  keepDrafts();
  renderTab();
  await waitFor(() => expect(readTextDrafts("reviewer", "doc_1")).toEqual({}));
  expect(readTextDrafts("admin", "doc_1")).toHaveProperty("load_1");
});

it("keeps the text that did not save when another tab tells of a sign-out, for the next sign-in", async () => {
  const { result } = await renderSignedInTab();
  keepDrafts();

  otherTab.postMessage(null);
  await waitFor(() => expect(result.current.path).toBe("/"));
  expect(readTextDrafts("admin", "doc_1")).toHaveProperty("load_1");
});

it("forgets all text that did not save on a sign-out", async () => {
  vi.spyOn(api, "logout").mockResolvedValue(undefined as never);
  const { result } = renderTab();
  keepDrafts();
  await act(() => result.current.signOut.mutateAsync());
  expect(readTextDrafts("admin", "doc_1")).toEqual({});
  expect(readTextDrafts("reviewer", "doc_1")).toEqual({});
});
