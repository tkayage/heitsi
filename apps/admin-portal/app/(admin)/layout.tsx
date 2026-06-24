import { cookies } from "next/headers";
import type { ReactNode } from "react";
import { requireSession } from "@/lib/auth-session";
import type { Theme } from "@heitsi/ui";
import { AdminShellClient } from "./admin-shell-client";

/**
 * Authenticated (admin) route-group layout.
 *
 * Security (T-08-13 / threat_model): calls auth() PER REQUEST via requireSession (never hoisted
 * to module scope) and redirects users with no session OR a failed-refresh sentinel to the
 * Auth.js sign-in flow before rendering the shell — matching the RSC reads' gate (WR-03). The
 * admin-bff RequireRole remains the authoritative role gate (T-08-14) — the portal never
 * self-authorizes; this guard only gates rendering the shell chrome.
 *
 * Renders the shared AdminShell (the eight Phase-8 nav routes + a working [data-theme] toggle)
 * via the client wrapper, with the theme resolved from the server-readable cookie (no flash).
 */
const THEME_COOKIE = "hs-theme";

export default async function AdminLayout({
  children,
}: {
  children: ReactNode;
}) {
  await requireSession();

  const cookieStore = await cookies();
  const stored = cookieStore.get(THEME_COOKIE)?.value;
  const theme: Theme = stored === "dark" ? "dark" : "light";

  return <AdminShellClient initialTheme={theme}>{children}</AdminShellClient>;
}
