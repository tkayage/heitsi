import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      // Mirror the tsconfig "@/*" path alias so tests import the same way app code does.
      "@": fileURLToPath(new URL("./", import.meta.url)),
    },
  },
  test: {
    // The ADMIN-06 spine tests exercise lib/bff.ts against a stubbed network boundary —
    // node env is sufficient (no DOM needed). jsdom is installed for future component tests.
    environment: "node",
    globals: true,
    include: ["lib/**/*.test.ts", "lib/**/*.test.tsx"],
  },
});
