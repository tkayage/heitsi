import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// Vitest config for the shared UI kit. jsdom + @testing-library render the prop-driven
// primitives and assert they emit the canonical .hs classes (the reusability proof).
export default defineConfig({
  plugins: [react()],
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./vitest.setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
