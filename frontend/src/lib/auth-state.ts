import { useEffect } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate } from "react-router-dom";
import { api } from "@/api";

type Me = Awaited<ReturnType<typeof api.me>>;
import { clearCommentDrafts } from "./comment-drafts";
import { clearFieldDrafts } from "./field-drafts";
import { useMe } from "./hooks";
import { queryKeys } from "./queryKeys";
import { clearOneTimeKeys, setKeyAccount } from "./one-time-keys";
import { clearTextDrafts, keepTextDraftsOf } from "./text-drafts";

// Sign-out once only set this flag and kept the session cookie.
const LEGACY_SIGNED_OUT_KEY = "slashdocs.frontend_signed_out";

// The sign-in page, which returns the reader to a page after sign-in. An
// intent, such as "pin", asks that page to start it once the reader is back.
export function signInPath(
  { pathname, search }: { pathname: string; search: string },
  intent?: string,
) {
  const back = new URLSearchParams(search);
  if (intent) back.set("intent", intent);
  const query = back.toString();
  return `/login?next=${encodeURIComponent(query ? `${pathname}?${query}` : pathname)}`;
}

// The sign-in page, which returns the reader to this page after sign-in.
export function useSignInPath() {
  return signInPath(useLocation());
}

// The tabs of the app tell each other the account that they show: an id,
// or null after a sign-out.
const accounts =
  typeof BroadcastChannel === "undefined"
    ? undefined
    : new BroadcastChannel("slashdocs.account");

// forgetDrafts forgets the unsent comments and fields, and the keys that show
// once. They must not outlive the session on a shared browser. Text that did
// not save stays in storage for its principal only (see keepTextDraftsOf),
// so that it goes after the next sign-in of that principal.
function forgetDrafts() {
  clearCommentDrafts();
  clearFieldDrafts();
  clearOneTimeKeys();
}

// useEndSession forgets everything of the session in this tab: its drafts
// and the cache. Then the tab goes to the path `to`.
function useEndSession() {
  const qc = useQueryClient();
  const nav = useNavigate();
  return (to: string) => {
    forgetDrafts();
    qc.clear();
    nav(to, { replace: true });
  };
}

// Ends the browser session, here and in every other tab. A sign-out also
// forgets the text that did not save.
export function useSignOut() {
  const endSession = useEndSession();
  return useMutation({
    mutationFn: api.logout,
    onSuccess: () => {
      accounts?.postMessage(null);
      clearTextDrafts();
      endSession("/");
    },
  });
}

// useAccountSync keeps a tab on the account of the browser. The tab tells
// the others its account, and removes the text that other accounts did not
// save. When another tab tells of a sign-out or another account, this tab
// ends its session, so that no key, draft or page of the account before
// shows to the next one. Then the tab asks for sign-in, and after it comes
// back to its page.
export function useAccountSync() {
  const me = useMe();
  const endSession = useEndSession();
  const signInPath = useSignInPath();
  const account = me.unauth ? null : me.data?.principal.id;
  useEffect(() => {
    if (account === undefined) return;
    setKeyAccount(account);
    if (account) keepTextDraftsOf(account);
    accounts?.postMessage(account);
  }, [account]);
  useEffect(() => {
    if (account === undefined || !accounts) return;
    const onMessage = ({ data }: MessageEvent) =>
      data !== account && endSession(signInPath);
    accounts.addEventListener("message", onMessage);
    return () => accounts.removeEventListener("message", onMessage);
  });
}

// useSignInFromOtherTab asks for the reader again when another tab signs in,
// so that a tab at sign-in goes back to its page. A tab whose session ended
// still holds the cache and the drafts of its account. When another account
// signs in, the tab forgets them and loads again, as a sign-in in this tab
// does.
export function useSignInFromOtherTab() {
  const qc = useQueryClient();
  useEffect(() => {
    if (!accounts) return;
    const onMessage = ({ data }: MessageEvent) => {
      if (!data) return;
      const shown = qc.getQueryData<Me>(queryKeys.me())?.principal.id;
      if (!shown || shown === data) {
        void qc.invalidateQueries({ queryKey: queryKeys.me() });
      } else {
        forgetDrafts();
        location.reload();
      }
    };
    accounts.addEventListener("message", onMessage);
    return () => accounts.removeEventListener("message", onMessage);
  }, [qc]);
}

// Ends the session of a user who signed out with the legacy flag, so the
// upgrade does not sign them back in.
export async function finishLegacySignOut() {
  try {
    if (localStorage.getItem(LEGACY_SIGNED_OUT_KEY) !== "true") return;
    await api.logout();
    localStorage.removeItem(LEGACY_SIGNED_OUT_KEY);
  } catch {
    // Storage is blocked or the server is down. The next start tries again.
  }
}
