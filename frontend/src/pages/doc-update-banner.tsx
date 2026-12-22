import { Bot, RefreshCw } from "lucide-react";
import type { Principal } from "@/api";
import { Button } from "@/components/ui/button";
import {
  isAgent,
  principalLabel,
  sameActor,
  samePrincipal,
  shortActorLabel,
} from "@/lib/principals";
import { DocBanner } from "./doc-banner";
import { useDoc } from "./doc-context";

// A change that the page does not show yet: the people who made it.
export type DocUpdate = { authors: Principal[] };

const listFormat = new Intl.ListFormat("en", { style: "long", type: "conjunction" });

function formatUpdateAuthors(authors: Principal[], self?: Principal): string {
  if (authors.every((author) => sameActor(author, self))) {
    return "You";
  }
  const hasOwnAgent =
    Boolean(self) && authors.some((a) => isAgent(a) && samePrincipal(a, self));
  const useSecondPerson =
    hasOwnAgent || (Boolean(self) && authors.every((a) => samePrincipal(a, self)));

  // Keep "You" first when mixing 2nd-person self + own agent (+ teammates) so
  // "You" never appears capitalized mid-sentence and 2nd/3rd person never mix.
  const ordered = useSecondPerson
    ? [
        ...authors.filter((a) => sameActor(a, self)),
        ...authors.filter((a) => !sameActor(a, self)),
      ]
    : authors;

  const labels: string[] = [];
  const seen = new Set<string>();
  for (const author of ordered) {
    const label =
      useSecondPerson && sameActor(author, self)
        ? "You"
        : isAgent(author)
          ? shortActorLabel(author, self)
          : principalLabel(author);
    if (!seen.has(label)) {
      seen.add(label);
      labels.push(label);
    }
  }
  const normalized = labels.map((label, i) =>
    i > 0 && label === "Your agent" ? "your agent" : label,
  );
  return listFormat.format(normalized);
}

// A reader of a document that changed a lot must not find other text under
// their eyes. The banner says who changed the document, and the page stays
// as it is until the reader asks for the latest. The banner pushes the
// document down by its height and covers none of it, so all the text that
// the reader saw stays in view.
export function UpdateBanner({
  update,
}: {
  // Who changed the document, when the page knows it.
  update?: DocUpdate;
}) {
  const { showUpdate, principal } = useDoc();
  const authors = update?.authors ?? [];
  const allAgents = authors.length > 0 && authors.every((author) => isAgent(author));
  const summary = !authors.length
    ? "This document changed."
    : `${formatUpdateAuthors(authors, principal)} updated this document.`;
  return (
    <DocBanner
      icon={allAgents ? Bot : RefreshCw}
      actions={
        <Button size="sm" onClick={showUpdate}>
          Show the latest
        </Button>
      }
    >
      {summary}
    </DocBanner>
  );
}
