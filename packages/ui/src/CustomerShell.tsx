import type { ReactNode } from "react";
import type { NavItem } from "./AdminShell";

/**
 * CustomerShell — the canonical TOP-NAV `.cnav` application frame from hifi-styles.css
 * (the customer-portal counterpart to AdminShell's `.hs.app` sidebar frame):
 *   .cnav (brand + .links horizontal nav + topbar actions) + .cmain (content region)
 *
 * REUSABLE per user directive #2 — exactly like AdminShell: nav items, brand, topbar content,
 * and children are all PROPS. There are NO hardcoded routes and NO customer-only/role copy baked
 * in; the host app (admin OR customer) passes its own nav + active flags + renderNavLink. The
 * prototype ships an AdminShell and a CustomerShell over this identical prop contract.
 *
 * `renderNavLink` lets the host app inject its router's link component (e.g. Next.js <Link>)
 * without this shared package depending on any router — same mechanism as AdminShell.
 *
 * The `.cnav .links a.on` accent (the active nav row) is the only accent use, mirroring
 * AdminShell's `.navitem.on`. This component re-exports the shared NavItem prop shape.
 */
export interface CustomerShellProps {
  /** Brand mark node (e.g. <HeitsiMark/>). */
  brand?: ReactNode;
  /** Brand name text (`.brand .nm`). */
  brandName?: ReactNode;
  /** Brand tagline/eyebrow (`.brand .tag`). */
  brandTag?: ReactNode;
  /** Horizontal top-nav items (`.cnav .links`). */
  navItems: NavItem[];
  /** Right-aligned topbar actions (search, theme toggle, bell, avatar). */
  topbarActions?: ReactNode;
  /**
   * How to render a nav link. Defaults to a plain <a>; host apps pass their router's link
   * (Next.js <Link>) so navigation stays client-side without coupling this package to a router.
   */
  renderNavLink?: (item: NavItem, className: string, children: ReactNode) => ReactNode;
  /** The page content (rendered inside `.cmain`). */
  children?: ReactNode;
}

function defaultNavLink(item: NavItem, className: string, children: ReactNode): ReactNode {
  return (
    <a href={item.href} className={className}>
      {children}
    </a>
  );
}

export function CustomerShell({
  brand,
  brandName,
  brandTag,
  navItems,
  topbarActions,
  renderNavLink = defaultNavLink,
  children,
}: CustomerShellProps) {
  return (
    <div className="hs app" style={{ display: "flex", flexDirection: "column", height: "100%" }}>
      <header className="cnav">
        {/* Brand — rendered inline (no sidebar padding) so it sits in the 60px top bar. */}
        <div style={{ display: "flex", alignItems: "center", gap: 11 }}>
          {brand}
          {brandName != null || brandTag != null ? (
            <div>
              {brandName != null ? <span className="nm">{brandName}</span> : null}
              {brandTag != null ? <span className="tag">{brandTag}</span> : null}
            </div>
          ) : null}
        </div>

        <nav className="links">
          {navItems.map((item) => {
            const className = item.active ? "on" : "";
            const inner = (
              <>
                {item.icon}
                <span>{item.label}</span>
                {item.count != null ? <span className="ncount">{item.count}</span> : null}
              </>
            );
            return <span key={item.key}>{renderNavLink(item, className, inner)}</span>;
          })}
        </nav>

        {topbarActions != null ? (
          <div style={{ marginLeft: "auto", display: "flex", alignItems: "center", gap: 10 }}>
            {topbarActions}
          </div>
        ) : null}
      </header>

      <main className="cmain">{children}</main>
    </div>
  );
}
