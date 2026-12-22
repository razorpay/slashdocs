import { Bot, CheckCircle2, Terminal, Waypoints } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { CodeBlock } from "@/components/ui/misc";
import { BrandMark, type Brand } from "@/components/brand-mark";
import { publicURL } from "@/lib/config";
import { mcpApps } from "@/lib/mcp-apps";
import { cn } from "@/lib/cn";
import { shortActorLabel } from "@/lib/principals";
import type { Principal } from "@/api";
import type { LiveAgent } from "./use-document-stream";

const MARK_COLOR: Partial<Record<Brand, string>> = {
  claude: "text-[#D97757]",
  "claude-code": "text-[#D97757]",
  vscode: "text-[#007ACC]",
};

// ConnectAgentDialog shows live push commands and 1-click MCP setup links for
// connecting a CLI or MCP agent to watch and address comments on this document.
export function ConnectAgentDialog({
  open,
  onOpenChange,
  docId,
  agents = [],
  principal,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  docId: string;
  agents?: LiveAgent[];
  principal?: Principal;
}) {
  const origin = publicURL() || "https://slashdocs.local";
  const mcpUrl = `${origin}/mcp`;
  const cliWatchCmd = `slashdocs docs watch ${docId}`;
  const cliExecCmd = `slashdocs docs watch ${docId} --exec 'claude -p "Address the slashdocs comments in $SLASHDOCS_BATCH_FILE"'`;
  const mcpPrompt = `Watch document ${docId} on slashdocs using watch_comments (or events/stream on document.comment.created) and address each comment as I leave it.`;

  const workingCount = agents.filter((a) => a.status === "working").length;
  const statusLine =
    agents.length === 1
      ? agents[0].status === "working"
        ? `${shortActorLabel(agents[0].principal, principal)} is connected and addressing a comment.`
        : `${shortActorLabel(agents[0].principal, principal)} is connected and watching this document.`
      : workingCount > 0
        ? `${agents.length} agents are connected (${workingCount} working).`
        : `${agents.length} agents are connected and watching this document.`;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent anchor="top" className="max-w-xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Bot
              className="size-4 text-[var(--color-accent-text)]"
              aria-hidden="true"
            />
            Connect an agent to this document
          </DialogTitle>
          <DialogDescription>
            Comments you leave are delivered live to your agent as soon as you post
            them, and its replies appear under its own agent identity.
          </DialogDescription>
        </DialogHeader>

        {agents.length > 0 ? (
          <div
            role="status"
            className="mb-4 flex items-center gap-2 rounded-sm border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-800 dark:text-emerald-300"
          >
            <CheckCircle2 className="size-4 shrink-0" aria-hidden="true" />
            <span>{statusLine}</span>
          </div>
        ) : null}

        <div className="space-y-4 text-sm">
          <section className="space-y-2.5">
            <h3 className="flex items-center gap-1.5 text-xs font-semibold text-[var(--color-fg)]">
              <Waypoints
                className="size-3.5 text-[var(--color-accent-text)]"
                aria-hidden="true"
              />
              Via MCP
            </h3>
            <div className="flex flex-wrap gap-1.5">
              {mcpApps(mcpUrl).map((app) => (
                <Button key={app.id} asChild variant="secondary" size="sm">
                  <a
                    href={app.href}
                    {...(app.href.startsWith("https:") && {
                      target: "_blank",
                      rel: "noreferrer",
                    })}
                  >
                    <BrandMark
                      brand={app.id}
                      className={cn("h-3.5 w-3.5 shrink-0", MARK_COLOR[app.id])}
                    />
                    {app.label}
                  </a>
                </Button>
              ))}
            </div>
            <p className="text-xs text-[var(--color-fg-muted)]">
              Or add this remote MCP server URL manually:
            </p>
            <CodeBlock copy="always">{mcpUrl}</CodeBlock>
            <p className="text-xs text-[var(--color-fg-muted)]">
              Then ask your agent to watch this document:
            </p>
            <CodeBlock copy="always" wrap>
              {mcpPrompt}
            </CodeBlock>
          </section>

          <section className="space-y-2.5 border-t border-[var(--color-border)] pt-4">
            <div className="flex items-center justify-between gap-2">
              <h3 className="flex items-center gap-1.5 text-xs font-semibold text-[var(--color-fg)]">
                <Terminal
                  className="size-3.5 text-[var(--color-accent-text)]"
                  aria-hidden="true"
                />
                Via CLI
              </h3>
              <a
                href="/app/start"
                target="_blank"
                rel="noopener noreferrer"
                className="relative text-xs font-medium text-[var(--color-accent-text)] underline-offset-2 hover:underline after:absolute after:-inset-x-2 after:-inset-y-3"
              >
                Install CLI →<span className="sr-only"> (opens in new tab)</span>
              </a>
            </div>
            <div className="space-y-1">
              <p className="text-xs text-[var(--color-fg-muted)]">
                Stream new comments live in your terminal:
              </p>
              <CodeBlock copy="always">{cliWatchCmd}</CodeBlock>
            </div>
            <div className="space-y-1">
              <p className="text-xs text-[var(--color-fg-muted)]">
                Or run an agent command automatically whenever comments arrive:
              </p>
              <CodeBlock copy="always">{cliExecCmd}</CodeBlock>
            </div>
          </section>
        </div>
      </DialogContent>
    </Dialog>
  );
}
