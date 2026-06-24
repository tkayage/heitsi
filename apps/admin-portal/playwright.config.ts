import { defineConfig, devices } from "@playwright/test";

// E2E config for the login-redirect / session check and the deferred true-HTTP concurrent-SSR
// no-leak variant (the belt-and-suspenders proof beyond the lib-level concurrency test).
// These specs run against a live portal + Zitadel and are gated to the manual VALIDATION step.
export default defineConfig({
  testDir: "./tests/e2e",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: "list",
  use: {
    baseURL: process.env.AUTH_URL ?? "http://localhost:3000",
    trace: "on-first-retry",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
  ],
});
