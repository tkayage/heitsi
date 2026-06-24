import type { HTMLAttributes, ReactNode } from "react";

/**
 * Badge — the canonical `.badge` status pill from hifi-styles.css. Variants map 1:1 to the
 * locked CSS classes (`.accent .ok .warn .crit .teal .outline`). Status-only, prop-driven,
 * portable across portals.
 */
export type BadgeVariant =
  | "default"
  | "accent"
  | "ok"
  | "warn"
  | "crit"
  | "teal"
  | "outline";

export interface BadgeProps extends HTMLAttributes<HTMLSpanElement> {
  variant?: BadgeVariant;
  children?: ReactNode;
}

export function Badge({
  variant = "default",
  className,
  children,
  ...rest
}: BadgeProps) {
  const classes = ["badge", variant !== "default" ? variant : "", className ?? ""]
    .filter(Boolean)
    .join(" ");
  return (
    <span className={classes} {...rest}>
      {children}
    </span>
  );
}

/**
 * Dot — the canonical `.dot` status indicator (`.ok .warn .crit .accent .off`, `.pulse`).
 * Pairs with Badge for online/live state.
 */
export type DotVariant = "default" | "ok" | "warn" | "crit" | "accent" | "off";

export interface DotProps extends HTMLAttributes<HTMLSpanElement> {
  variant?: DotVariant;
  pulse?: boolean;
}

export function Dot({
  variant = "default",
  pulse = false,
  className,
  ...rest
}: DotProps) {
  const classes = [
    "dot",
    variant !== "default" ? variant : "",
    pulse ? "pulse" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");
  return <span className={classes} aria-hidden="true" {...rest} />;
}
