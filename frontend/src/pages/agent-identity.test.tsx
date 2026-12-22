import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Comment, DocumentKVEvent, Principal } from "@/api";
import { TooltipProvider } from "@/components/ui/tooltip";
import {
  actorLabel,
  actorViaLabel,
  agentTooltip,
  isAgent,
  sameActor,
  shortActorLabel,
} from "@/lib/principals";
import { withThread } from "./comment-events";
import { DocProvider, type DocContextValue } from "./doc-context";
import { AgentBadge, Message } from "./doc-comment-parts";
import { CommentComposer, CommentThread } from "./doc-comments";
import { ConnectAgentDialog } from "./doc-connect-agent";
import { ReactionTooltip } from "./doc-comment-reactions";
import { UpdateBanner } from "./doc-update-banner";
import type { LiveAgent } from "./use-document-stream";

afterEach(cleanup);

const humanAnurag: Principal = {
  type: "user",
  id: "usr_anurag",
  name: "Anurag Rao",
  email: "anurag@example.com",
};

const mcpAgentAnurag: Principal = {
  type: "user",
  id: "usr_anurag",
  name: "Anurag Rao",
  email: "anurag@example.com",
  agent: true,
  via: "mcp",
};

const cliAgentNamed: Principal = {
  type: "user",
  id: "usr_anurag",
  name: "Anurag Rao",
  agent: true,
  via: "cli",
  agent_name: "Claude Code",
};

const serviceBot: Principal = {
  type: "service_account", // nosemgrep: detected-google-gcm-service-account - slashdocs-native principal type, not a Google credential.
  id: "sa_1",
  name: "Review Bot",
  agent: true,
  via: "service_account",
};

describe("agent identity helpers", () => {
  it("separates human and agent actors sharing the same user id", () => {
    expect(isAgent(humanAnurag)).toBe(false);
    expect(isAgent(mcpAgentAnurag)).toBe(true);
    expect(isAgent(cliAgentNamed)).toBe(true);
    expect(isAgent(serviceBot)).toBe(true);

    expect(sameActor(humanAnurag, humanAnurag)).toBe(true);
    expect(sameActor(humanAnurag, mcpAgentAnurag)).toBe(false);
    expect(sameActor(mcpAgentAnurag, cliAgentNamed)).toBe(true);

    expect(actorViaLabel(humanAnurag)).toBeUndefined();
    expect(actorViaLabel(mcpAgentAnurag)).toBe("MCP");
    expect(actorViaLabel(cliAgentNamed)).toBe("CLI");
    expect(actorViaLabel(serviceBot)).toBe("Service account");

    expect(actorLabel(humanAnurag)).toBe("Anurag Rao");
    expect(actorLabel(mcpAgentAnurag)).toBe("Anurag Rao’s agent");
    expect(actorLabel(cliAgentNamed)).toBe("Claude Code (Anurag Rao’s agent)");
    expect(actorLabel(serviceBot)).toBe("Review Bot");

    expect(shortActorLabel(mcpAgentAnurag, humanAnurag)).toBe("Your agent");
    expect(shortActorLabel(cliAgentNamed, humanAnurag)).toBe("Claude Code");
    expect(shortActorLabel(mcpAgentAnurag)).toBe("Anurag’s agent");

    expect(agentTooltip(mcpAgentAnurag)).toBe("Anurag Rao’s agent · via MCP");
    expect(agentTooltip(cliAgentNamed)).toBe(
      "Claude Code (Anurag Rao’s agent) · via CLI",
    );
  });
});

describe("comment-events unread and reaction actor separation", () => {
  it("marks own agent replies unread and keeps own agent reactions separate", () => {
    const existing: Comment = {
      id: "cmt_1",
      body: "Clarify latency",
      status: "open",
      author: humanAnurag,
      created_on_version_id: "ver_1",
      unread: false,
      replies: [],
    };
    const updated: Comment = {
      ...existing,
      reactions: [
        { emoji: "eyes", count: 1, reacted: false, reactors: [mcpAgentAnurag] },
      ],
      replies: [
        {
          id: "cmt_2",
          body: "Updated the latency table.",
          status: "open",
          author: mcpAgentAnurag,
          created_on_version_id: "ver_1",
          parent_comment_id: "cmt_1",
        },
      ],
    };
    const ev: DocumentKVEvent = {
      document_id: "doc_1",
      revision: 2,
      changes: [],
      kind: "comments",
      data: { id: "cmt_1", thread: updated },
    };

    const next = withThread([existing], ev, humanAnurag);
    expect(next).toBeDefined();
    expect(next![0].unread).toBe(true);
    expect(next![0].reactions?.[0].reacted).toBe(false);
  });
});

