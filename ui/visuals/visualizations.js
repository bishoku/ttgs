import Graph from "graphology";
import Sigma from "sigma";
import { EdgeArrowProgram } from "sigma/rendering";
import Layout from "graphology-layout-forceatlas2/worker";
import * as echarts from "echarts/core";
import { BarChart, LineChart } from "echarts/charts";
import {
  GridComponent,
  LegendComponent,
  TooltipComponent,
} from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";

echarts.use([
  BarChart,
  LineChart,
  GridComponent,
  LegendComponent,
  TooltipComponent,
  CanvasRenderer,
]);

const round2 = (v) => (Number.isFinite(v) ? Math.round(v * 100) / 100 : 0);

export function topology(el, edges, key, select, impacts = []) {
  const graph = new Graph({
    type: "directed",
    multi: true,
    allowSelfLoops: true,
  });
  const impactByEdge = new Map();
  const impactedNodes = new Set();
  for (const imp of impacts || []) {
    if (imp.AdditionalMS) {
      impactByEdge.set(`${imp.Source}\0${imp.Target}`, imp.AdditionalMS);
      impactedNodes.add(imp.Source);
      impactedNodes.add(imp.Target);
    }
  }
  const unique = new Set();
  const degree = new Map();
  for (const edge of edges) {
    unique.add(edge.Source);
    unique.add(edge.Target);
    degree.set(edge.Source, (degree.get(edge.Source) || 0) + edge.Count);
    degree.set(edge.Target, (degree.get(edge.Target) || 0) + edge.Count);
  }
  const maxDeg = Math.max(1, ...degree.values());
  const names = [...unique].sort();
  const cache = "ttgs-layout-v1/" + key;
  let stored = {};
  try {
    stored = JSON.parse(localStorage.getItem(cache)) || {};
  } catch {}
  names.forEach((id, i) => {
    const p = stored[id],
      angle = i * 2.3999632,
      r = Math.sqrt(i + 1);
    const hot = impactedNodes.has(id);
    const weight = Math.log1p(degree.get(id) || 1) / Math.log1p(maxDeg);
    const baseSize = 5 + Math.round(weight * 5);
    graph.addNode(id, {
      x: p?.x ?? r * Math.cos(angle),
      y: p?.y ?? r * Math.sin(angle),
      size: hot ? Math.max(8, baseSize + 2) : baseSize,
      label: id.split("/").filter(Boolean).at(-1),
      color: hot
        ? "#e11d48"
        : id.startsWith("db/")
          ? "#d97706"
          : "#0d9488",
    });
  });
  edges.forEach((e) => {
    const addMS = impactByEdge.get(`${e.Source}\0${e.Target}`) || 0;
    graph.addDirectedEdge(e.Source, e.Target, {
      size: addMS !== 0 ? 2.2 : 0.85,
      type: "arrow",
      color: addMS > 0 ? "#e11d48" : addMS < 0 ? "#059669" : "#94a3b8",
      weight: Math.log1p(e.Count),
    });
  });
  const view = new Sigma(graph, el, {
    edgeProgramClasses: { arrow: EdgeArrowProgram },
    defaultEdgeType: "arrow",
    hideEdgesOnMove: true,
    renderEdgeLabels: false,
    labelDensity: 0.65,
    labelFont: "Inter, system-ui, sans-serif",
    labelColor: { color: "#0f172a" },
    labelWeight: "600",
  });
  view.on("clickNode", (e) => select(e.node));
  let layout, timer;
  if (names.length > 1 && names.some((n) => !stored[n])) {
    layout = new Layout(graph, {
      settings: { barnesHutOptimize: true, gravity: 1, slowDown: 5 },
    });
    layout.start();
    timer = setTimeout(
      () => {
        layout.kill();
        layout = null;
        const coordinates = {};
        graph.forEachNode((n, p) => (coordinates[n] = { x: p.x, y: p.y }));
        try {
          localStorage.setItem(cache, JSON.stringify(coordinates));
        } catch {}
      },
      Math.min(12000, 1200 + names.length * 4),
    );
  }
  return () => {
    clearTimeout(timer);
    layout?.kill();
    view.kill();
  };
}

