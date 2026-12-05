// Starts the Go programs the browser tests run against and stops them again.
//
// The binaries are named by HVV_BROWSER_SERVICE (hvv-anzeiger) and
// HVV_BROWSER_FIXTURE (fixtureserver). global-setup.mjs builds them and sets
// the variables unless they are already set to prebuilt binaries.
import { spawn } from "node:child_process";
import { copyFile, mkdtemp, rm } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const repo = fileURLToPath(new URL("../", import.meta.url));

// A port that was free a moment ago on the loopback interface.
async function freePort() {
  const reservation = net.createServer();
  await new Promise((resolve) => reservation.listen(0, "127.0.0.1", resolve));
  const port = reservation.address().port;
  await new Promise((resolve) => reservation.close(resolve));
  return port;
}

// Starts the program named by the environment variable on a free port and
// resolves once it answers. The result has the base URL and a stop function.
async function start(variable, args) {
  const binary = process.env[variable];
  if (!binary) throw new Error(`${variable} is not set; global-setup.mjs should have built the program`);
  const port = await freePort();
  const child = spawn(binary, [...args, "--port", String(port)], { cwd: repo, windowsHide: true, stdio: "pipe" });
  let log = "";
  let ended = false;
  child.stderr.on("data", (data) => { log += data.toString(); });
  // A program that cannot be started reports "error" and never "exit".
  const exited = new Promise((resolve) => {
    child.on("exit", () => { ended = true; resolve(); });
    child.on("error", (error) => { ended = true; log += String(error); resolve(); });
  });
  const stop = async () => {
    child.kill();
    const killer = setTimeout(() => child.kill("SIGKILL"), 10000);
    await exited;
    clearTimeout(killer);
  };

  const base = `http://127.0.0.1:${port}`;
  const deadline = Date.now() + 15000;
  for (;;) {
    try {
      const response = await fetch(base + "/_healthz");
      if (response.status === 204) return { base, stop, log: () => log };
    } catch {
      // Not listening yet.
    }
    if (ended || Date.now() > deadline) {
      await stop();
      throw new Error(`${path.basename(binary)} did not start on ${base}:\n${log}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

// Starts "hvv-anzeiger serve" without Geofox credentials and without a web
// password. Its state lives in a temporary directory; config is the
// configuration file to serve, or undefined for a copy of the given fixture.
export async function startService({ config, fixture = "browser/fixtures/config-filtered.json" } = {}) {
  const state = await mkdtemp(path.join(os.tmpdir(), "hvv-browser-state-"));
  if (!config) {
    config = path.join(state, "config.json");
    await copyFile(path.join(repo, fixture), config);
  }
  const service = await start("HVV_BROWSER_SERVICE", [
    "serve", "--host", "127.0.0.1", "--config", config,
    "--credentials", path.join(state, "credentials.env"),
    "--station_cache", path.join(state, "stations.json"),
    "--departure_cache", path.join(state, "departures.json"),
    "--web_env", path.join(state, "web.env"),
  ]).catch(async (error) => {
    await rm(state, { recursive: true, force: true });
    throw error;
  });
  return {
    base: service.base,
    stop: async () => {
      await service.stop();
      await rm(state, { recursive: true, force: true });
    },
  };
}

// Starts the fixture server: the real web service with three deterministic
// departures, one delayed, one cancelled and one with over-long names.
export function startFixture() {
  return start("HVV_BROWSER_FIXTURE", []);
}
