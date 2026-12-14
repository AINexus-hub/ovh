import { after, test } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const server = await createServer({
  configFile: false,
  optimizeDeps: { noDiscovery: true },
  root: fileURLToPath(new URL("..", import.meta.url)),
  resolve: { alias: { "@": fileURLToPath(new URL("../src", import.meta.url)) } },
  server: { middlewareMode: true, hmr: false },
  appType: "custom",
});
after(() => server.close());
const { serverMonitorDcs, vpsMonitorDcs, isLocalZone } = await server.ssrLoadModule("/src/lib/monitor-datacenters.ts");

test("US standard and Local Zone stock never leak across the two VPS-2 2027 plans", () => {
  assert.equal(isLocalZone("vps-2027-model2"), false);
  assert.equal(isLocalZone("vps-2027-model2.LZ"), true);
  assert.equal(isLocalZone("vps-2027-model2.LZ-eu"), true);
  const west = { datacenter: "US-WEST-OR", code: "us-west-hil", status: "available", linuxStatus: "available", windowsStatus: "available" };
  const den = { datacenter: "US-WEST-LZ-DEN", status: "out-of-stock", linuxStatus: "out-of-stock", windowsStatus: "out-of-stock" };
  const [standard] = vpsMonitorDcs([west.datacenter], [west], true, true);
  assert.equal(standard.available, true);
  assert.equal(standard.alias, "us-west-hil");
  assert.match(standard.location, /希尔斯伯勒/);
  const local = vpsMonitorDcs([den.datacenter], [west, den], true, true);
  assert.deepEqual(local.map((dc) => [dc.label, dc.available]), [[den.datacenter, false]]);
  assert.equal(vpsMonitorDcs([west.datacenter], [den], true, true)[0].available, undefined);
});

test("VPS preview follows the monitor OS filter and preserves unknown stock", () => {
  const row = { datacenter: "US-EAST-VA", status: "available", linuxStatus: "available", windowsStatus: "out-of-stock" };
  assert.equal(vpsMonitorDcs([], [row], false, true)[0].available, false);
  assert.equal(vpsMonitorDcs([], [row], true, true)[0].available, true);
  assert.equal(vpsMonitorDcs([], [row], true, false)[0].available, true);
  assert.equal(vpsMonitorDcs(["SGP"], [], true, true)[0].available, undefined);
});

test("VPS-4 Windows-only stock never turns Linux green, even with both selected", () => {
  const west = { datacenter: "US-WEST-OR", status: "available", linuxStatus: "out-of-stock", windowsStatus: "available" };
  const preview = (linux, windows, image = "", row = west) => vpsMonitorDcs([], [row], linux, windows, image)[0];
  assert.deepEqual(preview(true, true).systems, { Linux: false, Windows: true });
  assert.equal(preview(true, false).available, false);
  assert.equal(preview(false, true).available, true);
  assert.equal(preview(true, false, "", { ...west, linuxStatus: undefined }).available, undefined);
  assert.deepEqual(preview(true, true, "Windows Server 2025", { ...west, status: "out-of-stock" }).systems, { Linux: false, Windows: false });
  assert.deepEqual(preview(true, true, "Ubuntu 26.04", { ...west, status: "out-of-stock" }).systems, { Linux: false, Windows: true });
});

test("server subscription merges catalog and live stock, displaying aliases but submitting OVH codes", () => {
  const catalog = { datacenters: [{ datacenter: "sgp", availability: "unavailable" }, { datacenter: "gra", availability: "1H" }] };
  const rows = serverMonitorDcs(catalog, { sgp: "1H-high", ynm: "unavailable", future: "unknown" });
  const sgp = rows.find((dc) => dc.label === "SGP");
  assert.equal(sgp.location, "新加坡 · 新加坡");
  assert.equal(sgp.available, true);
  const mum = rows.find((dc) => dc.label === "MUM");
  assert.equal(mum.value, "ynm");
  assert.equal(mum.available, false);
  assert.equal(rows.find((dc) => dc.value === "gra").available, undefined);
  assert.equal(rows.find((dc) => dc.value === "future").available, undefined);
  assert.deepEqual(serverMonitorDcs(undefined, {}), []);
});
