// app/(admin)/settings/page.tsx — Settings (supporting screen).
//
// Server Component: guards via auth() (the (admin) layout already redirects unauthenticated, but we
// resolve the SSR theme from the hs-theme cookie here to seed the ThemeToggle with no flash). The
// .field/.toggle form (incl. the [data-theme] toggle) + the "Save changes" action live in the client
// SettingsClient. Settings persistence this phase is LOCAL/CLIENT (no new backend) — the theme rides
// the existing hs-theme cookie and the preference toggles persist to localStorage.
import { cookies } from "next/headers";
import type { Theme } from "@heitsi/ui";
import { requireSession } from "@/lib/auth-session";
import { SettingsClient } from "@/components/screens/SettingsClient";

export const dynamic = "force-dynamic";

const THEME_COOKIE = "hs-theme";

export default async function SettingsPage() {
  // Error-aware gate (WR-03): redirect on no session OR failed-refresh sentinel.
  await requireSession();

  const cookieStore = await cookies();
  const stored = cookieStore.get(THEME_COOKIE)?.value;
  const theme: Theme = stored === "dark" ? "dark" : "light";

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
      <h1 className="h2" style={{ fontSize: 18 }}>Settings</h1>
      <p className="t3" style={{ margin: "0 0 8px" }}>Manage appearance and local preferences.</p>
      <SettingsClient initialTheme={theme} />
    </div>
  );
}
