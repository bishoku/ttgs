import Graph from "graphology";
import Sigma from "sigma";
import { EdgeArrowProgram } from "sigma/rendering";
import Layout from "graphology-layout-forceatlas2/worker";
import * as echarts from "echarts/core";
import { BarChart } from "echarts/charts";
import {
  GridComponent,
  LegendComponent,
  TooltipComponent,
} from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";

echarts.use([
  BarChart,
  GridComponent,
  LegendComponent,
  TooltipComponent,
  CanvasRenderer,
]);
export function topology(el, edges, key, select) {
  const graph = new Graph({
    type: "directed",
    multi: true,
    allowSelfLoops: true,
  });
  const unique = new Set();
  for (const edge of edges) {
    unique.add(edge.Source);
    unique.add(edge.Target);
  }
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
    graph.addNode(id, {
      x: p?.x ?? r * Math.cos(angle),
      y: p?.y ?? r * Math.sin(angle),
      size: 5,
      label: id.split("/").filter(Boolean).at(-1),
      color: id.startsWith("db/") ? "#bd7d36" : "#14817c",
    });
  });
  edges.forEach((e) =>
    graph.addDirectedEdge(e.Source, e.Target, {
      size: 0.6,
      type: "arrow",
      color: "#a5bfbe",
      weight: Math.log1p(e.Count),
    }),
  );
  const view = new Sigma(graph, el, {
    edgeProgramClasses: { arrow: EdgeArrowProgram },
    defaultEdgeType: "arrow",
    hideEdgesOnMove: true,
    renderEdgeLabels: false,
    labelDensity: 0.5,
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
  const qs = ["P50", "P90", "P95", ...(s.Baseline.P99 == null ? [] : ["P99"])];
  chart.setOption({
    tooltip: { trigger: "axis" },
    legend: {},
    grid: { left: 60, right: 16, bottom: 30 },
    xAxis: { type: "category", data: qs },
    yAxis: { type: "value", name: "ms" },
    series: ["Baseline", "Simulated", "Delta"].map((k, i) => ({
      name: ["Baseline", "Senaryo", "İstek artışı"][i],
      type: "bar",
      data: qs.map((q) => s[k][q]),
    })),
  });
  const ob = new ResizeObserver(() => chart.resize());
  ob.observe(el);
  return () => {
    ob.disconnect();
    chart.dispose();
  };
}
