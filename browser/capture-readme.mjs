// Takes the screenshots that README.md shows; run it from the repository root
// with "node browser/capture-readme.mjs".
//
// HVV_BROWSER_BASE_URL names the service, for example one started with
// "make serve PORT=18090 DATA=<throwaway directory>". There is no default: the
// script stores one backup and opens an import preview, which it cancels
// again, so it must run against a throwaway copy of the configuration and
// never against an installation in use. The settings page shows the Geofox
// application ID; take its picture from a service without credentials.
import { chromium } from "playwright";

const baseURL = process.env.HVV_BROWSER_BASE_URL;
if (!baseURL) {
  console.error("Set HVV_BROWSER_BASE_URL to a throwaway service, for example http://127.0.0.1:18090");
  process.exit(1);
}
const browser = await chromium.launch({ headless: true });
const page = await browser.newPage({
  colorScheme: "dark",
  viewport: { width: 1440, height: 1000 },
});

await page.goto(baseURL + "/");
await page.screenshot({ path: "docs/web-dashboard.png", fullPage: true });

await page.goto(baseURL + "/settings");
await page.screenshot({ path: "docs/web-settings.png", fullPage: true });
await page
  .locator("section.card", { hasText: "Haltestellen und Linien" })
  .screenshot({ path: "docs/web-stations.png" });

await page.goto(baseURL + "/diagnostics");
await page.screenshot({ path: "docs/health-diagnostics.png", fullPage: true });

await page.setViewportSize({ width: 1280, height: 900 });
await page.goto(baseURL + "/config-backup");
await page.getByRole("button", { name: "Jetzt Sicherung anlegen" }).click();
await page.getByRole("button", { name: "Wiederherstellung prüfen" }).first().waitFor();
await page.screenshot({ path: "docs/config-backup.png", fullPage: true });

// An export with two changed settings makes the preview show a difference.
const exported = await (await page.request.get(baseURL + "/config/export")).json();
exported.config.api.refresh_seconds += 15;
exported.config.night_shutdown.enabled = !exported.config.night_shutdown.enabled;
await page.locator("#config-file").setInputFiles({
  name: "hvv-sicherung.json",
  mimeType: "application/json",
  buffer: Buffer.from(JSON.stringify(exported)),
});
await page.getByRole("button", { name: "Import prüfen" }).click();
await page.getByRole("heading", { name: "Änderungen prüfen" }).waitFor();
await page.screenshot({ path: "docs/config-preview.png", fullPage: true });
await page.getByRole("button", { name: "Abbrechen", exact: true }).click();

await browser.close();
