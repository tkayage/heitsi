"use client";

import { useEffect, useRef, type ReactNode } from "react";

/**
 * Modal — the canonical create/confirm dialog from hifi-styles.css
 * (`.hs-scrim2` + `.hs-modal` → `-head -ic -body -foot`). Focus-trap, Esc/scrim close, and a
 * destructive variant (colors the `.hs-modal-ic`). Prop-driven, portable across portals.
 */
export interface ModalProps {
  open: boolean;
  onClose: () => void;
  /** Header title. */
  title?: ReactNode;
  /** Optional leading icon node for the `.hs-modal-ic` chip. */
  icon?: ReactNode;
  /** Destructive dialogs tint the icon chip crit-soft (delete/unbind/deactivate). */
  destructive?: boolean;
  /** Footer actions (Cancel + confirm). */
  footer?: ReactNode;
  children?: ReactNode;
}

export function Modal({
  open,
  onClose,
  title,
  icon,
  destructive = false,
  footer,
  children,
}: ModalProps) {
  const modalRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
      if (e.key !== "Tab") return;
      // Minimal focus trap: keep Tab within the modal's focusables.
      const focusables = modalRef.current?.querySelectorAll<HTMLElement>(
        'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])',
      );
      if (!focusables || focusables.length === 0) return;
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    modalRef.current?.focus();
    return () => document.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;

  const icStyle = destructive
    ? { background: "var(--crit-soft)", color: "var(--crit)" }
    : { background: "var(--accent-soft)", color: "var(--accent)" };

  return (
    <div className="hs-scrim2" onClick={onClose}>
      <div
        className="hs-modal"
        ref={modalRef}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        onClick={(e) => e.stopPropagation()}
      >
        {title != null || icon != null ? (
          <div className="hs-modal-head">
            {icon != null ? (
              <span className="hs-modal-ic" style={icStyle}>
                {icon}
              </span>
            ) : null}
            {title != null ? <h3 className="h2">{title}</h3> : null}
          </div>
        ) : null}
        <div className="hs-modal-body">{children}</div>
        {footer != null ? <div className="hs-modal-foot">{footer}</div> : null}
      </div>
    </div>
  );
}
