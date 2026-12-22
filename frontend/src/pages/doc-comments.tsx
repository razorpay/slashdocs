import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { AnimatePresence, motion, useReducedMotion } from "framer-motion";
import {
  Bot,
  ChevronDown,
  ChevronUp,
  CloudOff,
  MapPin,
  MessageSquareText,
  X,
} from "lucide-react";
import { api, type Comment, type Principal } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  EmptyState,
  RetryButton,
  Skeleton,
  type RetryQuery,
} from "@/components/ui/misc";
import { RelativeTime } from "@/components/ui/relative-time";
import { NotificationToggle } from "@/components/notification-toggle";
import { cn } from "@/lib/cn";
import { errorMessage } from "@/lib/errors";
import {
  isAgent,
  principalLabel,
  samePrincipal,
  shortActorLabel,
} from "@/lib/principals";
import { queryKeys } from "@/lib/queryKeys";
import { anchorLabel, canMovePin } from "@/lib/comment-pins";
import { inDocumentOrder, nextThread } from "@/lib/comment-order";
import { agentRequestBody, isAgentRequest } from "@/lib/agent-request";
import {
  changed,
  copyWords,
  forgetWords,
  saveReplyDraft,
  sentBack,
  setEdit,
  textsOf,
  unsentText,
  useDraftText,
  useEdits,
  useReplyDrafts,
  type CommentDraft,
} from "@/lib/comment-drafts";
import { emptyMentionDraft, type MentionDraft } from "@/lib/comment-mentions";
import { COMMENT_FILTERS, COMMENT_STATUS, matchesCommentFilter } from "@/lib/constants";
import { rowOut } from "@/lib/motion";
import { useSelf } from "@/lib/hooks";
import { useDoc } from "./doc-context";
import {
  AgentBadge,
  AgentRequestBadge,
  ComposeField,
  LostWords,
  Message,
  MoreMenu,
  PersonAvatar,
  ReplyRow,
  Replies,
  ResolveButton,
  SendingMessage,
} from "./doc-comment-parts";
import { CommentBody } from "./doc-comment-text";
import { READ_DELAY_MS } from "./use-comment-reads";

const QUOTE_PREVIEW = 160;
// How long a reply that a link names stays tinted.
const LINKED_TINT_MS = 2000;

function Quote({ text }: { text: string }) {
  if (!text) return null;
  return (
    <blockquote className="mt-1 rounded-r-md border-l-2 border-[var(--color-accent)] bg-[var(--color-surface-muted)] py-1.5 pl-2 pr-2 text-xs leading-relaxed break-words text-[var(--color-fg-muted)]">
      {text.length > QUOTE_PREVIEW ? text.slice(0, QUOTE_PREVIEW) + "…" : text}
    </blockquote>
  );
}

// A small header action, which grows to a 40px target on a touch screen.
const HEADER_ACTION = "h-7 w-7 touch:h-10 touch:w-10";

// PlacementBadge tells that a thread is not where it was made, in the version
// on screen: its text or element is not found, or its pin's element is gone
// and the pin shows at its spot in the page.
function PlacementBadge({
  lost,
  moved,
  className,
}: {
  lost: boolean;
  moved: boolean;
  className?: string;
}) {
  if (moved)
    return (
      <Badge variant="muted" className={className}>
        Moved: its element is gone
      </Badge>
    );
  return lost ? (
    <Badge variant="warning" className={className}>
      Not found in this version
    </Badge>
  ) : null;
}

function CloseButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      onClick={onClick}
      aria-label={label}
      className={cn("-my-1 shrink-0 text-[var(--color-fg-muted)]", HEADER_ACTION)}
    >
      <X className="h-4 w-4" />
    </Button>
  );
}

