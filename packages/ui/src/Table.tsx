import type { Key, ReactNode } from "react";

/**
 * Table — the canonical `.table` list primitive from hifi-styles.css. Fully prop-driven:
 * accepts a `columns` descriptor and a `rows` array, renders each cell via a per-column
 * `render`. Supports a selected row (`tr.sel`) and row-click (the detail-drawer pattern).
 *
 * The base element always renders className="table"; any caller `className` is appended.
 *
 * No entity/route assumptions are baked in — every list screen (admin OR customer portal)
 * composes it by passing its own columns + rows, so it is reusable per user directive #2.
 *
 * @typeParam T - the row record type.
 */
export interface Column<T> {
  /** Stable key for the column (used as the React key for header + cells). */
  key: string;
  /** Header label (uppercase styling comes from `.table th`). */
  header: ReactNode;
  /** Cell renderer for this column. */
  render: (row: T) => ReactNode;
  /** Render this cell's text with the `.strong` emphasis class. */
  strong?: boolean;
  /** Render this cell with the `.mono` / `.tnum` numeric class (serials, counts). */
  mono?: boolean;
}

export interface TableProps<T> {
  columns: Column<T>[];
  rows: T[];
  /** Stable row key extractor. */
  rowKey: (row: T) => Key;
  /** Optional: which row is selected (renders `tr.sel`). */
  selectedKey?: Key | null;
  /** Optional: row-click handler — opens the detail drawer in list screens. */
  onRowClick?: (row: T) => void;
  className?: string;
}

export function Table<T>({
  columns,
  rows,
  rowKey,
  selectedKey = null,
  onRowClick,
  className,
}: TableProps<T>) {
  // Base element renders the canonical className="table" (extra classes appended after it).
  const tableClass = className ? `table ${className}` : "table";
  return (
    <table className={tableClass} data-kit="table">
      <thead>
        <tr>
          {columns.map((col) => (
            <th key={col.key}>{col.header}</th>
          ))}
        </tr>
      </thead>
      <tbody>
        {rows.map((row) => {
          const key = rowKey(row);
          const selected = selectedKey != null && key === selectedKey;
          return (
            <tr
              key={key}
              className={selected ? "sel" : undefined}
              onClick={onRowClick ? () => onRowClick(row) : undefined}
            >
              {columns.map((col) => {
                const cellClass = [col.strong ? "strong" : "", col.mono ? "mono" : ""]
                  .filter(Boolean)
                  .join(" ");
                return (
                  <td key={col.key} className={cellClass || undefined}>
                    {col.render(row)}
                  </td>
                );
              })}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}
