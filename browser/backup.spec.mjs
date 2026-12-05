import { expect, test } from "@playwright/test";
import { copyFile, mkdir, readFile } from "node:fs/promises";
import path from "node:path";
import { repo, startService } from "./service.mjs";

test("configuration export, preview, cancel, import and restore work end to end", async ({ page }, testInfo) => {
  // A separate service and configuration keep other UI tests read-only.
  const config = testInfo.outputPath("config.json");
  await mkdir(path.dirname(config), { recursive: true });
  await copyFile(path.join(repo, "browser/fixtures/config-filtered.json"), config);
  const service = await startService({ config });
  const base = service.base;
  try {
    await page.goto(base + "/settings");
    await page.getByRole("link", { name: "Sicherung & Wiederherstellung" }).click();
    await expect(page.getByRole("heading", { name: "Sicherung & Wiederherstellung" })).toBeVisible();
    const downloaded = page.waitForEvent("download");
    await page.getByRole("link", { name: "Redigierte Konfiguration herunterladen" }).click();
    const download = await downloaded;
    const envelope = JSON.parse(await readFile(await download.path(), "utf8"));
    expect(envelope).toMatchObject({ format: "hvv-anzeiger-config", schema_version: 2 });
    const oldRefresh = envelope.config.api.refresh_seconds;
    envelope.config.api.refresh_seconds = oldRefresh + 15;
    const input = { name: "hvv-sicherung.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(envelope)) };
    await page.locator("#config-file").setInputFiles(input);
    await page.getByRole("button", { name: "Import prüfen" }).click();
    await expect(page.getByRole("heading", { name: "Änderungen prüfen" })).toBeVisible();
    await expect(page.getByRole("table")).toContainText("Abfrageabstand (Sekunden)");
    expect(JSON.parse(await readFile(config, "utf8")).api.refresh_seconds).toBe(oldRefresh);
    await page.getByRole("button", { name: "Abbrechen", exact: true }).click();
    expect(JSON.parse(await readFile(config, "utf8")).api.refresh_seconds).toBe(oldRefresh);
    await page.locator("#config-file").setInputFiles(input);
    await Promise.all([
      page.waitForURL("**/config/preview"),
      page.getByRole("button", { name: "Import prüfen" }).click(),
    ]);
    await page.setViewportSize({ width: 390, height: 844 });
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await page.getByRole("button", { name: "Änderungen anwenden" }).click();
    await expect(page.getByRole("heading", { name: "Änderungen prüfen" })).toBeVisible();
    await page.getByRole("checkbox").check();
    await page.getByRole("button", { name: "Änderungen anwenden" }).click();
    await expect(page.getByText("Gespeichert. Die laufende Anwendung übernimmt")).toBeVisible();
    expect(JSON.parse(await readFile(config, "utf8")).api.refresh_seconds).toBe(envelope.config.api.refresh_seconds);
    await page.getByRole("button", { name: "Wiederherstellung prüfen" }).first().click();
    await page.getByRole("checkbox").check();
    await page.getByRole("button", { name: "Änderungen anwenden" }).click();
    expect(JSON.parse(await readFile(config, "utf8")).api.refresh_seconds).toBe(oldRefresh);
    await expect(page.getByRole("button", { name: "Wiederherstellung prüfen" })).toHaveCount(2);
  } finally {
    await service.stop();
  }
});
