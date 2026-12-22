import { Page, PageHeader, SettingsNav } from "@/components/layout/page";
import { beat } from "@/lib/enter";
import { productName } from "@/lib/brand";
import { useTitle } from "@/lib/use-title";
import { ArrowRight, Bot, Cable, ExternalLink, KeyRound, Rocket } from "lucide-react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { CodeBlock } from "@/components/ui/misc";
import { publicURL } from "@/lib/config";
import { McpConnect } from "@/components/mcp-connect";

export function DevelopersPage() {
  useTitle("Developers");
  const url = publicURL();
  return (
    <Page lane="focus">
      <SettingsNav />
      <PageHeader
        title="Developers"
        description="Connect an agent over MCP, use the CLI from a terminal, or build directly against the API."
      />

      <div className="enter space-y-4" style={beat(2)}>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Cable className="h-4 w-4" /> Connect an MCP client
            </CardTitle>
            <CardDescription>
              Connect directly to this {productName()} server. There is no CLI, local
              bridge, or separate MCP process to install.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <McpConnect />
            <p className="text-pretty text-xs text-[var(--color-fg-muted)]">
              Interactive clients open the normal {productName()} sign-in flow
              automatically; unattended agents can use a bot token.
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Rocket className="h-4 w-4" /> Set up the CLI
            </CardTitle>
            <CardDescription>
              Prefer working from a terminal or letting a local agent run slashdocs
              commands? Install the CLI and bundled agent skill.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Button asChild>
              <Link to="/app/start">
                Open CLI setup guide <ArrowRight className="h-3.5 w-3.5" />
              </Link>
            </Button>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <KeyRound className="h-4 w-4" /> Authentication model
            </CardTitle>
            <CardDescription>
              Interactive sign-in for people, bearer tokens for unattended agents.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div>
              <div className="text-sm font-medium">Interactive sign-in</div>
              <p className="mt-1 text-pretty text-xs text-[var(--color-fg-muted)]">
                OpenID Connect through this server's configured identity provider.
                Remote MCP clients open the sign-in flow automatically; the CLI uses it
                when you run <code className="font-mono">slashdocs auth login</code>.
              </p>
            </div>
            <div>
              <div className="text-sm font-medium">Bot token</div>
              <p className="mt-1 text-pretty text-xs text-[var(--color-fg-muted)]">
                Bearer token for headless agents that can't run OAuth — n8n, scheduled
                jobs, CI. Mint a key under{" "}
                <Link
                  className="font-medium text-[var(--color-fg)] underline-offset-2 hover:underline"
                  to="/app/settings/service-accounts"
                >
                  Bots
                </Link>{" "}
                and pass it as{" "}
                <code className="font-mono">Authorization: Bearer …</code>.
              </p>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Bot className="h-4 w-4" /> Bots
            </CardTitle>
            <CardDescription>
              Bots (service accounts in the API) are headless identities for agents that
              can’t run OAuth (n8n, CI, scheduled jobs). Mint bearer tokens here. Most
              users should ignore this — remote MCP clients and the CLI both handle
              interactive sign-in automatically.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Button asChild variant="outline">
              <Link to="/app/settings/service-accounts">Manage bots</Link>
            </Button>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>API reference</CardTitle>
            <CardDescription>OpenAPI spec and Swagger UI.</CardDescription>
          </CardHeader>
          <CardContent className="flex gap-2">
            <Button asChild variant="outline">
              <a href="/api-docs" target="_blank" rel="noreferrer">
                <ExternalLink className="h-4 w-4" /> Swagger UI
              </a>
            </Button>
            <Button asChild variant="outline">
              <a href="/openapi.json" target="_blank" rel="noreferrer">
                <ExternalLink className="h-4 w-4" /> openapi.json
              </a>
            </Button>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Example: raw HTTP</CardTitle>
            <CardDescription>
              List documents with the bearer token of a bot.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <CodeBlock>{`curl -H "Authorization: Bearer <YOUR_KEY>" \\
  ${url}/v1/documents`}</CodeBlock>
          </CardContent>
        </Card>
      </div>
    </Page>
  );
}