export async function dagLayout(nodes, customEdges = null) {
  const { default: ELK } = await import("elkjs/lib/elk.bundled.js");
  const elk = new ELK();
  const children = nodes.map((n, i) => ({
    id: String(i),
    width: n.width || 110,
    height: n.height || 34,
  }));
  const edges = customEdges
    ? customEdges.map((e) => ({
        id: e.id,
        sources: e.sources,
        targets: e.targets,
      }))
    : nodes.flatMap((n, i) =>
        (n.Pred || []).map((p) => ({
          id: p + "-" + i,
          sources: [String(p)],
          targets: [String(i)],
        })),
      );
  return elk.layout({
    id: "trace",
    layoutOptions: {
      "elk.algorithm": "layered",
      "elk.direction": "RIGHT",
      "elk.edgeRouting": "ORTHOGONAL",
      "elk.spacing.nodeNode": "18",
      "elk.layered.spacing.nodeNodeBetweenLayers": "44",
      "elk.layered.spacing.edgeNodeBetweenLayers": "20",
    },
    children,
    edges,
  });
}

export function distribution(el, s) {
  const chart = echarts.init(el);
  const hasMean = Number.isFinite(s.BaselineMean) && Number.isFinite(s.SimulatedMean);
  const qs = [
    ...(hasMean ? ["Ortalama"] : []),
    "P50",
    "P90",
    "P95",
    ...(s.Baseline.P99 == null ? [] : ["P99"]),
  ];
  const pick = (kind, q) => {
    if (q === "Ortalama") {
      if (kind === "Baseline") return round2(s.BaselineMean);
      if (kind === "Simulated") return round2(s.SimulatedMean);
      return round2(s.MeanDelta);
    }
    return round2(s[kind][q]);
  };
  const colors = ["#94a3b8", "#0d9488", "#ea580c"];
  chart.setOption({
    color: colors,
    tooltip: {
      trigger: "axis",
      axisPointer: { type: "shadow" },
      backgroundColor: "#0f172a",
      borderColor: "#1e293b",
      textStyle: { color: "#f8fafc", fontSize: 12 },
      valueFormatter: (v) => `${v} ms`,
    },
    legend: { top: 0, textStyle: { color: "#475569", fontSize: 12 } },
    grid: { left: 56, right: 16, top: 36, bottom: 26 },
    xAxis: {
      type: "category",
      data: qs,
      axisLine: { lineStyle: { color: "#cbd5e1" } },
      axisLabel: { color: "#334155", fontWeight: 600 },
    },
    yAxis: {
      type: "value",
      name: "ms",
      splitLine: { lineStyle: { color: "#e2e8f0", type: "dashed" } },
      axisLabel: { color: "#64748b" },
    },
    series: ["Baseline", "Simulated", "Delta"].map((k, i) => ({
      name: ["Mevcut (Baseline)", "Senaryo", "Ek gecikme"][i],
      type: "bar",
      barMaxWidth: 26,
      itemStyle: { borderRadius: [4, 4, 0, 0] },
      data: qs.map((q) => pick(k, q)),
    })),
  });
  const ob = new ResizeObserver(() => chart.resize());
  ob.observe(el);
  return () => {
    ob.disconnect();
    chart.dispose();
  };
}

