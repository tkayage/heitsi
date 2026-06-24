import type { Metadata } from "next";
import { cookies } from "next/headers";
import "../styles/hifi-styles.css";

export const metadata: Metadata = {
  title: "Heitsi Admin",
  description: "Heitsi operator administration portal",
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

  return (
    <html lang="en">
      <body>
        <div className="hs app" data-theme={theme}>
          {children}
        </div>
      </body>
    </html>
  );
}
