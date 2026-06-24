"use client";

// components/screens/SettingsClient.tsx — Settings form (supporting screen).
//
// A .field/.toggle form including the [data-theme] toggle (reuses the kit ThemeToggle, which flips
// data-theme on the .hs root + persists the hs-theme cookie). Settings persistence this phase is
// LOCAL/CLIENT only (no new backend) — the preference toggles persist to localStorage and the
// "Save changes" action confirms via a toast. Composes the kit (Btn, Toast, ThemeToggle).
import { useEffect, useState, useTransition } from "react";
import { Btn, ThemeToggle, ToastProvider, useToast, type Theme } from "@heitsi/ui";

const PREFS_KEY = "hs-admin-prefs";

interface Prefs {
  desktopNotifications: boolean;
  compactTables: boolean;
}

const DEFAULT_PREFS: Prefs = {
  desktopNotifications: true,
  compactTables: false,
};

function SettingsForm({ initialTheme }: { initialTheme: Theme }) {
  const { toast } = useToast();
  const [pending, startTransition] = useTransition();
  const [prefs, setPrefs] = useState<Prefs>(DEFAULT_PREFS);

  // Hydrate from localStorage on mount (client-only persistence this phase).
  useEffect(() => {
    try {
      const raw = localStorage.getItem(PREFS_KEY);
      if (raw) setPrefs({ ...DEFAULT_PREFS, ...(JSON.parse(raw) as Partial<Prefs>) });
    } catch {
      // ignore malformed/local-storage-unavailable
    }
  }, []);

  function toggle(key: keyof Prefs) {
    setPrefs((p) => ({ ...p, [key]: !p[key] }));
  }

  function save() {
    startTransition(() => {
      try {
        localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
        toast("Settings saved", { variant: "ok" });
      } catch {
        toast("Couldn't save settings locally", { variant: "crit" });
      }
    });
  }

  return (
    <div className="card" style={{ maxWidth: 560, padding: 24, display: "flex", flexDirection: "column", gap: 24 }}>
      {/* Appearance / theme */}
      <section style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <div>
          <h2 className="h2">Appearance</h2>
          <p className="t3" style={{ margin: "4px 0 0" }}>Switch between light and dark themes.</p>
        </div>
        <div
          className="field"
          style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between" }}
        >
          <label className="flabel" style={{ margin: 0 }}>Theme</label>
          <ThemeToggle initialTheme={initialTheme} />
        </div>
      </section>

      {/* Preferences (local/client this phase) */}
      <section style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <div>
          <h2 className="h2">Preferences</h2>
          <p className="t3" style={{ margin: "4px 0 0" }}>Stored in this browser for now.</p>
        </div>

        <div
          className="field"
          style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between" }}
        >
          <label className="flabel" style={{ margin: 0 }}>Desktop notifications</label>
          <button
            type="button"
            className={prefs.desktopNotifications ? "toggle on" : "toggle"}
            aria-pressed={prefs.desktopNotifications}
            aria-label="Toggle desktop notifications"
            onClick={() => toggle("desktopNotifications")}
          />
        </div>

        <div
          className="field"
          style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between" }}
        >
          <label className="flabel" style={{ margin: 0 }}>Compact tables</label>
          <button
            type="button"
            className={prefs.compactTables ? "toggle on" : "toggle"}
            aria-pressed={prefs.compactTables}
            aria-label="Toggle compact tables"
            onClick={() => toggle("compactTables")}
          />
        </div>
      </section>

      <div style={{ display: "flex", justifyContent: "flex-end" }}>
        <Btn variant="pri" onClick={save} disabled={pending}>
          {pending ? "Saving…" : "Save changes"}
        </Btn>
      </div>
    </div>
  );
}

/** SettingsClient — wraps the form in the ToastProvider; the layout passes the SSR theme. */
export function SettingsClient({ initialTheme }: { initialTheme: Theme }) {
  return (
    <ToastProvider>
      <SettingsForm initialTheme={initialTheme} />
    </ToastProvider>
  );
}
