import type { ButtonHTMLAttributes, ReactNode } from "react";

/**
 * Btn — the canonical `.btn` control from hifi-styles.css. Prop-driven variants map 1:1
 * to the locked CSS classes (`.pri .ghost .soft .danger .sm .lg .block`). No route/role
 * assumptions: it is a plain button, portable to the customer portal.
 *
 * One `.pri` per view is a usage rule (UI-SPEC), not enforced here.
 */
export type BtnVariant = "default" | "pri" | "ghost" | "soft" | "danger";
export type BtnSize = "default" | "sm" | "lg";

export interface BtnProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: BtnVariant;
  size?: BtnSize;
  block?: boolean;
  children?: ReactNode;
}

export function Btn({
  variant = "default",
  size = "default",
  block = false,
  className,
  type = "button",
  children,
  ...rest
}: BtnProps) {
  // The canonical `.btn` class is always present; variant/size/block + an optional className
  // are appended so the rendered element is `.btn` plus its locked modifier classes.
  const modifiers = [
    variant !== "default" ? variant : "",
    size !== "default" ? size : "",
    block ? "block" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <button type={type} className={`btn${modifiers ? ` ${modifiers}` : ""}`} {...rest}>
      {children}
    </button>
  );
}
