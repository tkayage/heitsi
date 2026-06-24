import type { ReactNode } from "react";

/**
 * Stat — the canonical `.stat` KPI card from hifi-styles.css (`.lab .si`, `.val`, `.foot`,
 * `.delta up/down/flat`). Prop-driven dashboard metric, portable across portals.
 */
export type DeltaDirection = "up" | "down" | "flat";

export interface StatProps {
  /** The metric label (rendered in `.lab`). */
  label: ReactNode;
  /** The big KPI value (rendered in `.val`). */
  value: ReactNode;
  /** Optional leading icon node placed in the accent `.si` chip. */
  icon?: ReactNode;
  /** Optional delta text in the `.foot` row. */
  delta?: ReactNode;
  /** Direction colors the delta (up=ok, down=crit, flat=neutral). */
  deltaDirection?: DeltaDirection;
  /** Optional trailing footnote text after the delta. */
  foot?: ReactNode;
  className?: string;
}

export function Stat({
  label,
  value,
  icon,
  delta,
  deltaDirection = "flat",
  foot,
  className,
}: StatProps) {
  const classes = ["stat", className ?? ""].filter(Boolean).join(" ");
  return (
    <div className={classes}>
      <div className="lab">
        {icon ? <span className="si">{icon}</span> : null}
        {label}
      </div>
      <div className="val">{value}</div>
      {delta != null || foot != null ? (
        <div className="foot">
          {delta != null ? (
            <span className={`delta ${deltaDirection}`}>{delta}</span>
          ) : null}
          {foot != null ? <span className="t3">{foot}</span> : null}
        </div>
      ) : null}
    </div>
  );
}
