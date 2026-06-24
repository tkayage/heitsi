"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";
import {
  CustomerShell,
  HeitsiMark,
  Ico,
  ThemeToggle,
  type IcoName,
  type NavItem,
  type Theme,
} from "@heitsi/ui";

/**
 * The in-scope Phase-9 customer routes (UI-SPEC §New Shared Component). Defined here in the APP
 * (not the shared kit) so the CustomerShell stays portable.
 *
 * OMITTED per UI-SPEC §Out of scope: Live Video + camera Playback (deferred video milestone),
 * Drivers + Reports (no PORTAL requirement). The dashboard owns `/`; the rest land in Wave 2.
 */
const ROUTES: { href: string; label: string; icon: IcoName }[] = [
  { href: "/", label: "Dashboard", icon: "grid" },
  { href: "/map", label: "Map", icon: "activity" },
  { href: "/vehicles", label: "Vehicles", icon: "truck" },
  { href: "/trips", label: "Trips", icon: "layers" },
  { href: "/alerts", label: "Alerts", icon: "alert" },
  { href: "/health", label: "Device Health", icon: "cpu" },
  { href: "/plan", label: "Plan & Usage", icon: "card" },
];

function matchesPrefix(pathname: string, href: string): boolean {
  if (href === "/") return pathname === "/";
  return pathname === href || pathname.startsWith(`${href}/`);
}

/**
 * The active nav item is the most-specific (longest-href) route that matches the
 * current pathname. Without this, a nested route would also light up a parent item
 * (both prefix-match).
 */
function resolveActiveHref(pathname: string): string | undefined {
  return ROUTES.filter((r) => matchesPrefix(pathname, r.href))
    .map((r) => r.href)
    .sort((a, b) => b.length - a.length)[0];
}

export interface CustomerShellClientProps {
  initialTheme: Theme;
  children: ReactNode;
}

/**
 * Client wrapper that composes the shared CustomerShell with Next.js routing: it computes the
 * active nav item from `usePathname()` (the only accent use — `.cnav .links a.on`) and injects the
 * Next <Link> as the shell's nav-link renderer, plus a working ThemeToggle in the topbar.
 */
export function CustomerShellClient({
  initialTheme,
  children,
}: CustomerShellClientProps) {
  const pathname = usePathname();

  const activeHref = resolveActiveHref(pathname);

  const navItems: NavItem[] = ROUTES.map((r) => ({
    key: r.href,
    href: r.href,
    label: r.label,
    icon: <Ico name={r.icon} size={15} />,
    active: r.href === activeHref,
  }));

  return (
    <CustomerShell
      brand={<HeitsiMark size={28} />}
      brandName="Heitsi"
      brandTag="Fleet"
      navItems={navItems}
      topbarActions={<ThemeToggle initialTheme={initialTheme} />}
      renderNavLink={(item, className, inner) => (
        <Link href={item.href} className={className}>
          {inner}
        </Link>
      )}
    >
      {children}
    </CustomerShell>
  );
}
