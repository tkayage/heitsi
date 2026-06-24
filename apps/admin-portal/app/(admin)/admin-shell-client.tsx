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
  { href: "/onboarding", label: "Device Onboarding", icon: "link" },
  { href: "/subscriptions", label: "Subscriptions", icon: "card" },
  { href: "/users", label: "Users & Roles", icon: "shield" },
  { href: "/settings", label: "Settings", icon: "settings" },
];

function isActive(pathname: string, href: string): boolean {
  if (href === "/") return pathname === "/";
  return pathname === href || pathname.startsWith(`${href}/`);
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

  const navItems: NavItem[] = ROUTES.map((r) => ({
    key: r.href,
    href: r.href,
    label: r.label,
    icon: <Ico name={r.icon} size={17} />,
    active: isActive(pathname, r.href),
  }));

  const activeRoute = ROUTES.find((r) => isActive(pathname, r.href));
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
