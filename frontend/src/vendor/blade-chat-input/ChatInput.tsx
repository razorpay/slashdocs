import type { ComponentPropsWithRef, KeyboardEvent, MouseEvent } from "react";
import { ArrowUp } from "lucide-react";
import { Button } from "@/components/ui/button";

// Text-only adaptation of Blade's web ChatInput (hideFileUpload).
// https://github.com/razorpay/blade/tree/433e790473fa894f70b5671673f5b9303813e215/packages/blade/src/components/ChatInput
// Keep the textarea's native selection and input events for @mentions. The
// enclosing form owns submission, so a click and Enter take the same path.
type ChatInputProps = ComponentPropsWithRef<"textarea"> & {
  submit: { label: string; disabled: boolean };
};

export function ChatInput({ submit, onKeyDown, ...props }: ChatInputProps) {
  const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented || event.nativeEvent.isComposing) return;
    if (event.key === "Enter" && !event.shiftKey && !event.altKey) {
      event.preventDefault();
      if (!submit.disabled) event.currentTarget.form?.requestSubmit();
    }
  };

  const handleInnerMouseDownCapture = (event: MouseEvent<HTMLDivElement>) => {
    const target = event.target as HTMLElement;
    if (target.closest("textarea")) return;
    // Keep the caret when clicking Send. The rest of the action bar focuses the field.
    event.preventDefault();
    if (!target.closest("button"))
      event.currentTarget.querySelector("textarea")?.focus();
  };

  return (
    <div
      className="input-glow cursor-text rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)] shadow-[var(--shadow-elevated)]"
      onMouseDownCapture={handleInnerMouseDownCapture}
    >
      {/* Leave room for the heading, quoted line and send bar in the
          60vh popover. Longer drafts scroll within the textarea. */}
      <textarea
        {...props}
        rows={2}
        onKeyDown={handleKeyDown}
        className="block max-h-[min(200px,60dvh-10rem)] min-h-14 w-full min-w-0 resize-y bg-transparent px-4 pt-4 text-sm leading-5 text-[var(--color-fg)] outline-none placeholder:text-[var(--color-fg-muted)] [field-sizing:content] supports-[field-sizing:content]:resize-none"
      />
      <div className="flex items-center justify-end p-4">
        <Button
          size="icon-sm"
          type="submit"
          aria-label={submit.label}
          title={`${submit.label} (Enter)`}
          aria-keyshortcuts="Enter"
          disabled={submit.disabled}
        >
          <ArrowUp className="size-4" aria-hidden="true" />
        </Button>
      </div>
    </div>
  );
}
