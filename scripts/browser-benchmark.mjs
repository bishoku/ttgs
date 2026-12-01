import { decodeIndex } from "../ui/src/indexWire.js";
import fs from "node:fs";
import { execFileSync } from "node:child_process";
import { createRequire } from "node:module";
import os from "node:os";
const puppeteer = createRequire(import.meta.url)("puppeteer-core");
const [url, output, mode = "isolated"] = process.argv.slice(2);
if (
  !url ||
  !output ||
  !process.env.CHROME_BIN ||
  !["isolated", "combined"].includes(mode)
)
  throw Error(
    "Usage: CHROME_BIN=<executable> node scripts/browser-benchmark.mjs <fixture-url> <output.json> [isolated|combined]",
  );
const launch = () =>
  puppeteer.launch({
    executablePath: process.env.CHROME_BIN,
    headless: false,
    pipe: true,
    defaultViewport: { width: 1920, height: 1080, deviceScaleFactor: 1 },
    args: [
      "--window-size=1920,1200",
      "--disable-background-timer-throttling",
      "--no-first-run",
    ],
  });
const fixtureId = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
const jobs = await (await fetch(new URL("/api/jobs", url))).json();
if (jobs.length !== 1 || jobs[0].ID !== fixtureId)
  throw Error("Use an isolated topologybench fixture");
let browser = await launch();
const report = {
  version: await browser.version(),
  viewport: [1920, 1080],
  opens: [],
  selections: [],
  api: [],
  fps: {},
  peak_renderer_rss_bytes: 0,
  api_mode: mode,
};
let browserSession = await browser.target().createCDPSession();
const { gpu } = await browserSession.send("SystemInfo.getInfo");
report.gpu = gpu.devices.map((d) => d.deviceString);
report.webgl = gpu.featureStatus.webgl;
let busy = false,
  phase = "launch";
