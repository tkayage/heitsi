import type { ReactNode } from "react";

/**
 * AdminShell — the canonical `.hs.app` application frame from hifi-styles.css:
 *   .hs.app → .sidebar (.brand .logo .nav .navitem.on .navfoot) + .main (.topbar .h1 .crumb, .content)
 *
 * REUSABLE per user directive #2: nav items, brand, topbar content, footer, and children are
 * all PROPS. There are NO hardcoded routes or admin-only role copy — the Phase-9 customer
 * portal renders the same frame by passing its own nav + brand. (The prototype ships both an
 * AdminShell and a CustomerShell over this identical structure.)
 *
 * `renderNavLink` lets the host app inject its router's link component (e.g. Next.js <Link>)
 * without this shared package depending on any router.
 */
export interface NavItem {
  /** Stable key (and default href) for the nav row. */
  key: string;
  /** Visible label. */
  label: ReactNode;
  /** Target route/href the host link component navigates to. */
  href: string;
  /** Optional leading icon node. */
  icon?: ReactNode;
  /** Optional trailing count chip (`.ncount`). */
  count?: ReactNode;
  /** Active route — renders `.navitem.on` (the reserved accent use). */
  active?: boolean;
}

export interface AdminShellProps {
  /** Brand mark node (e.g. <HeitsiMark/>). */
  brand?: ReactNode;
  /** Brand name text (`.brand .nm`). */
  brandName?: ReactNode;
  /** Brand tagline/eyebrow (`.brand .tag`). */
  brandTag?: ReactNode;
  /** Sidebar nav items. */
  navItems: NavItem[];
  /** Optional sidebar footer (e.g. user avatar + name). */
  navFooter?: ReactNode;
  /** Topbar page title (`.topbar .h1`). */
  title?: ReactNode;
  /** Optional breadcrumb above the title (`.crumb`). */
  crumb?: ReactNode;
  /** Right-aligned topbar actions (search, theme toggle, bell, avatar). */
  topbarActions?: ReactNode;
  /**
   * How to render a nav row's link. Defaults to a plain <a>; host apps pass their router's
   * link (Next.js <Link>) so navigation stays client-side without coupling this package to a router.
   */
  renderNavLink?: (item: NavItem, className: string, children: ReactNode) => ReactNode;
  /** The page content (rendered inside `.content`). */
  children?: ReactNode;
}

function defaultNavLink(item: NavItem, className: string, children: ReactNode): ReactNode {
  return (
    <a href={item.href} className={className}>
      {children}
    </a>
  );
}

export function AdminShell({
  brand,
  brandName,
  brandTag,
  navItems,
  navFooter,
  title,
  crumb,
  topbarActions,
  renderNavLink = defaultNavLink,
  children,
}: AdminShellProps) {
  return (
    <div className="hs app">
      <aside className="sidebar">
        <div className="brand">
          {brand}
          {brandName != null || brandTag != null ? (
            <div>
              {brandName != null ? <span className="nm">{brandName}</span> : null}
              {brandTag != null ? <span className="tag">{brandTag}</span> : null}
            </div>
          ) : null}
        </div>
        <nav className="nav">
          {navItems.map((item) => {
            const className = `navitem${item.active ? " on" : ""}`;
            const inner = (
              <>
                {item.icon}
                <span>{item.label}</span>
                {item.count != null ? <span className="ncount">{item.count}</span> : null}
              </>
            );
            return (
              <span key={item.key}>{renderNavLink(item, className, inner)}</span>
            );
          })}
        </nav>
        {navFooter != null ? <div className="navfoot">{navFooter}</div> : null}
      </aside>
      <main className="main">
        <header className="topbar">
          <div>
            {crumb != null ? <div className="crumb">{crumb}</div> : null}
            {title != null ? <h1 className="h1">{title}</h1> : null}
          </div>
          {topbarActions != null ? (
            <div style={{ marginLeft: "auto", display: "flex", alignItems: "center", gap: 10 }}>
              {topbarActions}
            </div>
          ) : null}
        </header>
        <div className="content">{children}</div>
      </main>
    </div>
  );
}
