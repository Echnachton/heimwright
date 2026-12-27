import { defineConfig } from "@playwright/test";

// Needs `make dev-oidc` and a running server: see README.md.
export default defineConfig({
  testDir: "e2e", timeout: 40_000, retries: 0,
  use: { baseURL: "http://localhost:8080", channel: process.env["PW_CHANNEL"], screenshot: "only-on-failure" },
  outputDir: "../node_modules/.cache/playwright",
});