report.memory_by_phase = {};
async function memory() {
  if (busy) return;
  busy = true;
  try {
    const { processInfo } = await browserSession.send(
      "SystemInfo.getProcessInfo",
    );
    const pids = processInfo
      .filter((p) => p.type === "renderer")
      .map((p) => p.id);
    if (pids.length) {
      const vals = execFileSync("ps", ["-o", "rss=", "-p", pids.join(",")], {
        encoding: "utf8",
      })
        .trim()
        .split(/\s+/)
        .map(Number);
      report.rss_samples[phase] = (report.rss_samples[phase] || 0) + 1;
      report.memory_by_phase[phase] = Math.max(
        report.memory_by_phase[phase] || 0,
        1024 * Math.max(...vals),
      );
      report.peak_renderer_rss_bytes = Math.max(
        report.peak_renderer_rss_bytes,
        1024 * Math.max(...vals),
      );
    }
  } catch (error) {
    report.last_sampler_error = error.message;
  } finally {
    busy = false;
  }
}
const timer = setInterval(memory, 200);
report.host = {
  cpu: os.cpus()[0].model,
  ram_bytes: os.totalmem(),
  platform: os.platform(),
};
report.rss_sampling_ms = 200;
report.rss_samples = {};
try {
  let [page] = await browser.pages();
  report.ui_index_requests = 0;
  const countIndexRequest = (request) => {
    if (new URL(request.url()).pathname.endsWith("/index"))
      report.ui_index_requests++;
  };
  page.on("request", countIndexRequest);
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  const cdp = await page.createCDPSession();
  for (let i = 0; i < 5; i++) {
    await cdp.send("Storage.clearDataForOrigin", {
      origin: url,
      storageTypes: "all",
    });
    await cdp.send("Network.clearBrowserCache");
    for (const mode of ["cold", "warm"]) {
      phase = mode + i;
      await page.goto(url, { waitUntil: "domcontentloaded" });
      await page.waitForSelector("nav button");
      await page.evaluate(() =>
        [...document.querySelectorAll("button")]
          .find((b) => b.textContent === "Topoloji")
          .click(),
      );
      await page.waitForSelector("canvas.sigma-mouse", { timeout: 25000 });
      const ready = await page.evaluate(
        () =>
          new Promise((r) =>
            requestAnimationFrame(() =>
              requestAnimationFrame(() => r(performance.now())),
            ),
          ),
      );
      await page.waitForFunction(
        () =>
          Object.keys(localStorage).some((k) => k.startsWith("ttgs-layout")),
        { timeout: 40000 },
      );
      const layoutTime = await page.evaluate(() => performance.now());
      const dimensions = await page.evaluate(() => {
        const services = [...document.querySelectorAll("label")]
          .find((label) => label.textContent.includes("Servis veya DB"))
          .querySelector("select");
        const edgeCount = [...document.querySelectorAll("section p")]
          .map((p) => p.textContent.match(/^(\d+) yönlü kenar/))
          .find(Boolean);
        return {
          nodes: services.options.length - 1,
          edges: Number(edgeCount?.[1]),
        };
      });
      if (dimensions.nodes !== 2000 || dimensions.edges !== 50000)
        throw Error("Unexpected topology dimensions");
      report.opens.push({
        mode,
        ready_ms: ready,
        layout_available_ms: layoutTime,
        ...dimensions,
      });
    }
  }
  phase = "selections";
  report.selections = await page.evaluate(async () => {
    const select = [...document.querySelectorAll("label")]
      .find((x) => x.textContent.includes("Servis veya DB"))
      .querySelector("select");
    const out = [];
    const frame = () => new Promise((r) => requestAnimationFrame(r));
    for (let i = 0; i < 100; i++) {
      const id = select.options[i % 2 === 0 ? 1 : 2 + Math.floor(i / 2)].value,
        short = id.split("/").pop();
      const start = performance.now();
      select.value = id;
      select.dispatchEvent(new Event("change", { bubbles: true }));
      for (;;) {
        await frame();
        const rows = [...document.querySelectorAll("section .scroll tbody tr")];
        if (
          rows.length &&
          rows.every((row) =>
            [...row.querySelectorAll("button")].some(
              (b) => b.textContent === short,
            ),
          )
        )
          break;
        if (performance.now() - start > 4000)
          throw Error("selection timeout " + short);
      }
      await frame();
      const entry = performance
        .getEntriesByType("resource")
        .findLast((e) =>
          e.name.endsWith("/neighbors?service=" + encodeURIComponent(id)),
        );
      out.push({
        service: id,
        detail_ms: performance.now() - start,
        query_ms: entry.duration,
        visible_edges: document.querySelectorAll("section .scroll tbody tr")
          .length,
      });
    }
    return out;
  });
  async function pan(view) {
    phase = view;
    const box = await page.$eval(".sigma-mouse", (el) => {
      el.scrollIntoView({ block: "center" });
      const b = el.getBoundingClientRect();
      return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
    });
    const frames = page.evaluate(
      () =>
        new Promise((resolve) => {
          let start = performance.now(),
            last = start,
            n = 0;
          const samples = [];
          function frame(t) {
            n++;
            if (t - last >= 1000) {
              samples.push((n * 1000) / (t - last));
              last = t;
              n = 0;
            }
            if (samples.length === 30) resolve(samples);
            else requestAnimationFrame(frame);
          }
          requestAnimationFrame(frame);
        }),
    );
    const start = Date.now();
    let i = 0;
    while (Date.now() - start < 31500) {
      await page.mouse.move(box.x, box.y);
      await page.mouse.down();
      await page.mouse.move(box.x + (i % 2 ? 36 : -36), box.y + 8, {
        steps: 4,
      });
      await page.mouse.up();
      await page.mouse.wheel({ deltaY: i++ % 2 ? 60 : -60 });
      await new Promise((r) => setTimeout(r, 70));
    }
    report.fps[view] = await frames;
  }
  await page.evaluate(() => {
    const sel = [...document.querySelectorAll("label")]
      .find((x) => x.textContent.includes("Servis veya DB"))
      .querySelector("select");
    sel.selectedIndex = 0;
    sel.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await pan("overview");
  phase = "cluster_layout";
  await page.evaluate(() => {
    const label = [...document.querySelectorAll("label")].find((x) =>
      x.textContent.startsWith("Küme"),
    );
    const sel = label.querySelector("select");
    sel.value = "bench/team-00";
    sel.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await page.waitForFunction(
    () => Object.keys(localStorage).some((k) => k.includes("bench/team-00")),
    { timeout: 40000 },
  );
  await page.evaluate(() => {
    const sel = [...document.querySelectorAll("label")]
      .find((x) => x.textContent.includes("Servis veya DB"))
      .querySelector("select");
    sel.selectedIndex = 1;
    sel.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await page.waitForSelector('canvas[aria-label="Yönlü servis grafiği"]');
  report.dense_counts = await page.evaluate(() =>
    [...document.querySelectorAll("p")]
      .map((x) => x.textContent)
      .filter((s) => s.includes("yönlü kenar")),
  );
  report.dense_nodes = await page.evaluate(
    () =>
      Object.keys(
        JSON.parse(
          localStorage.getItem(
            Object.keys(localStorage).find((k) => k.includes("bench/team-00")),
          ),
        ),
      ).length,
  );
  await pan("dense_cluster_with_hub");
  page.off("request", countIndexRequest);
  report.workers_after_layout = page.workers().length;
  report.topology_scripts = await page.evaluate(() =>
    performance
      .getEntriesByType("resource")
      .filter((entry) => new URL(entry.name).pathname.endsWith(".js"))
      .map((entry) => ({
        path: new URL(entry.name).pathname,
        bytes: entry.decodedBodySize,
      })),
  );
  if (pageErrors.length) throw Error(pageErrors.join("\n"));
  await memory();
  clearInterval(timer);
  if (mode === "isolated") {
    await browser.close();
    browser = await launch();
    browserSession = await browser.target().createCDPSession();
    [page] = await browser.pages();
    await page.goto(url + "/health");
  }
  phase = mode + "_index_requests";
  await page.addScriptTag({
    content: "globalThis.decodeBenchmarkIndex = " + decodeIndex.toString(),
  });
  report.index_format = "compact-v1";
  const apiTimer = setInterval(memory, 200);
  try {
    report.api = await page.evaluate(async () => {
      const samples = [];
      for (let i = 0; i < 100; i++) {
        const start = performance.now();
        const response = await fetch(
          "/api/jobs/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/index?format=compact-v1",
        );
        const index = globalThis.decodeBenchmarkIndex(await response.json());
        if (!response.ok || index.Edges.length !== 50000)
          throw Error("Invalid benchmark index");
        samples.push(performance.now() - start);
      }
      return samples;
    });
    await memory();
  } finally {
    clearInterval(apiTimer);
  }
} finally {
  clearInterval(timer);
  await browser.close();
}

if (
  !report.memory_by_phase.overview ||
  !report.memory_by_phase[mode + "_index_requests"]
)
  throw Error("Missing renderer memory samples");
fs.writeFileSync(output, JSON.stringify(report, null, 2) + "\n");
