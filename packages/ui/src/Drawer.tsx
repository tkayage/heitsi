"use client";

import { useEffect, useRef, type ReactNode } from "react";

/**
 * Drawer — the canonical right-side detail/edit panel from hifi-styles.css
 * (`.scrim` + `.drawer` → `.dhead .dbody .dfoot`, `.infogrid`). Prop-driven and portable:
 * the list screen passes the entity content; no entity assumptions here.
 *
 * Closes on Esc and scrim click; the scrim/drawer use `position:absolute`, so the host must
 * render this inside a positioned ancestor (the AdminShell's `.main`).
 */
export interface DrawerProps {
  open: boolean;
  onClose: () => void;
  /** Drawer header content (title, status badge, close button). */
  header?: ReactNode;
  /** Drawer footer actions (`.dfoot`). */
  footer?: ReactNode;
  children?: ReactNode;
}

export function Drawer({ open, onClose, header, footer, children }: DrawerProps) {
  const drawerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    // Move focus into the drawer for keyboard users.
    drawerRef.current?.focus();
    return () => document.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <>
      <div className="scrim" onClick={onClose} aria-hidden="true" />
      <aside
        className="drawer"
        ref={drawerRef}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
      >
        {header != null ? <div className="dhead">{header}</div> : null}
        <div className="dbody">{children}</div>
        {footer != null ? <div className="dfoot">{footer}</div> : null}
      </aside>
    </>
  );
}

/**
 * InfoGrid — the `.infogrid` key/value layout used inside drawer bodies.
 */
export interface InfoGridProps {
  rows: { key: ReactNode; value: ReactNode }[];
}

export function InfoGrid({ rows }: InfoGridProps) {
  return (
    <div className="infogrid">
      {rows.map((row, i) => (
        <div key={i} style={{ display: "contents" }}>
          <span className="k">{row.key}</span>
          <span className="v">{row.value}</span>
        </div>
      ))}
    </div>
  );
}
