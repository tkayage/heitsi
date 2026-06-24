import type { Metadata } from "next";
import { cookies } from "next/headers";
import "../styles/globals.css";
import "../styles/hifi-styles.css";

export const metadata: Metadata = {
  title: "Heitsi",
  description: "Heitsi fleet tracking customer portal",
};

// Theme persistence: a server-readable httpOnly-free cookie set by the topbar/settings toggle.
// Reading it on the server lets us render the correct data-theme on first paint (no light-flash).
// Q4 (08-RESEARCH.md) resolved to a cookie-based persisted [data-theme].
const THEME_COOKIE = "hs-theme";

export default async function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const cookieStore = await cookies();
  const stored = cookieStore.get(THEME_COOKIE)?.value;
  const theme = stored === "dark" ? "dark" : "light";

  // Root `.hs` carries the theme (so every page — login, errors — is themed and renders the
  // correct [data-theme] on first paint, no flash). The authenticated (portal) layout renders
  // the `.cnav` top-nav shell frame inside this wrapper via the shared CustomerShell.
  return (
    <html lang="en">
      <body>
        <div className="hs" data-theme={theme} style={{ height: "100%" }}>
          {children}
        </div>
      </body>
    </html>
  );
}
