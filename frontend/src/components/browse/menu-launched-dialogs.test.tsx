// Dialogs launched from a dropdown menu must outlive the menu.
//
// Radix closes an open menu whenever the window loses focus. The OS file
// picker, a Cmd-Tab, or a click into another window all do that. A dialog
// rendered inside the menu item unmounts with the menu, which is how "choose a
// file and the upload dialog vanishes" shipped in every release from v0.1.0
// (react-menu 2.1.18 and later close on window blur). These tests open each
// menu-launched dialog the way a user does, blur the window, and then finish
// the flow.
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { toast } from "sonner";
import { api, APIError } from "@/api";
import { DeleteDocumentDialog } from "@/components/delete-document-dialog";
import {
  Dropdown,
  DropdownContent,
  DropdownItem,
  DropdownTrigger,
} from "@/components/ui/dropdown";
import { UploadVersionMenuItem, UploadVersionSheet } from "@/pages/doc-upload-version";
import { UploadBackupDialog, UploadBackupMenuItem } from "./upload-backup";

const HTML = new File(["<h1>hi</h1>"], "report.html", { type: "text/html" });

function Menu({
  item,
  dialog,
}: {
  item: (open: () => void) => React.ReactNode;
  dialog: (open: boolean, setOpen: (o: boolean) => void) => React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Dropdown>
        <DropdownTrigger asChild>
          <button type="button">More</button>
        </DropdownTrigger>
        <DropdownContent>{item(() => setOpen(true))}</DropdownContent>
      </Dropdown>
      {dialog(open, setOpen)}
    </>
  );
}

