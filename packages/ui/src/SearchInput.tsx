import type { InputHTMLAttributes } from "react";
import { Ico } from "./Ico";

/**
 * SearchInput — the canonical `.search` filter control from hifi-styles.css.
 *
 * `.search` is a flex CONTAINER (icon + input), so a bare `<input className="search">`
 * drops the search glyph and mis-sizes the field. This primitive renders the container
 * div with the search icon plus a borderless input, exposing the input props directly.
 *
 * Prop-driven and route/role-free, so it is portable to the Phase-9 customer portal
 * (user directive #2). The host app owns the stylesheet.
 */
export interface SearchInputProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "className"> {
  /** Optional extra class names applied to the `.search` container. */
  className?: string;
}

export function SearchInput({ className, style, ...rest }: SearchInputProps) {
  const cls = className ? `search ${className}` : "search";
  return (
    <div className={cls} style={style}>
      <Ico name="search" size={15} />
      <input
        type="search"
        {...rest}
        style={{
          flex: 1,
          minWidth: 0,
          border: "none",
          outline: "none",
          background: "transparent",
          font: "inherit",
          color: "inherit",
        }}
      />
    </div>
  );
}
