import { defineConfig, devices } from "@playwright/test";

// The specs start the Go programs themselves, see service.mjs. Set
// HVV_BROWSER_BASE_URL to run smoke.spec.mjs against a service that is
// already running instead.
export default defineConfig({
  testDir: ".",
  globalSetup: "./global-setup.mjs",
  testMatch: ["smoke.spec.mjs", "backup.spec.mjs", "kiosk.spec.mjs"],
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  reporter: [["line"], ["html", { open: "never" }]],
  snapshotPathTemplate: "{testDir}/snapshots/{arg}{ext}",
  use: {
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"], colorScheme: "dark" },
    },
  ],
});