function renderInDoc(
  ui: React.ReactNode,
  agents: LiveAgent[] = [],
  openConnectAgent = vi.fn(),
) {
  const ctx = {
    docId: "doc_1",
    version: "ver_1",
    comments: [],
    commentsLoading: false,
    commentsError: false,
    agents,
    openConnectAgent,
    notifications: false,
    principal: humanAnurag,
    drafts: [],
    startDraft: vi.fn(),
    saveDraft: vi.fn(),
    moveDraft: vi.fn(),
    discardDraft: vi.fn(),
    setActiveComment: vi.fn(),
    jumpToComment: vi.fn(),
    resolveThread: vi.fn(),
    readThread: vi.fn(),
    unanchoredComments: new Set<string>(),
    setUnanchoredComments: vi.fn(),
    movedPins: new Set<string>(),
    setMovedPins: vi.fn(),
    commentPositions: new Map(),
    setCommentPositions: vi.fn(),
    documentHeight: 800,
    setDocumentHeight: vi.fn(),
    registerDocumentPrinter: vi.fn(),
    printDocument: vi.fn(),
    registerDocumentScroller: vi.fn(),
    scrollDocumentTo: vi.fn(),
    handleDocCommentClick: vi.fn(),
    handleRenderedDocumentClick: vi.fn(),
    placingPin: false,
    setPlacingPin: vi.fn(),
    subscribeDocumentKV: () => () => {},
    reportViewport: vi.fn(),
    moveCursor: vi.fn(),
    holdCursor: vi.fn(),
    subscribeCursors: () => () => {},
    canEdit: true,
    editing: false,
    setEditing: vi.fn(),
    registerLiveText: vi.fn(),
    saveState: "idle",
    setSaveState: vi.fn(),
    retrySave: vi.fn(),
    frameReady: true,
    setFrameReady: vi.fn(),
    frameShows: vi.fn(),
    showCurrent: vi.fn(),
    frameLoad: 0,
    reloadFrame: vi.fn(),
    onPage: { current: true },
    liveLoads: { all: new Set() },
    live: true,
    html: true,
    typists: [],
    madeBy: () => undefined,
    holdUpdate: vi.fn(),
    showUpdate: vi.fn(),
    anchorOf: vi.fn().mockResolvedValue(undefined),
  } as unknown as DocContextValue;

  return render(
    <MemoryRouter>
      <QueryClientProvider client={new QueryClient()}>
        <DocProvider value={ctx}>
          <TooltipProvider>{ui}</TooltipProvider>
        </DocProvider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

describe("agent UI indicators", () => {
  it("renders AgentBadge on agent comments and omits it on human comments", () => {
    const agentComment: Comment = {
      id: "cmt_a",
      body: "Applied the requested change.",
      status: "open",
      author: mcpAgentAnurag,
      created_on_version_id: "ver_1",
    };
    const humanComment: Comment = {
      id: "cmt_h",
      body: "Please tighten this section.",
      status: "open",
      author: humanAnurag,
      created_on_version_id: "ver_1",
    };

    const { rerender } = renderInDoc(<Message c={agentComment} docId="doc_1" thread />);
    expect(screen.getByTitle("Anurag Rao’s agent · via MCP")).toBeInTheDocument();

    rerender(
      <MemoryRouter>
        <QueryClientProvider client={new QueryClient()}>
          <DocProvider
            value={
              {
                docId: "doc_1",
                principal: humanAnurag,
                canEdit: true,
                setPlacingPin: vi.fn(),
              } as unknown as DocContextValue
            }
          >
            <TooltipProvider>
              <Message c={humanComment} docId="doc_1" thread />
            </TooltipProvider>
          </DocProvider>
        </QueryClientProvider>
      </MemoryRouter>,
    );
    expect(screen.queryByText("Agent")).not.toBeInTheDocument();
  });

  it("shows working status ONLY on the matching thread id and shows accurate composer status", () => {
    const liveAgent: LiveAgent = {
      session: "agent_1",
      principal: mcpAgentAnurag,
      status: "working",
      threadId: "cmt_1",
      seenAt: Date.now(),
    };
    renderInDoc(
      <>
        <CommentComposer
          draft={{
            id: "draft_1",
            version: "ver_1",
            quote: "latency",
            body: "",
            mentions: [],
            updatedAt: Date.now(),
          }}
        />
        <CommentThread
          c={{
            id: "cmt_1",
            body: "Add p99 numbers",
            status: "open",
            author: humanAnurag,
            created_on_version_id: "ver_1",
          }}
          onClose={vi.fn()}
        />
        <CommentThread
          c={{
            id: "cmt_2",
            body: "Unrelated open thread",
            status: "open",
            author: humanAnurag,
            created_on_version_id: "ver_1",
          }}
          onClose={vi.fn()}
        />
      </>,
      [liveAgent],
    );

    expect(
      screen.getByText(/Your agent is working · new comments queue next/),
    ).toBeInTheDocument();
    const banners = screen.getAllByText("is addressing this…");
    expect(banners).toHaveLength(1);
  });

  it("attributes own-agent document updates to the agent, not You", () => {
    renderInDoc(<UpdateBanner update={{ authors: [mcpAgentAnurag] }} />);
    expect(screen.getByText("Your agent updated this document.")).toBeInTheDocument();
    expect(screen.queryByText("You updated this document.")).not.toBeInTheDocument();
  });

  it("offers Connect an agent when writing an agent request with no agent watching", async () => {
    const user = userEvent.setup();
    const openConnect = vi.fn();
    renderInDoc(
      <CommentComposer
        draft={{
          id: "draft_req",
          version: "ver_1",
          quote: "old text",
          body: "Please change “old text” to: new text",
          mentions: [],
          updatedAt: Date.now(),
        }}
      />,
      [],
      openConnect,
    );
    expect(screen.getByText("No agent is watching right now.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Connect an agent" }));
    expect(openConnect).toHaveBeenCalledTimes(1);
  });

  it("renders ConnectAgentDialog with doc-specific CLI and MCP commands", () => {
    render(
      <ConnectAgentDialog
        open
        onOpenChange={vi.fn()}
        docId="doc_42"
        agents={[]}
        principal={humanAnurag}
      />,
    );
    expect(screen.getByText("Connect an agent to this document")).toBeInTheDocument();
    expect(screen.getByText("slashdocs docs watch doc_42")).toBeInTheDocument();
    expect(screen.getByText(/watch_comments/)).toBeInTheDocument();
  });

  it("lists both human and agent reactors with the same user id cleanly", () => {
    render(<ReactionTooltip reactors={[humanAnurag, mcpAgentAnurag]} />);
    const rows = within(screen.getByRole("list", { name: "Reacted by" })).getAllByRole(
      "listitem",
    );
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent(/^Anurag Rao$/);
    expect(rows[1]).toHaveTextContent(/^Anurag Rao’s agent$/);
  });

  it("uses agent_name on AgentBadge when provided", () => {
    render(<AgentBadge who={cliAgentNamed} />);
    const badge = screen.getByTitle("Claude Code (Anurag Rao’s agent) · via CLI");
    expect(badge).toHaveTextContent("Claude Code");
  });

  it("formats mixed human and own-agent UpdateBanner naturally regardless of author order", () => {
    const { rerender } = renderInDoc(
      <UpdateBanner update={{ authors: [humanAnurag, mcpAgentAnurag] }} />,
    );
    expect(
      screen.getByText("You and your agent updated this document."),
    ).toBeInTheDocument();

    rerender(
      <MemoryRouter>
        <QueryClientProvider client={new QueryClient()}>
          <DocProvider
            value={
              {
                docId: "doc_1",
                principal: humanAnurag,
                showUpdate: vi.fn(),
              } as unknown as DocContextValue
            }
          >
            <TooltipProvider>
              <UpdateBanner update={{ authors: [mcpAgentAnurag, humanAnurag] }} />
            </TooltipProvider>
          </DocProvider>
        </QueryClientProvider>
      </MemoryRouter>,
    );
    expect(
      screen.getByText("You and your agent updated this document."),
    ).toBeInTheDocument();

    const bobNamedAgent: Principal = {
      type: "user",
      id: "usr_bob",
      name: "Bob Smith",
      agent: true,
      via: "mcp",
      agent_name: "Claude Code",
    };
    expect(shortActorLabel(bobNamedAgent, humanAnurag)).toBe("Claude Code (Bob’s)");
  });

  it("shows accurate plural and partial working grammar in CommentComposer", () => {
    const a1: LiveAgent = {
      session: "agent_1",
      principal: mcpAgentAnurag,
      status: "working",
      threadId: "cmt_1",
      seenAt: Date.now(),
    };
    const a2: LiveAgent = {
      session: "agent_2",
      principal: cliAgentNamed,
      status: "watching",
      seenAt: Date.now(),
    };
    renderInDoc(
      <CommentComposer
        draft={{
          id: "draft_2",
          version: "ver_1",
          quote: "budget",
          body: "",
          mentions: [],
          updatedAt: Date.now(),
        }}
      />,
      [a1, a2],
    );
    expect(
      screen.getByText(/1 of 2 agents working · new comments queue next/),
    ).toBeInTheDocument();
  });

  it("reflects live working status in ConnectAgentDialog", () => {
    const workingAgent: LiveAgent = {
      session: "agent_1",
      principal: mcpAgentAnurag,
      status: "working",
      threadId: "cmt_1",
      seenAt: Date.now(),
    };
    render(
      <ConnectAgentDialog
        open
        onOpenChange={vi.fn()}
        docId="doc_42"
        agents={[workingAgent]}
        principal={humanAnurag}
      />,
    );
    expect(
      screen.getByText("Your agent is connected and addressing a comment."),
    ).toBeInTheDocument();
  });
});
