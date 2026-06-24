// tests/e2e/auth.spec.ts — ADMIN-01 login redirect / session E2E.
//
// Gated to the manual VALIDATION step: it requires a running portal + live Zitadel (the real-token
// audience check is a manual VALIDATION.md item, Open Q3). Skipped unless RUN_E2E=1 is set, so the
// default `pnpm test` / CI run never blocks on a live IdP. The library-level concurrency test
// (lib/bff.concurrency.test.ts) is the automated gating proof for ADMIN-06; this is belt-and-suspenders.
import { test, expect } from "@playwright/test";

const RUN = process.env.RUN_E2E === "1";

test.describe("admin-portal auth (ADMIN-01)", () => {
  test.skip(!RUN, "requires a running portal + live Zitadel (manual VALIDATION gate)");

  test("unauthenticated visit redirects to the OIDC sign-in flow", async ({ page }) => {
    const res = await page.goto("/");
    // middleware redirects unauthenticated users into /api/auth/signin → Zitadel.
    expect(res).toBeTruthy();
    await expect(page).toHaveURL(/\/api\/auth\/signin|\/oauth|zitadel/i);
  });

  test("a signed-in session can reach the dashboard", async ({ page }) => {
    // Placeholder for the live-IdP flow: log in via Zitadel, then assert the dashboard renders.
    // Implemented during the manual VALIDATION pass once the portal Zitadel client exists.
    test.fixme(true, "implement against live Zitadel during VALIDATION");
    await page.goto("/");
  });
});