// CommentComposer writes a new thread: who writes it, what it is on, and the
// same field and send button as a reply. onPosted gets the new thread, just
// before it opens in place of the composer.
export function CommentComposer({
  draft,
  onPosted,
}: {
  draft: CommentDraft;
  onPosted?: (id: string) => void;
}) {
  const {
    docId,
    version,
    agents = [],
    openConnectAgent,
    setActiveComment,
    unanchoredComments,
    saveDraft,
    discardDraft,
    principal,
    anchorOf,
  } = useDoc();
  const q = useQueryClient();
  const [text, edit, conflict] = useDraftText(draft, (next) =>
    saveDraft(draft.id, next),
  );

  const create = useMutation({
    // The comment goes on the text that its highlight holds now, in the
    // version on screen: the highlight moves with the text that other people
    // type while the reader writes. A draft with no highlight keeps the
    // place that the reader chose.
    mutationFn: async (sent: MentionDraft) => {
      const now = await anchorOf(draft.id).catch(() => undefined);
      return api.createComment(
        docId,
        now ? version : draft.version,
        sent.body,
        now?.anchor.quote ?? draft.quote,
        now?.anchor ?? draft.anchor,
        sent.mentions,
        now?.seq,
      );
    },
    // It shows as sending until the new thread loads. Then the words typed
    // since (edit gives back the text now) wait as a reply to the thread,
    // which opens where the draft was, unless the reader closed it.
    onSuccess: async (created) => {
      await q.invalidateQueries({ queryKey: queryKeys.comments(docId) });
      saveReplyDraft(
        docId,
        created.id,
        edit((now) => now),
      );
      onPosted?.(created.id);
      setActiveComment((active) => (active === draft.id ? created.id : active));
      discardDraft(draft.id);
    },
    // The words go back in the field, and the toast sends them again.
    onError: (e, sent) => {
      edit((now) => sentBack(sent, now));
      toast.error(errorMessage(e, "Could not add comment"), {
        id: draft.id,
        action: { label: "Retry", onClick: () => post(sent) },
      });
    },
  });
  // The words leave the field at once, and show above it as sending. A new
  // send makes the Retry of an earlier one go, so it cannot post twice.
  const post = (sent = text) => {
    toast.dismiss(draft.id);
    edit((now) => unsentText(now, sent));
    create.mutate(sent);
  };

  // Only this button deletes what was typed. Esc and a click outside close
  // the popover and keep the draft, and an empty one goes as it closes.
  const discard = () => discardDraft(draft.id);

  const self = useSelf(principal);
  return (
    <div className="px-3 pb-3 pt-3">
      <div className="flex min-h-6 items-center gap-2">
        {self ? <PersonAvatar who={self} /> : null}
        <span className="min-w-0 flex-1 truncate text-xs font-semibold">
          {self ? principalLabel(self) : "New comment"}
        </span>
        <CloseButton label="Discard comment" onClick={discard} />
      </div>
      <div className="ml-7">
        {unanchoredComments.has(draft.id) && (
          <Badge variant="warning" className="mt-1">
            Not found in this version
          </Badge>
        )}
        <Quote
          text={anchorLabel({ selected_text: draft.quote, anchor: draft.anchor })}
        />
        {create.isPending ? (
          <div className="mt-2">
            <SendingMessage text={create.variables} />
          </div>
        ) : null}
        {agents.length > 0 ? (
          (() => {
            const workingCount = agents.filter((a) => a.status === "working").length;
            const working = workingCount > 0;
            const name =
              agents.length === 1
                ? shortActorLabel(agents[0].principal, principal)
                : `${agents.length} agents`;
            const statusText = working
              ? agents.length === 1
                ? `${name} is working · new comments queue next`
                : workingCount === agents.length
                  ? `${agents.length} agents are working · new comments queue next`
                  : `${workingCount} of ${agents.length} agents working · new comments queue next`
              : `${name} ${agents.length === 1 ? "is" : "are"} watching · comments go straight to ${agents.length === 1 ? "it" : "them"}`;
            return (
              <p className="mt-1.5 flex items-start gap-1.5 text-[11px] leading-snug text-[var(--color-fg-muted)]">
                <span
                  aria-hidden="true"
                  className={cn(
                    "mt-[5px] inline-block size-1.5 shrink-0 rounded-full",
                    working ? "bg-[var(--color-accent)]" : "bg-emerald-500",
                  )}
                />
                <span>{statusText}</span>
              </p>
            );
          })()
        ) : isAgentRequest(text.body) ? (
          <p className="mt-1.5 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px] text-[var(--color-fg-muted)]">
            <span>No agent is watching right now.</span>
            {openConnectAgent ? (
              <button
                type="button"
                onClick={openConnectAgent}
                className="relative font-medium text-[var(--color-accent-text)] underline-offset-2 hover:underline after:absolute after:-inset-x-2 after:-inset-y-3"
              >
                Connect an agent
              </button>
            ) : null}
          </p>
        ) : null}
      </div>
      <div className="pt-2">
        <ComposeField
          value={text}
          onChange={edit}
          onSubmit={post}
          pending={create.isPending}
          placeholder="Add a comment…"
          sendLabel="Post comment"
          autoFocus
          conflict={conflict}
          // Words that the app put in an agent request did not come back.
          restored={!!draft.body.trim() && draft.body !== agentRequestBody(draft.quote)}
          onDiscard={discard}
        />
      </div>
    </div>
  );
}

