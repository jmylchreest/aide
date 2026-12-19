import { configDefaults, defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    // The dashboard, Node recording suites and Bun evaluation fixtures have separate runners.
    exclude: [
      ...configDefaults.exclude,
      "dist/**",
      "aide-web/**",
      "scripts/demostage/**",
      "scripts/hello-aide/**",
      ".aide/**",
      "scripts/retrieval-quality/outcomes-v*/**",
    ],
  },
});
