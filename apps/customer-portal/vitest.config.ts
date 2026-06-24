import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";

// Two test projects so the security-spine tests run in node while the Wave-2 hook/component
// tests (useLiveLocations, markers, MapView, shell client) get a DOM. The node project mirrors
// admin-portal's config verbatim; the jsdom project is the Phase-9 addition (PATTERNS §Tests).
export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      // Mirror the tsconfig "@/*" path alias so tests import the same way app code does.
      "@": fileURLToPath(new URL("./", import.meta.url)),
    },
  },
  test: {
    globals: true,
    projects: [
      {
        extends: true,
        test: {
          name: "node",
          // The spine tests (lib/bff*.test.ts) exercise lib/bff.ts against a stubbed network
          // boundary — node env is sufficient (no DOM needed).
          environment: "node",
          include: ["lib/**/*.test.ts"],
          exclude: ["lib/**/*.dom.test.ts", "lib/**/*.test.tsx"],
        },
      },
      {
        extends: true,
        test: {
          name: "jsdom",
          // DOM env for the Wave-2 hook/component tests (*.test.tsx + *.dom.test.ts).
          environment: "jsdom",
          include: ["lib/**/*.dom.test.ts", "lib/**/*.test.tsx", "app/**/*.test.tsx"],
        },
      },
    ],
  },
});
