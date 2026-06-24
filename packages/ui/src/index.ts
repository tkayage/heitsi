// @heitsi/ui — shared Hi-Fi UI kit.
//
// Prop-driven React primitives rendering the canonical `.hs` classes from hifi-styles.css.
// REUSABLE per user directive #2: consumed by apps/admin-portal AND the future Phase-9
// customer portal — no admin-only routes/role copy baked into any primitive. The host app
// owns the stylesheet (it imports hifi-styles.css); this package only emits the markup +
// canonical class names.

export { Btn } from "./Btn";
export type { BtnProps, BtnVariant, BtnSize } from "./Btn";

export { Ico } from "./Ico";
export type { IcoProps, IcoName } from "./Ico";

export { SearchInput } from "./SearchInput";
export type { SearchInputProps } from "./SearchInput";

export { Badge, Dot } from "./Badge";
export type { BadgeProps, BadgeVariant, DotProps, DotVariant } from "./Badge";

export { Table } from "./Table";
export type { TableProps, Column } from "./Table";

export { Stat } from "./Stat";
export type { StatProps, DeltaDirection } from "./Stat";

export { Drawer, InfoGrid } from "./Drawer";
export type { DrawerProps, InfoGridProps } from "./Drawer";

export { Modal } from "./Modal";
export type { ModalProps } from "./Modal";

export { ToastProvider, ToastViewport, useToast } from "./Toast";
export type { ToastProviderProps, ToastItem, ToastVariant } from "./Toast";

export { AdminShell } from "./AdminShell";
export type { AdminShellProps, NavItem } from "./AdminShell";

export { CustomerShell } from "./CustomerShell";
export type { CustomerShellProps } from "./CustomerShell";

export { HeitsiMark } from "./HeitsiMark";
export type { HeitsiMarkProps } from "./HeitsiMark";

export { ThemeToggle } from "./ThemeToggle";
export type { ThemeToggleProps, Theme } from "./ThemeToggle";
