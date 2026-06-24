"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";
import {
  AdminShell,
  HeitsiMark,
  Ico,
  ThemeToggle,
  type IcoName,
  type NavItem,
  type Theme,
} from "@heitsi/ui";

/**
 * The eight Phase-8 admin routes (Dashboard + the seven management screens + Settings).
 * Defined here in the APP (not the shared kit) so the shell stays portable — the customer
 * portal will pass its own route set into the same AdminShell.
 */
const ROUTES: { href: string; label: string; icon: IcoName }[] = [
  { href: "/", label: "Dashboard", icon: "grid" },
  { href: "/customers", label: "Customers", icon: "users" },
  { href: "/fleets", label: "Fleets", icon: "layers" },
  { href: "/vehicles", label: "Vehicles", icon: "truck" },
  { href: "/devices", label: "Devices", icon: "cpu" },
  { href: "/devices/onboard", label: "Device Onboarding", icon: "link" },
  { href: "/subscriptions", label: "Subscriptions", icon: "card" },
  { href: "/users", label: "Users & Roles", icon: "shield" },
  { href: "/settings", label: "Settings", icon: "settings" },
];

function matchesPrefix(pathname: string, href: string): boolean {
  if (href === "/") return pathname === "/";
  return pathname === href || pathname.startsWith(`${href}/`);
}

/**
 * The active nav item is the most-specific (longest-href) route that matches the
 * current pathname. Without this, a nested route like `/devices/onboard` would also
 * light up the parent `/devices` item (both prefix-match).
 */
function resolveActiveHref(pathname: string): string | undefined {
  return ROUTES.filter((r) => matchesPrefix(pathname, r.href))
    .map((r) => r.href)
    .sort((a, b) => b.length - a.length)[0];
}

export interface AdminShellClientProps {
  initialTheme: Theme;
  /** Optional title override; defaults to the active route's label. */
  title?: string;
  crumb?: string;
  children: ReactNode;
}

/**
 * Client wrapper that composes the shared AdminShell with Next.js routing: it computes the
 * active nav item from `usePathname()` (the only accent use — `.navitem.on`) and injects the
 * Next <Link> as the shell's nav-link renderer, plus a working ThemeToggle in the topbar.
 */
export function AdminShellClient({
  initialTheme,
  title,
  crumb,
  children,
}: AdminShellClientProps) {
  const pathname = usePathname();

  const activeHref = resolveActiveHref(pathname);

  const navItems: NavItem[] = ROUTES.map((r) => ({
    key: r.href,
    href: r.href,
    label: r.label,
    icon: <Ico name={r.icon} size={17} />,
    active: r.href === activeHref,
  }));

  const activeRoute = ROUTES.find((r) => r.href === activeHref);
  const resolvedTitle = title ?? activeRoute?.label ?? "Heitsi Admin";

  return (
    <AdminShell
      brand={<HeitsiMark size={32} />}
      brandName="Heitsi"
      brandTag="Operator"
      navItems={navItems}
      title={resolvedTitle}
      crumb={crumb}
      topbarActions={<ThemeToggle initialTheme={initialTheme} />}
      renderNavLink={(item, className, inner) => (
        <Link href={item.href} className={className}>
          {inner}
        </Link>
      )}
    >
      {children}
    </AdminShell>
  );
}
