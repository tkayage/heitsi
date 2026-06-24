import type { HTMLAttributes } from "react";

/**
 * HeitsiMark — the brand logo mark (gradient `.logo` chip from hifi-styles.css) wrapping a
 * glyph. Prop-driven size; no portal-specific copy, so both portals share it.
 */
export interface HeitsiMarkProps extends HTMLAttributes<HTMLDivElement> {
  size?: number;
}

export function HeitsiMark({ size = 32, className, style, ...rest }: HeitsiMarkProps) {
  const classes = ["logo", className ?? ""].filter(Boolean).join(" ");
  const glyph = Math.round(size * 0.5);
  return (
    <div
      className={classes}
      style={{ width: size, height: size, ...style }}
      aria-hidden="true"
      {...rest}
    >
      <svg width={glyph} height={glyph} viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <path
          d="M6 4v16M18 4v16M6 12h12"
          stroke="#fff"
          strokeWidth={2.5}
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    </div>
  );
}
