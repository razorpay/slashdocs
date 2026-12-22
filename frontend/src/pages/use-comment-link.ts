import { useEffect, useRef } from "react";
import { useLocation, useNavigationType, useSearchParams } from "react-router-dom";
import type { UseQueryResult } from "@tanstack/react-query";
import { toast } from "sonner";
import type { Comment } from "@/api";

// useCommentLink opens the thread that a ?comment= link names, by its root or
// one of its replies, once per navigation. In-place replace navigations that
// keep ?comment= (such as fullscreen or version switches) do not reopen a
// thread the reader closed. A link to a thread that is not there says so, but
// only after fresh comments: cached ones can be older than the linked comment,
// as when a notification links to a new reply.
export function useCommentLink(
  docId: string,
  comments: UseQueryResult<{ items: Comment[] }>,
  open: (id: string) => void,
) {
  const { key: navKey } = useLocation();
  const navType = useNavigationType();
  const [searchParams] = useSearchParams();
  const linked = searchParams.get("comment");
  const handled = useRef({ target: "", navKey: "" });
  const { data, isFetching } = comments;
  useEffect(() => {
    if (!linked) {
      handled.current = { target: "", navKey: "" };
      return;
    }
    const target = `${docId}:${linked}`;
    if (!data?.items) return;
    if (handled.current.target === target) {
      if (handled.current.navKey === navKey) return;
      if (navType === "REPLACE") {
        handled.current.navKey = navKey;
        return;
      }
    }
    const root = data.items.find(
      (c) => c.id === linked || c.replies?.some((r) => r.id === linked),
    );
    if (!root && isFetching) return;
    handled.current = { target, navKey };
    if (root) open(root.id);
    else toast("That comment was deleted or is no longer available.");
  }, [navKey, navType, docId, linked, data, isFetching, open]);
}