// CommentThread is a whole thread, for its popover: the first comment with
// the thread's actions, the replies set in under it, and the reply field.
export function CommentThread({
  c,
  onClose,
  focusReply,
}: {
  c: Comment;
  onClose: () => void;
  // The reader posted the thread just now, and goes on in its reply field.
  focusReply?: boolean;
}) {
  const {
    docId,
    comments = [],
    agents = [],
    commentPositions,
    signIn,
    unanchoredComments,
    movedPins,
    canEdit,
    principal,
    setPlacingPin,
    readThread,
    jumpToComment,
  } = useDoc();
  const workingAgent =
    c.status === COMMENT_STATUS.open
      ? agents.find((a) => a.status === "working" && a.threadId === c.id)
      : undefined;
  const reducedMotion = useReducedMotion();
  const order =
    c.status === COMMENT_STATUS.open && typeof jumpToComment === "function"
      ? inDocumentOrder(
          comments.filter((item) => item.status === COMMENT_STATUS.open),
          commentPositions ?? new Map(),
        )
      : [];
  const position = order.findIndex((item) => item.id === c.id);
  const step = (delta: 1 | -1) => {
    const next = nextThread(order, c.id, delta);
    if (next) jumpToComment(next);
  };
  const ref = useRef<HTMLElement>(null);
  useEffect(() => {
    const timer = window.setTimeout(() => readThread(c.id), READ_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [c.id, readThread]);
  const [params] = useSearchParams();
  const linked = params.get("comment");
  // A link to a reply shows that reply, tinted for a while.
  useLayoutEffect(() => {
    const target = Array.from(
      ref.current?.querySelectorAll<HTMLElement>("[data-comment-id]") ?? [],
    ).find((el) => el.dataset.commentId === linked);
    target?.scrollIntoView({ block: "nearest" });
    if (!target || linked === c.id) return;
    target.toggleAttribute("data-linked", true);
    const timer = window.setTimeout(
      () => target.removeAttribute("data-linked"),
      LINKED_TINT_MS,
    );
    return () => {
      window.clearTimeout(timer);
      target.removeAttribute("data-linked");
    };
  }, [linked, c.id]);
  return (
    <article ref={ref} data-comment-id={c.id} className="px-3 py-3">
      {order.length > 1 && position >= 0 ? (
        <div className="-mx-3 -mt-3 mb-2.5 flex items-center justify-between border-b border-[var(--color-border)] px-3 py-1.5 text-xs text-[var(--color-fg-muted)]">
          <span className="tabular-nums">
            {position + 1} of {order.length}
          </span>
          <span className="flex items-center gap-2">
            <Button
              type="button"
              variant="ghost"
              size="icon"
              onClick={() => step(-1)}
              aria-label="Previous comment"
              tooltip="Previous comment (Shift+N)"
              className="relative h-6 w-6 text-[var(--color-fg-muted)] after:absolute after:-inset-y-1.5 after:inset-x-0 touch:h-9 touch:w-9"
            >
              <ChevronUp className="h-3.5 w-3.5" />
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              onClick={() => step(1)}
              aria-label="Next comment"
              tooltip="Next comment (N)"
              className="relative h-6 w-6 text-[var(--color-fg-muted)] after:absolute after:-inset-y-1.5 after:inset-x-0 touch:h-9 touch:w-9"
            >
              <ChevronDown className="h-3.5 w-3.5" />
            </Button>
          </span>
        </div>
      ) : null}
      <div className="mb-2 flex items-center gap-2 empty:hidden">
        <PlacementBadge
          lost={unanchoredComments.has(c.id)}
          moved={movedPins.has(c.id)}
        />
        {movedPins.has(c.id) && canMovePin(c, canEdit, principal) ? (
          <Button
            variant="link"
            className="h-auto p-0 text-xs"
            onClick={() => setPlacingPin(c.id)}
          >
            Move pin
          </Button>
        ) : null}
      </div>
      <Message
        c={c}
        docId={docId}
        thread
        actions={
          <>
            {!signIn ? (
              <ResolveButton c={c} docId={docId} className={HEADER_ACTION} />
            ) : null}
            <MoreMenu c={c} docId={docId} thread className={HEADER_ACTION} />
            <CloseButton label="Close comment" onClick={onClose} />
          </>
        }
      />
      <Replies c={c} docId={docId} />
      <AnimatePresence initial={false}>
        {workingAgent ? (
          <motion.div
            key={workingAgent.session}
            role="status"
            aria-live="polite"
            initial={reducedMotion ? false : { opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={reducedMotion ? { opacity: 0 } : { opacity: 0, y: -2 }}
            transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
            className="ml-7 mt-2.5 flex items-center gap-1.5 rounded-sm border border-[var(--color-border)] bg-[var(--color-surface-muted)] px-2.5 py-1.5 text-xs text-[var(--color-fg-muted)]"
          >
            <span className="relative flex size-2 shrink-0" aria-hidden="true">
              <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--color-accent)] opacity-50 motion-reduce:hidden" />
              <span className="relative inline-flex size-2 rounded-full bg-[var(--color-accent)]" />
            </span>
            <Bot
              className="h-3.5 w-3.5 shrink-0 text-[var(--color-accent-text)]"
              aria-hidden="true"
            />
            <span className="min-w-0 truncate font-medium text-[var(--color-fg)]">
              {shortActorLabel(workingAgent.principal, principal)}
            </span>
            <span className="shrink-0">is addressing this…</span>
          </motion.div>
        ) : null}
      </AnimatePresence>
      {/* The reply field sits at the replies' level: what you type there
          becomes one of them. It stays in view while a long thread scrolls. */}
      {!signIn ? (
        <div className="sticky bottom-0 -mx-3 -mb-3 mt-1 bg-[var(--color-surface)] pb-3 pl-10 pr-3 pt-2">
          <ReplyRow
            c={c}
            docId={docId}
            className="border-0 p-0"
            autoFocus={focusReply}
          />
        </div>
      ) : null}
    </article>
  );
}

// DeletedThread is a thread that someone deleted while the reader wrote in
// it. It keeps their words to copy, until they discard them. Close and Esc
// only close it: the words stay in the Drafts of the comments list.
export function DeletedThread({
  id,
  texts,
  onClose,
}: {
  id: string;
  texts: MentionDraft[];
  onClose: () => void;
}) {
  const { docId } = useDoc();
  return (
    <div className="px-3 pb-3 pt-3">
      <div className="flex min-h-6 items-center gap-2">
        <span className="min-w-0 flex-1 truncate text-xs font-semibold">
          Thread deleted
        </span>
        <CloseButton label="Close" onClick={onClose} />
      </div>
      <LostWords
        what="This thread was deleted."
        texts={texts}
        onDiscard={() => {
          forgetWords(docId, { id });
          onClose();
        }}
      />
    </div>
  );
}

// The unsent words of one place, in the Drafts of the comments list: a new
// comment, a reply, or an edit. `open` is the draft or thread that holds
// them, and `gone` tells when someone deleted it.
type Unsent = {
  key: string;
  open: string;
  label: string;
  gone?: string;
  quote: string;
  texts: MentionDraft[];
  updatedAt: number;
  discard: () => void;
};

// useUnsent gives every unsent word of the document, so that each stays in
// reach after its view closed, also when its thread is gone. A thread counts
// as gone only once the comments load.
function useUnsent(): Unsent[] {
  const { docId, comments, commentsLoading, commentsError, drafts, discardDraft } =
    useDoc();
  const replies = useReplyDrafts(docId);
  const edits = useEdits(docId);
  const threads = new Map(comments.map((c) => [c.id, c]));
  const place = (thread: string, message = thread) => {
    const c = threads.get(thread);
    const kept = message === thread || c?.replies?.some((r) => r.id === message);
    const gone =
      commentsLoading || commentsError
        ? undefined
        : !c
          ? "Thread deleted"
          : !kept
            ? "Reply deleted"
            : undefined;
    return { open: thread, gone, quote: c ? anchorLabel(c) : "" };
  };
  return [
    ...drafts
      .filter((d) => textsOf(d).some((t) => t.body.trim()))
      .map((d) => ({
        key: d.id,
        open: d.id,
        label: "Draft",
        quote: anchorLabel({ selected_text: d.quote, anchor: d.anchor }),
        texts: textsOf(d),
        updatedAt: d.updatedAt,
        discard: () => discardDraft(d.id),
      })),
    ...Object.entries(replies).map(([thread, reply]) => ({
      key: `reply:${thread}`,
      label: "Draft reply",
      ...place(thread),
      texts: textsOf(reply),
      updatedAt: reply.updatedAt,
      discard: () => saveReplyDraft(docId, thread, emptyMentionDraft()),
    })),
    ...Object.entries(edits)
      .filter(([, edit]) => changed(edit))
      .map(([id, edit]) => ({
        key: `edit:${id}`,
        label: "Unsent edit",
        ...place(edit.thread, id),
        texts: textsOf(edit),
        updatedAt: edit.updatedAt,
        discard: () => setEdit(docId, id),
      })),
  ];
}

const LIST_FILTERS = [...COMMENT_FILTERS, "for you"] as const;
const LIST_ROW =
  "w-full rounded-sm px-2 py-2 text-left transition-colors hover:bg-[var(--color-surface-muted)] focus-visible:-outline-offset-2 aria-[current]:bg-[var(--color-accent-muted)]";
const countLabel = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;
export type ListFilter = (typeof LIST_FILTERS)[number];

// mentions tells whether a thread mentions the reader, in its first comment
// or a reply.
function mentions(c: Comment, self?: Principal): boolean {
  return [c, ...(c.replies ?? [])].some((m) =>
    m.mentions?.some((mention) => samePrincipal(mention.principal, self)),
  );
}

// CommentsList is the comment history: every thread, open or resolved, also
// those whose text or element is gone. Picking one opens it in place.
export function CommentsList({
  showsLatest,
  filter: controlledFilter,
  onFilterChange,
  onPick,
  onPlacePin,
  retry,
  onClose,
}: {
  // The version on screen is the latest one, which the server places the
  // comments of the list on.
  showsLatest: boolean;
  filter?: ListFilter;
  onFilterChange?: (filter: ListFilter) => void;
  onPick: (id: string) => void;
  onPlacePin: () => void;
  // The comments query, to load again when it failed.
  retry: RetryQuery;
  onClose: () => void;
}) {
  const {
    docId,
    comments,
    commentsLoading,
    commentsError,
    agents = [],
    notifications,
    principal,
    signIn,
    unanchoredComments,
    movedPins,
    activeComment,
    commentPositions,
    leaving,
    frameReady,
  } = useDoc();
  const self = useSelf(principal);
  const row = rowOut(useReducedMotion());
  const [localFilter, setLocalFilter] = useState<ListFilter>("all");
  const rawFilter = controlledFilter ?? localFilter;
  const filter: ListFilter = signIn && rawFilter === "for you" ? "all" : rawFilter;
  const setFilter = onFilterChange ?? setLocalFilter;
  // The open thread is marked in the list, and scrolls into view.
  const activeRow = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    activeRow.current?.scrollIntoView({ block: "nearest" });
  }, [activeComment, filter]);
  // The document shows open threads (and the active thread), so the bridge
  // knows which of those it could not place — even when the document renders
  // its content via client-side scripts that the static server parser skips.
  // The server decides the rest (resolved, inactive threads) on the latest
  // version only.
  const serverDecides = (c: Comment) =>
    showsLatest && c.status === COMMENT_STATUS.resolved && c.id !== activeComment;
  const lost = (c: Comment) =>
    unanchoredComments.has(c.id) ||
    (serverDecides(c) && c.current_placement?.status === "orphaned");
  const moved = (c: Comment) =>
    movedPins.has(c.id) ||
    (showsLatest &&
      (!frameReady ||
        (c.status === COMMENT_STATUS.resolved && c.id !== activeComment)) &&
      c.current_placement?.status === "moved");
  // In the order of the document, as the reader reads it.
  const items = inDocumentOrder(
    comments.filter((c) =>
      filter === "for you"
        ? mentions(c, principal)
        : // A thread that the reader resolves leaves the open ones at once.
          matchesCommentFilter(
            c.id === leaving ? COMMENT_STATUS.resolved : c.status,
            filter,
          ),
    ),
    commentPositions,
  );
  // Drafts are the reader's own words in open threads, not yet sent.
  const all = useUnsent();
  const unsent = filter === "all" || filter === COMMENT_STATUS.open ? all : [];
  const drafted = unsent.length ? countLabel(unsent.length, "draft") : "";
  return (
    <div className="flex max-h-full min-h-0 flex-col">
      <div className="shrink-0 border-b border-[var(--color-border)] px-4 pt-3">
        <div className="flex items-center gap-2">
          <h2 className="text-sm font-semibold">Comments</h2>
          {!commentsLoading && !commentsError && (
            <span
              className="text-xs text-[var(--color-fg-muted)] tabular-nums"
              aria-label={[`${items.length} comment threads (${filter})`, drafted]
                .filter(Boolean)
                .join(", ")}
            >
              {items.length}
              {drafted && ` · ${drafted}`}
            </span>
          )}
          <span className="ml-auto flex items-center gap-1">
            {notifications && <NotificationToggle documentId={docId} />}
            {signIn ? (
              <Button type="button" variant="outline" size="sm" onClick={onPlacePin}>
                Sign in to comment
              </Button>
            ) : (
              <Button
                type="button"
                variant="ghost"
                size="icon"
                onClick={onPlacePin}
                aria-label="Comment on a spot"
                tooltip="Comment on a spot (C)"
                className="h-8 w-8 text-[var(--color-fg-muted)]"
              >
                <MapPin className="h-4 w-4" />
              </Button>
            )}
            <CloseButton label="Close comments" onClick={onClose} />
          </span>
        </div>
        <div
          role="group"
          aria-label="Filter comments"
          className="mt-1 flex gap-4 text-xs"
        >
          {(signIn ? COMMENT_FILTERS : LIST_FILTERS).map((f) => (
            <button
              key={f}
              type="button"
              aria-pressed={filter === f}
              onClick={() => setFilter(f)}
              className={cn(
                "min-h-10 min-w-10 border-b-2 px-1 capitalize transition-colors",
                filter === f
                  ? "border-[var(--color-accent)] font-medium text-[var(--color-accent)]"
                  : "border-transparent text-[var(--color-fg-muted)] hover:text-[var(--color-fg)]",
              )}
            >
              {f}
            </button>
          ))}
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
        {unsent.length ? (
          <ul aria-label="Drafts" className="mb-1 space-y-1">
            {unsent.map((d) => (
              <li key={d.key} className="relative">
                <button
                  ref={d.open === activeComment ? activeRow : undefined}
                  type="button"
                  onClick={() => onPick(d.open)}
                  aria-current={d.open === activeComment ? "true" : undefined}
                  className={LIST_ROW}
                >
                  <span className="flex items-center gap-2 pr-36">
                    {self ? <PersonAvatar who={self} /> : null}
                    <span className="shrink-0 text-xs font-semibold text-[var(--color-accent)]">
                      {d.label}
                    </span>
                    <span className="min-w-0 truncate text-[11px] text-[var(--color-fg-muted)]">
                      <RelativeTime iso={new Date(d.updatedAt).toISOString()} />
                    </span>
                  </span>
                  <span className="ml-7 block">
                    <Quote text={d.quote} />
                    {d.texts.map((t, i) => (
                      <span key={i} className="mt-1 block">
                        <CommentBody text={t.body} mentions={t.mentions} preview />
                      </span>
                    ))}
                    {d.gone || d.texts.length > 1 ? (
                      <Badge variant={d.gone ? "warning" : "muted"} className="mt-1">
                        {d.gone ?? "Two versions, from two tabs"}
                      </Badge>
                    ) : null}
                  </span>
                </button>
                <span className="absolute right-1 top-1 flex">
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => copyWords(d.texts)}
                    className="h-7 px-2 text-xs text-[var(--color-fg-muted)]"
                  >
                    Copy my text
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={d.discard}
                    className="h-7 px-2 text-xs text-[var(--color-fg-muted)]"
                  >
                    Discard
                  </Button>
                </span>
              </li>
            ))}
          </ul>
        ) : null}
        {commentsLoading ? (
          <div className="space-y-2 p-2">
            <Skeleton className="h-16 w-full rounded-md" />
            <Skeleton className="h-16 w-full rounded-md" />
          </div>
        ) : commentsError ? (
          <EmptyState
            icon={<CloudOff className="h-5 w-5" />}
            title="Could not load comments"
            description="Check your connection, then try again."
            action={<RetryButton query={retry} variant="outline" size="sm" />}
          />
        ) : items.length === 0 ? (
          unsent.length ? null : (
            <CommentsEmptyState filter={filter} signedOut={!!signIn} />
          )
        ) : (
          // A new filter shows its rows at once: only a row that leaves them,
          // as a thread that the reader resolves, goes out.
          <ul key={filter} className="space-y-1">
            <AnimatePresence initial={false} mode="popLayout">
              {items.map((c) => (
                <motion.li key={c.id} layout="position" {...row}>
                  <button
                    ref={c.id === activeComment ? activeRow : undefined}
                    type="button"
                    onClick={() => onPick(c.id)}
                    aria-current={c.id === activeComment ? "true" : undefined}
                    className={LIST_ROW}
                  >
                    <span className="flex items-start gap-1.5">
                      <span className="mt-0.5 shrink-0">
                        <PersonAvatar who={c.author} />
                      </span>
                      <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5 gap-y-0.5 pt-0.5">
                        <span className="min-w-0 truncate text-xs font-semibold">
                          {principalLabel(c.author)}
                        </span>
                        <AgentBadge who={c.author} className="max-w-20" />
                        {c.created_at ? (
                          <span className="shrink-0 text-[11px] text-[var(--color-fg-muted)]">
                            <RelativeTime iso={c.created_at} />
                          </span>
                        ) : null}
                      </span>
                      <span className="ml-auto flex shrink-0 items-center gap-1.5 self-start pt-0.5 empty:hidden">
                        {c.status === COMMENT_STATUS.open &&
                        agents.some(
                          (a) => a.status === "working" && a.threadId === c.id,
                        ) ? (
                          <span className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--color-accent-text)]">
                            <span
                              aria-hidden="true"
                              className="size-1.5 rounded-full bg-[var(--color-accent)] animate-pulse motion-reduce:animate-none"
                            />
                            Addressing
                          </span>
                        ) : null}
                        {c.status === COMMENT_STATUS.resolved ? (
                          <span className="text-[11px] font-medium text-emerald-600 dark:text-emerald-400">
                            Resolved
                          </span>
                        ) : null}
                        {c.unread ? (
                          <span
                            role="img"
                            aria-label="Unread"
                            className="size-2 rounded-full bg-[var(--color-accent)]"
                          />
                        ) : null}
                      </span>
                    </span>
                    <span className="ml-7 block">
                      <span className="mt-1 flex flex-wrap items-center gap-1.5 empty:hidden">
                        <AgentRequestBadge c={c} self={principal} />
                      </span>
                      <Quote text={anchorLabel(c)} />
                      <span className="mt-1 block">
                        <CommentBody text={c.body} mentions={c.mentions} preview />
                      </span>
                      <PlacementBadge
                        lost={lost(c)}
                        moved={moved(c)}
                        className="mt-1"
                      />
                      {c.replies?.length ? (
                        <span className="mt-0.5 flex items-center gap-1.5 text-xs tabular-nums text-[var(--color-fg-muted)]">
                          <span>
                            {c.replies.length}{" "}
                            {c.replies.length === 1 ? "reply" : "replies"}
                          </span>
                          {isAgent(c.replies.at(-1)?.author) ? (
                            <span className="inline-flex items-center gap-0.5 text-[var(--color-fg-muted)]">
                              · Agent replied
                            </span>
                          ) : null}
                        </span>
                      ) : null}
                    </span>
                  </button>
                </motion.li>
              ))}
            </AnimatePresence>
          </ul>
        )}
      </div>
    </div>
  );
}

function CommentsEmptyState({
  filter,
  signedOut,
}: {
  filter: ListFilter;
  signedOut: boolean;
}) {
  const titles: Record<ListFilter, string> = {
    all: "No comments yet",
    open: "No open comments",
    resolved: "No resolved comments yet",
    "for you": "No comments mention you",
  };
  return (
    <EmptyState
      icon={<MessageSquareText className="h-5 w-5" />}
      title={titles[filter]}
      description={
        filter === COMMENT_STATUS.resolved
          ? "Resolved conversations will appear here."
          : signedOut
            ? "Sign in to start a thread."
            : "Select text, or press C and click a spot, to start a thread."
      }
    />
  );
}
