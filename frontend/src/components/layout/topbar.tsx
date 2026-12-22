import type { ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import {
  Bot,
  Check,
  Inbox,
  LogOut,
  Monitor,
  Moon,
  Rocket,
  RotateCw,
  Sun,
  Terminal,
  User as UserIcon,
} from "lucide-react";
import { Logo } from "./logo";
import { onboardingActive, onboardingProgress, useOnboarding } from "@/lib/onboarding";
import {
  Dropdown,
  DropdownContent,
  DropdownItem,
  DropdownLabel,
  DropdownSeparator,
  DropdownTrigger,
} from "@/components/ui/dropdown";
import { Button } from "@/components/ui/button";
import { Avatar } from "@/components/ui/misc";
import { useSignOut } from "@/lib/auth-state";
import { RelativeTime } from "@/components/ui/relative-time";
import { useAccessRequests, useInbox, useMe } from "@/lib/hooks";
import { useTheme } from "@/lib/theme";
import { principalColor, shortActorLabel } from "@/lib/principals";
import { PersonAvatar } from "@/pages/doc-comment-parts";
import { queryKeys } from "@/lib/queryKeys";
import type { Principal } from "@/api";
import { cn } from "@/lib/cn";

// The app bar sits on the page, as the landing header does, so the
// RazorSense wash runs behind it. The negative margin starts the page under it.
// The children are the actions on the right.
export function TopBar({
  home = "/app/documents",
  children,
}: {
  home?: string;
  children?: ReactNode;
}) {
  return (
    <header className="relative z-30 -mb-14 flex h-14 items-center justify-between px-4 md:px-6">
      <Link to={home} aria-label="slashdocs home">
        <Logo className="h-[18px] w-auto" />
      </Link>
      <div className="flex items-center gap-2">{children}</div>
    </header>
  );
}

// Setup progress, while setup is open. It takes the RazorSense ring, as the
// one thing on the bar that asks for attention.
export function GetStarted() {
  const { state } = useOnboarding();
  if (!onboardingActive(state)) return null;
  const { done, total } = onboardingProgress(state);
  return (
    <Link
      to="/app/start"
      aria-label={`Get started: ${done} of ${total} complete`}
      className="razorsense-ring inline-flex h-8 items-center gap-2 rounded-full bg-[var(--color-surface)] px-3 text-sm font-medium"
    >
      <Rocket className="h-3.5 w-3.5 text-[var(--color-accent)]" />
      <span className="max-sm:hidden">Get started</span>
      <span className="font-mono text-xs text-[var(--color-fg-muted)]">
        {done}/{total}
      </span>
    </Link>
  );
}

// InboxRow is one thing that waits on the reader, by the person (or agent) it is from.
function InboxRow({
  from,
  title,
  detail,
  onSelect,
}: {
  from: Principal;
  title: ReactNode;
  detail: ReactNode;
  onSelect: () => void;
}) {
  return (
    <DropdownItem onSelect={onSelect}>
      <PersonAvatar
        who={from}
        size={24}
        ringClassName="ring-[var(--color-surface)] group-data-[highlighted]:ring-[var(--color-highlight)]"
      />
      <span className="min-w-0 flex-1">
        <span className="block truncate">{title}</span>
        <span className="block truncate text-xs text-[var(--color-fg-muted)]">
          {detail}
        </span>
      </span>
    </DropdownItem>
  );
}

// The inbox: what waits on the reader. Documents to approve, open threads
// with a message that they did not read, and the requests for access on every
// document that they share. Each one opens its place. With nothing, nothing
// shows. A list that did not load shows a quiet mark and Retry, not an empty
// list.
export function InboxMenu() {
  const nav = useNavigate();
  // Subscribe reactively to cached viewer identity without triggering an extra fetch.
  const self = useQuery<{ principal?: Principal }>({
    queryKey: queryKeys.me(),
    enabled: false,
  }).data?.principal;
  const inbox = useInbox();
  const requests = useAccessRequests();
  const queries = [inbox, requests];
  const items = inbox.data?.items ?? [];
  const approvals = items.filter((i) => i.kind === "approval");
  const threads = items.filter((i) => i.kind === "thread");
  const asks = requests.data?.items ?? [];
  const count = items.length + asks.length;
  // A failed list stays failed while Retry runs, so the menu stays open.
  const failed = queries.some((q) => !q.data && q.errorUpdatedAt > 0);
  if (!count && !failed) return null;
  const label = failed
    ? "Inbox did not load"
    : `Inbox, ${count} ${count === 1 ? "item" : "items"}`;
  return (
    <Dropdown>
      <DropdownTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className="relative min-h-10 min-w-10 rounded-full"
          tooltip="Inbox"
          aria-label={label}
        >
          <Inbox className="h-4 w-4" />
          <span
            data-state="open"
            className={cn(
              "pop absolute right-1 top-1 min-w-4 rounded-full px-1 text-[10px] font-medium leading-4 tabular-nums text-white",
              failed ? "bg-[var(--color-fg-muted)]" : "bg-[var(--color-accent)]",
            )}
          >
            {failed ? "!" : count}
          </span>
        </Button>
      </DropdownTrigger>
      <DropdownContent className="max-h-[70vh] w-80 overflow-y-auto">
        {failed ? (
          <>
            <p className="px-2 py-1 text-xs text-[var(--color-fg-muted)]">
              Could not load the inbox.
            </p>
            <DropdownItem
              disabled={queries.some((q) => q.isFetching)}
              // The menu stays open, so the list shows when it loads.
              onSelect={(e) => {
                e.preventDefault();
                queries.forEach((q) => q.refetch());
              }}
            >
              <RotateCw className="h-4 w-4" />
              {queries.some((q) => q.isFetching) ? "Retrying…" : "Retry"}
            </DropdownItem>
          </>
        ) : null}
        {approvals.length ? <DropdownLabel>Approve</DropdownLabel> : null}
        {approvals.map((a) => (
          <InboxRow
            key={a.document_id}
            from={a.from}
            title={a.document_title}
            detail={
              <RelativeTime
                iso={a.at}
                prefix={`${shortActorLabel(a.from, self)} asked`}
              />
            }
            onSelect={() => nav(`/app/d/${a.document_id}?approvals=1`)}
          />
        ))}
        {threads.length ? <DropdownLabel>Comments</DropdownLabel> : null}
        {threads.map((t) => (
          <InboxRow
            key={t.comment_id}
            from={t.from}
            title={
              <>
                <span className="font-medium">{shortActorLabel(t.from, self)}</span> on{" "}
                {t.document_title}
              </>
            }
            detail={t.body}
            onSelect={() => nav(`/app/d/${t.document_id}?comment=${t.comment_id}`)}
          />
        ))}
        {asks.length ? <DropdownLabel>Requests for access</DropdownLabel> : null}
        {asks.map((r) => (
          <InboxRow
            key={`${r.document_id}:${r.requester.type}:${r.requester.id}`}
            from={r.requester}
            title={
              <>
                <span className="font-medium">
                  {shortActorLabel(r.requester, self)}
                </span>{" "}
                asks for {r.document_title}
              </>
            }
            detail={<RelativeTime iso={r.requested_at} prefix="Asked" />}
            onSelect={() => nav(`/app/d/${r.document_id}?share=1`)}
          />
        ))}
      </DropdownContent>
    </Dropdown>
  );
}

export function AccountMenu({ user }: { user: Principal }) {
  // The profile user has no principal type, so the color comes from the
  // principal, as on pins and comments.
  const principal = useMe().data?.principal;
  return (
    <Dropdown>
      <DropdownTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className="min-h-10 min-w-10 rounded-full transition-transform duration-150 ease-out active:scale-[0.96]"
          aria-label="Account menu"
        >
          <Avatar
            src={user.picture_url}
            name={user.name || user.email || user.id}
            color={principal && principalColor(principal)}
          />
        </Button>
      </DropdownTrigger>
      <DropdownContent>
        <AccountItems user={user} />
      </DropdownContent>
    </Dropdown>
  );
}

// AccountItems are the items of the account menu, which a menu with no room
// for the account's own button holds too, as the document bar on a phone.
export function AccountItems({ user }: { user: Principal }) {
  const nav = useNavigate();
  const signOut = useSignOut();
  const { theme, setTheme } = useTheme();
  return (
    <>
      <div className="px-2 py-2">
        <div className="text-sm font-medium">{user.name || "Signed in"}</div>
        <div className="text-xs text-[var(--color-fg-muted)]">
          {user.email || user.id}
        </div>
      </div>
      <DropdownSeparator />
      <DropdownItem onSelect={() => nav("/app/start")}>
        <Rocket className="h-4 w-4" /> Setup guide
      </DropdownItem>
      <DropdownItem onSelect={() => nav("/app/settings/profile")}>
        <UserIcon className="h-4 w-4" /> Profile
      </DropdownItem>
      <DropdownItem onSelect={() => nav("/app/settings/developers")}>
        <Terminal className="h-4 w-4" /> Developers
      </DropdownItem>
      <DropdownItem onSelect={() => nav("/app/settings/service-accounts")}>
        <Bot className="h-4 w-4" /> Bots
      </DropdownItem>
      <DropdownSeparator />
      <DropdownLabel>Theme</DropdownLabel>
      {(
        [
          { value: "light", label: "Light", icon: Sun },
          { value: "dark", label: "Dark", icon: Moon },
          { value: "system", label: "System", icon: Monitor },
        ] as const
      ).map(({ value, label, icon: Icon }) => (
        <DropdownItem
          key={value}
          onSelect={(e) => {
            e.preventDefault();
            setTheme(value);
          }}
        >
          <Icon className="h-4 w-4" /> {label}
          {theme === value && <Check className="ml-auto h-4 w-4" />}
        </DropdownItem>
      ))}
      <DropdownSeparator />
      <DropdownItem disabled={signOut.isPending} onSelect={() => signOut.mutate()}>
        <LogOut className="h-4 w-4" /> Sign out
      </DropdownItem>
    </>
  );
}
