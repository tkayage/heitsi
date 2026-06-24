import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import type { ReactNode } from "react";
import { auth } from "@/lib/auth";
import type { Theme } from "@heitsi/ui";
import { AdminShellClient } from "./admin-shell-client";

/**
 * Authenticated (admin) route-group layout.
 *
 * Security (T-08-13 / threat_model): calls auth() PER REQUEST (never hoisted to module scope)
 * and redirects unauthenticated users to the Auth.js sign-in flow before rendering the shell.
 * The admin-bff RequireRole remains the authoritative role gate (T-08-14) — the portal never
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
  const session = await auth();
  if (!session) {
    redirect("/api/auth/signin");
  }

  const cookieStore = await cookies();
  const stored = cookieStore.get(THEME_COOKIE)?.value;
  const theme: Theme = stored === "dark" ? "dark" : "light";

  return <AdminShellClient initialTheme={theme}>{children}</AdminShellClient>;
}