function renderMenu(ui: React.ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

// Open the menu and pick its only item with the keyboard, then blur the window
// the way the OS file picker does. Returns the dialog, which must still exist.
async function openFromMenuAndBlurWindow(
  user: ReturnType<typeof userEvent.setup>,
  dialogName: string,
  role: "dialog" | "alertdialog" = "dialog",
) {
  screen.getByRole("button", { name: "More" }).focus();
  await user.keyboard("{Enter}");
  await user.keyboard("{Enter}");
  const dialog = await screen.findByRole(role, { name: dialogName });
  // The menu has closed. If it were still open underneath, the blur below
  // would close it and take anything rendered inside it along.
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  act(() => {
    window.dispatchEvent(new Event("blur"));
  });
  expect(screen.getByRole(role, { name: dialogName })).toBe(dialog);
  return dialog;
}

async function chooseFile(
  user: ReturnType<typeof userEvent.setup>,
  dialog: HTMLElement,
) {
  const input = dialog.querySelector<HTMLInputElement>('input[type="file"]');
  expect(input).not.toBeNull();
  await user.upload(input!, HTML);
  // The chosen file is shown by name, not as the browser's "No file chosen".
  expect(dialog).toHaveTextContent("report.html");
}

describe("dialogs launched from a dropdown menu", () => {
  afterEach(cleanup);

  it("uploads a backup document after the window lost focus", async () => {
    const user = userEvent.setup();
    const create = vi
      .spyOn(api, "createDocument")
      .mockResolvedValue({ id: "doc_1" } as Awaited<
        ReturnType<typeof api.createDocument>
      >);
    renderMenu(
      <Menu
        item={(open) => <UploadBackupMenuItem onSelect={open} />}
        dialog={(open, setOpen) => (
          <UploadBackupDialog open={open} onOpenChange={setOpen} />
        )}
      />,
    );

    const dialog = await openFromMenuAndBlurWindow(user, "Upload a file");
    const upload = screen.getByRole("button", { name: "Upload" });
    expect(upload).toBeDisabled();
    await chooseFile(user, dialog);
    expect(upload).toBeEnabled();
    // The empty title takes the file's first heading.
    await waitFor(() =>
      expect(screen.getByLabelText("Title")).toHaveAttribute("placeholder", "hi"),
    );
    await user.click(upload);

    await waitFor(() =>
      expect(create).toHaveBeenCalledWith("hi", HTML, false, undefined),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("uploads an HTML file after the window lost focus", async () => {
    const user = userEvent.setup();
    const create = vi
      .spyOn(api, "createVersion")
      .mockResolvedValue({ id: "ver_2" } as Awaited<
        ReturnType<typeof api.createVersion>
      >);
    renderMenu(
      <Menu
        item={(open) => <UploadVersionMenuItem onSelect={open} />}
        dialog={(open, setOpen) => (
          <UploadVersionSheet
            docId="doc_1"
            base={{ version: "ver_1", seq: 7 }}
            live={{ version: "ver_2", seq: 9 }}
            open={open}
            onOpenChange={setOpen}
          />
        )}
      />,
    );

    const dialog = await openFromMenuAndBlurWindow(user, "Replace with a file");
    await user.type(screen.getByPlaceholderText("Change summary"), "Fix typo");
    await chooseFile(user, dialog);
    await user.click(screen.getByRole("button", { name: "Upload" }));

    await waitFor(() =>
      // The upload names the state of the document that the form opened on.
      expect(create).toHaveBeenCalledWith(
        "doc_1",
        { version: "ver_1", seq: 7 },
        "Fix typo",
        HTML,
        false,
      ),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says that the file is the same as the document when the upload makes no version", async () => {
    const user = userEvent.setup();
    const success = vi.spyOn(toast, "success");
    const info = vi.spyOn(toast, "info");
    vi.spyOn(api, "createVersion").mockResolvedValue({
      id: "ver_1",
      number: 1,
      seq: 0,
      unchanged: true,
    });
    renderMenu(
      <Menu
        item={(open) => <UploadVersionMenuItem onSelect={open} />}
        dialog={(open, setOpen) => (
          <UploadVersionSheet
            docId="doc_1"
            base={{ version: "ver_1" }}
            live={{ version: "ver_1" }}
            open={open}
            onOpenChange={setOpen}
          />
        )}
      />,
    );

    const dialog = await openFromMenuAndBlurWindow(user, "Replace with a file");
    await chooseFile(user, dialog);
    await user.click(screen.getByRole("button", { name: "Upload" }));

    await waitFor(() =>
      expect(info).toHaveBeenCalledExactlyOnceWith(
        "The file is the same as the document.",
      ),
    );
    expect(success).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  // A conflict names the current state, which the upload then replaces. A
  // stale base names none, and the upload replaces the newest state that
  // the page knows.
  it.each([
    [
      "version_conflict",
      { current_version_id: "ver_4", seq: 12 },
      { version: "ver_4", seq: 12 },
    ],
    ["stale", undefined, { version: "ver_2", seq: 9 }],
  ])(
    "replaces the text of other people only when the uploader chooses it (%s)",
    async (code, details, latest) => {
      const user = userEvent.setup();
      const create = vi
        .spyOn(api, "createVersion")
        .mockRejectedValueOnce(new APIError(409, code, "It changed.", details))
        .mockResolvedValue({ id: "ver_3", number: 3, seq: 10 });
      renderMenu(
        <Menu
          item={(open) => <UploadVersionMenuItem onSelect={open} />}
          dialog={(open, setOpen) => (
            <UploadVersionSheet
              docId="doc_1"
              base={{ version: "ver_1", seq: 7 }}
              live={{ version: "ver_2", seq: 9 }}
              open={open}
              onOpenChange={setOpen}
            />
          )}
        />,
      );

      const dialog = await openFromMenuAndBlurWindow(user, "Replace with a file");
      await chooseFile(user, dialog);
      await user.click(screen.getByRole("button", { name: "Upload" }));

      await screen.findByText("This document changed after you opened this form.");
      expect(screen.getByRole("dialog")).toBeTruthy();
      await user.click(screen.getByRole("button", { name: "Replace anyway" }));
      await waitFor(() =>
        expect(create).toHaveBeenLastCalledWith("doc_1", latest, "", HTML, false),
      );
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    },
  );

  it("keeps the delete confirmation open after the window lost focus", async () => {
    const user = userEvent.setup();
    const confirm = vi.fn();
    renderMenu(
      <Menu
        item={(open) => <DropdownItem onSelect={open}>Delete document</DropdownItem>}
        dialog={(open, setOpen) => (
          <DeleteDocumentDialog
            title="Q3 plan"
            open={open}
            onOpenChange={setOpen}
            onConfirm={confirm}
          />
        )}
      />,
    );

    await openFromMenuAndBlurWindow(user, "Delete “Q3 plan”?", "alertdialog");
    await user.click(screen.getByRole("button", { name: "Delete" }));
    expect(confirm).toHaveBeenCalledTimes(1);
  });
});
