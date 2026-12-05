// Builds the two Go programs the browser tests run against, once per test run.
//
// HVV_BROWSER_SERVICE and HVV_BROWSER_FIXTURE may name prebuilt binaries of
// ./cmd/hvv-anzeiger and ./browser/fixtureserver; a program whose variable is
// set is not built. Building needs the Go toolchain on the PATH.
//
// The programs are built instead of started with "go run", because "go run"
// does not pass a termination signal on to the program and would leave it
// running after the tests.
import { execFileSync } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const programs = [
  { variable: "HVV_BROWSER_SERVICE", name: "hvv-anzeiger", pkg: "./cmd/hvv-anzeiger" },
  { variable: "HVV_BROWSER_FIXTURE", name: "fixtureserver", pkg: "./browser/fixtureserver" },
];

export default async function globalSetup() {
  const missing = programs.filter((program) => !process.env[program.variable]);
  if (missing.length === 0) return undefined;
  const repo = fileURLToPath(new URL("../", import.meta.url));
  const dir = await mkdtemp(path.join(os.tmpdir(), "hvv-browser-"));
  const suffix = process.platform === "win32" ? ".exe" : "";
  for (const program of missing) {
    const binary = path.join(dir, program.name + suffix);
    execFileSync("go", ["build", "-o", binary, program.pkg], { cwd: repo, stdio: "inherit" });
    // Workers inherit the environment of the process that ran the setup.
    process.env[program.variable] = binary;
  }
  return async () => {
    await rm(dir, { recursive: true, force: true });
  };
}
