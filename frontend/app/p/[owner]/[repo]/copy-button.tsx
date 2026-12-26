"use client";

import { useCopy } from "./use-copy";
import { CheckIcon, CopyIcon } from "./icons";

export function CopyButton({
  text,
  label = "Copy to clipboard",
  size = 16,
  // 24px icon box; the pseudo-element makes the hit area 44px without moving the layout.
  className = "relative shrink-0 inline-flex size-6 items-center justify-center rounded text-muted hover:text-foreground transition-colors after:absolute after:-inset-2.5",
}: {
  text: string;
  label?: string;
  size?: number;
  className?: string;
}) {
  const [copied, copy] = useCopy();
  return (
    <span className="inline-flex items-center">
      <button
        type="button"
        onClick={() => copy(text)}
        className={className}
        aria-label={copied ? "Copied" : label}
      >
        {copied ? <CheckIcon size={size} /> : <CopyIcon size={size} />}
      </button>
      {copied && (
        <span className="sr-only" role="status" aria-live="polite">
          Copied
        </span>
      )}
    </span>
  );
}
