import { cookies } from "next/headers";
import type { ReactNode } from "react";
import { requireSession } from "@/lib/auth-session";
import type { Theme } from "@heitsi/ui";
import { CustomerShellClient } from "./customer-shell-client";

/**
 * Authenticated (portal) route-group layout.
 *
 * Security (T-09-12 / threat_model): calls auth() PER REQUEST via requireSession (never hoisted
 * to module scope) and redirects users with no session OR a failed-refresh sentinel to the
 * Auth.js sign-in flow before rendering the shell — matching the RSC reads' gate (WR-03). The
 * customer-bff RequireRole remains the authoritative role gate — the portal never self-authorizes;
 * this guard only gates rendering the shell chrome.
 *
 * Renders the shared CustomerShell (the in-scope customer nav + a working [data-theme] toggle)
 * via the client wrapper, with the theme resolved from the server-readable cookie (no flash).
 */
const THEME_COOKIE = "hs-theme";

export default async function PortalLayout({
  children,
}: {
  children: ReactNode;
}) {
  await requireSession();

  const cookieStore = await cookies();
  const stored = cookieStore.get(THEME_COOKIE)?.value;
  const theme: Theme = stored === "dark" ? "dark" : "light";

  return <CustomerShellClient initialTheme={theme}>{children}</CustomerShellClient>;
}
