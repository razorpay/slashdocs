import { useId, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/input";
import { DropdownItem } from "@/components/ui/dropdown";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DocumentFileInput } from "@/components/ui/upload";
import { DraftNotice } from "@/components/draft-notice";
import { ExpiryPicker } from "@/components/expiry-picker";
import { Notice, NoticeAction } from "@/components/ui/notice";
import { api } from "@/api";
import { useEditDraft } from "@/lib/edit-drafts";
import { useExpiryEnabled } from "@/lib/expiry";
import { errorMessage } from "@/lib/errors";
import { secretsFound } from "@/lib/secrets";
import { queryKeys } from "@/lib/queryKeys";

// The menu item only asks for the dialog to open. The dialog itself is
// rendered by the page, outside the dropdown: a dropdown closes whenever the
// window loses focus (the OS file picker does exactly that), and anything
// rendered inside it unmounts with it.
export function UploadBackupMenuItem({ onSelect }: { onSelect: () => void }) {
  return (
    <DropdownItem onSelect={onSelect}>
      <Upload className="h-4 w-4" /> Upload a file
    </DropdownItem>
  );
}

// Without a folder, the upload goes to the root.
export function UploadBackupDialog({
  open,
  onOpenChange,
  folderId,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  folderId?: string;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Upload a file</DialogTitle>
          <DialogDescription>
            Agents normally publish via the CLI. Use this only as a manual fallback.
          </DialogDescription>
        </DialogHeader>
        <UploadBackupForm folderId={folderId} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

// The form mounts each time the dialog opens. The typed title is a draft of
// the folder (`upload-title:<folderId>`) that Esc, a click outside, a failure
// and a reload keep, and Cancel discards. A file cannot outlive the page, so
// a title that came back asks for its file again. An upload that ends after
// Cancel names its document in a toast, but does not open it.
function UploadBackupForm({
  folderId,
  onClose,
}: {
  folderId?: string;
  onClose: () => void;
}) {
  const q = useQueryClient();
  const nav = useNavigate();
  const typed = useEditDraft(`upload-title:${folderId ?? ""}`, "");
  const [file, setFile] = useState<File | null>(null);
  // The period after which the server deletes the document. Keep is empty.
  const [expiry, setExpiry] = useState("");
  const expiryEnabled = useExpiryEnabled();
  const expiryLabel = useId();
  // The title that a file gives itself, once it is read. It shows as the
  // placeholder, so that it never takes the place of typed words, and it
  // counts only for its own file.
  const [found, setFound] = useState<{ file: File; title: string }>();
  const title = typed.value.trim() || (found?.file === file && found.title) || "";
  // The server found secrets in the file, and the person can upload anyway.
  const [secrets, setSecrets] = useState<string>();
  const m = useMutation({
    mutationFn: (sent: { title: string; file: File; allowSecrets: boolean }) =>
      expiryEnabled && expiry
        ? api.createDocument(sent.title, sent.file, sent.allowSecrets, folderId, expiry)
        : api.createDocument(sent.title, sent.file, sent.allowSecrets, folderId),
    onMutate: () => setSecrets(undefined),
    onSuccess: (r, { title }) => {
      typed.sent(title);
      q.invalidateQueries({ queryKey: queryKeys.documents() });
      q.invalidateQueries({ queryKey: queryKeys.folders(folderId) });
      if (r.security_notice) {
        toast.warning(r.security_notice.message, {
          duration: Infinity,
          closeButton: true,
        });
      } else if (r.default_grant) {
        const verb =
          r.default_grant.role === "editor"
            ? "read, comment on and edit"
            : r.default_grant.role === "commenter"
              ? "read and comment on"
              : "read";
        toast.info(
          `Uploaded “${title}” — shared by default: everyone on this server can ${verb} this document. Manage access from the document's share menu.`,
          { duration: 8000 },
        );
      } else if (r.permission_warning) {
        toast.info(`Uploaded “${title}”. ${r.permission_warning.message}`, {
          duration: 8000,
        });
      } else {
        toast.success(`Uploaded “${title}”.`);
      }
    },
    onError: (e) => {
      const found = secretsFound(e);
      if (found) return void setSecrets(found);
      toast.error(errorMessage(e, "Upload failed"));
    },
  });
  const upload = (allowSecrets: boolean) => {
    if (file && !m.isPending)
      m.mutate(
        { title: title || file.name, file, allowSecrets },
        {
          onSuccess: (r) => {
            onClose();
            nav(`/app/d/${r.id}`);
          },
        },
      );
  };
  const pick = (next: File | null) => {
    setFile(next);
    setSecrets(undefined);
    if (next) void fileTitle(next).then((title) => setFound({ file: next, title }));
  };
  return (
    <form
      className="space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        upload(false);
      }}
    >
      <Field label="Title">
        <Input
          placeholder={title || file?.name || "Untitled"}
          value={typed.value}
          onChange={(e) => typed.setValue(e.target.value)}
        />
      </Field>
      <DraftNotice
        draft={typed}
        cameBack="Your title from earlier came back. Choose the file again."
      />
      {expiryEnabled ? (
        <div className="space-y-1">
          <div
            id={expiryLabel}
            className="text-xs font-medium text-[var(--color-fg-muted)]"
          >
            Auto-delete
          </div>
          <ExpiryPicker value={expiry} onChange={setExpiry} labelledBy={expiryLabel} />
        </div>
      ) : null}
      <DocumentFileInput file={file} onFile={pick} />
      {secrets ? (
        <Notice say={secrets}>
          <NoticeAction onClick={() => upload(true)}>Upload anyway</NoticeAction>
        </Notice>
      ) : null}
      <DialogFooter>
        <Button
          type="button"
          variant="ghost"
          onClick={() => {
            typed.discard();
            onClose();
          }}
        >
          Cancel
        </Button>
        <Button type="submit" disabled={!file} busy={m.isPending}>
          Upload
        </Button>
      </DialogFooter>
    </form>
  );
}

// fileTitle gives the title that a file gives itself: the <title> or first
// heading of HTML, the front matter title or first heading of Markdown, or
// else the file name without its extension.
async function fileTitle(file: File) {
  const text = await file.text();
  return (
    (/\.html?$/i.test(file.name)
      ? htmlTitle(text)
      : /\.(md|markdown|mdx)$/i.test(file.name)
        ? markdownTitle(text)
        : ""
    )
      .replace(/\s+/g, " ")
      .trim() || file.name.replace(/\.[^.]+$/, "")
  );
}

function htmlTitle(text: string) {
  const doc = new DOMParser().parseFromString(text, "text/html");
  return doc.title || doc.querySelector("h1")?.textContent || "";
}

// markdownTitle reads the title of the front matter at the start of the
// file, or else its first heading outside a code block.
function markdownTitle(text: string) {
  text = text.replace(/^\uFEFF/, "").replace(/\r\n/g, "\n");
  const front = /^---\n([\s\S]*?)\n---/.exec(text);
  const title = front && /^title:[ \t]*["']?(.+?)["']?[ \t]*$/m.exec(front[1]);
  if (title) return title[1];
  const body = text
    .slice(front?.[0].length ?? 0)
    .replace(/^(```|~~~)[\s\S]*?^\1/gm, "");
  return /^#[ \t]+(.+?)(?:[ \t]+#+)?[ \t]*$/m.exec(body)?.[1] ?? "";
}