export function endpointImpactChart(el, endpoints, onSelectTrace) {
  const chart = echarts.init(el);
  const ranked = [...(endpoints || [])]
    .sort((a, b) => {
      const da = Math.max(Math.abs(a.Stats.P95Change), Math.abs(a.Stats.MeanDelta));
      const db = Math.max(Math.abs(b.Stats.P95Change), Math.abs(b.Stats.MeanDelta));
      if (db !== da) return db - da;
      return b.Stats.Simulated.P95 - a.Stats.Simulated.P95;
    })
    .slice(0, 10)
    .reverse();

  const labels = ranked.map((e) => {
    const parts = e.Name.split(" · ");
    const svc = parts[0]?.split("/").filter(Boolean).at(-1) || "";
    const route = parts[1] || e.Name;
    const shortLabel = `${svc} · ${route}`;
    return shortLabel.length > 34 ? shortLabel.slice(0, 33) + "…" : shortLabel;
  });

  chart.setOption({
    tooltip: {
      trigger: "axis",
      axisPointer: { type: "shadow" },
      formatter: (params) => {
        const idx = params?.[0]?.dataIndex ?? 0;
        const item = ranked[idx];
        if (!item) return "";
        const s = item.Stats;
        const sign = s.P95Change > 0 ? "+" : "";
        return (
          `<strong>${item.Name}</strong><br/>` +
          `Mevcut P95: <b>${round2(s.Baseline.P95)} ms</b><br/>` +
          `Senaryo P95: <b>${round2(s.Simulated.P95)} ms</b> (${sign}${round2(s.P95Change)} ms)<br/>` +
          `Ortalama artış: <b>${s.MeanDelta > 0 ? "+" : ""}${round2(s.MeanDelta)} ms</b><br/>` +
          `<small>Trace’i açmak için çubuğa tıklayın</small>`
        );
      },
    },
    legend: { top: 0 },
    grid: { left: 170, right: 24, top: 34, bottom: 24 },
    xAxis: { type: "value", name: "ms" },
    yAxis: {
      type: "category",
      data: labels,
      axisLabel: { fontSize: 11 },
    },
    series: [
      {
        name: "Mevcut P95 (ms)",
        type: "bar",
        stack: "p95",
        barMaxWidth: 20,
        itemStyle: { color: "#94a3b8" },
        data: ranked.map((e) =>
          round2(
            e.Stats.P95Change < 0
              ? e.Stats.Simulated.P95
              : e.Stats.Baseline.P95,
          ),
        ),
      },
      {
        name: "ΔP95 (ms)",
        type: "bar",
        stack: "p95",
        barMaxWidth: 20,
        data: ranked.map((e) => ({
          value: round2(Math.abs(e.Stats.P95Change)),
          itemStyle: {
            color: e.Stats.P95Change < 0 ? "#0e6b3f" : "#d95f18",
          },
        })),
      },
    ],
  });

  chart.on("click", (params) => {
    const item = ranked[params.dataIndex];
    if (item?.Stats?.Example && onSelectTrace) {
      onSelectTrace(item.Stats.Example, item.Name);
    }
  });

  const ob = new ResizeObserver(() => chart.resize());
  ob.observe(el);
  return () => {
    ob.disconnect();
    chart.dispose();
  };
}

export function colocationCurveChart(el, steps, recommendedStep) {
  const chart = echarts.init(el);
  const list = steps || [];
  chart.setOption({
    tooltip: { trigger: "axis", axisPointer: { type: "cross" } },
    legend: { top: 0 },
    grid: { left: 56, right: 64, top: 36, bottom: 28 },
    xAxis: {
      type: "category",
      data: list.map((s) => `Adım #${s.Step}`),
    },
    yAxis: [
      { type: "value", name: "Ek gecikme (ms)" },
      { type: "value", name: "DC geçiş çağrısı" },
    ],
    series: [
      {
        name: "Genel ΔP95 (ms)",
        type: "bar",
        barMaxWidth: 22,
        data: list.map((s) => ({
          value: round2(s.Stats.P95Change),
          itemStyle: {
            color: s.Step === recommendedStep ? "#08716a" : "#d95f18",
          },
        })),
      },
      {
        name: "En kötü uç ΔP95 (ms)",
        type: "bar",
        barMaxWidth: 22,
        itemStyle: { color: "#dc2626" },
        data: list.map((s) => round2(s.WorstEndpointP95 ?? s.Stats.P95Change)),
      },
      {
        name: "Ortalama artış (ms)",
        type: "bar",
        barMaxWidth: 26,
        itemStyle: { color: "#eab308" },
        data: list.map((s) => round2(s.Stats.MeanDelta)),
      },
      {
        name: "DC geçiş çağrısı",
        type: "line",
        yAxisIndex: 1,
        symbolSize: 7,
        lineStyle: { color: "#1e293b", width: 2 },
        itemStyle: { color: "#1e293b" },
        data: list.map((s) => s.CrossDCCalls),
      },
    ],
  });
  const ob = new ResizeObserver(() => chart.resize());
  ob.observe(el);
  return () => {
    ob.disconnect();
    chart.dispose();
  };
}
