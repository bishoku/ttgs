import React, { useEffect, useMemo, useRef, useState } from "react";
import { buildLogicalDag, computeBaselineReplay } from "./dagModel";
import { ms } from "./client";

let loading;
function modules() {
  return (loading ||= import(
    /* @vite-ignore */ new URL("/visualizations.js", location.origin).href
  ));
}

export function Network({ edges, id, onSelect, impacts = [] }) {
  const el = useRef(null),
    [status, F] = useState("");
  useEffect(() => {
    let live = true,
      stop;
    modules()
      .then((m) => {
        if (live && edges.length)
          stop = m.topology(el.current, edges, id, onSelect, impacts);
      })
      .catch(
        () =>
          live &&
          F(
            "WebGL görünümü kullanılamıyor. Yönlü komşuluk aşağıda kullanılabilir.",
          ),
      );
    return () => {
      live = false;
      stop?.();
    };
  }, [edges, id, onSelect, impacts]);
  return status ? (
    <p>{status}</p>
  ) : (
    <div ref={el} style={{ height: 340, position: "relative" }} />
  );
}

export function Chart({ stats }) {
  const el = useRef(null),
    [ok, F] = useState(true);
  useEffect(() => {
    let live = true,
      stop;
    modules()
      .then((m) => {
        if (live) stop = m.distribution(el.current, stats);
      })
      .catch(() => live && F(false));
    return () => {
      live = false;
      stop?.();
    };
  }, [stats]);
  return ok ? <div style={{ height: 260 }} ref={el} /> : null;
}

export function EndpointImpactChart({ endpoints, onSelectTrace }) {
  const el = useRef(null),
    [ok, F] = useState(true);
  useEffect(() => {
    let live = true,
      stop;
    modules()
      .then((m) => {
        if (live && endpoints?.length)
          stop = m.endpointImpactChart(el.current, endpoints, onSelectTrace);
      })
      .catch(() => live && F(false));
    return () => {
      live = false;
      stop?.();
    };
  }, [endpoints, onSelectTrace]);
  return ok ? <div style={{ height: 260 }} ref={el} /> : null;
}

export function ColocationChart({ steps, recommendedStep }) {
  const el = useRef(null),
    [ok, F] = useState(true);
  useEffect(() => {
    let live = true,
      stop;
    modules()
      .then((m) => {
        if (live && steps?.length)
          stop = m.colocationCurveChart(el.current, steps, recommendedStep);
      })
      .catch(() => live && F(false));
    return () => {
      live = false;
      stop?.();
    };
  }, [steps, recommendedStep]);
  return ok ? <div style={{ height: 260 }} ref={el} /> : null;
}

const trimText = (s, max = 26) =>
  !s ? "" : s.length > max ? s.slice(0, max - 1) + "…" : s;

const nsLabel = (ns) =>
  ns > 0 && ns < 1e6 ? `${ns} ns` : `${ms(ns / 1e6)} ms`;

function cardColors(status, isSelected) {
  switch (status) {
    case "critical-new":
      return {
        fill: "#fff5f5",
        stroke: isSelected ? "#0f172a" : "#dc2626",
        strokeWidth: isSelected ? 2.4 : 1.8,
        dash: undefined,
        accent: "#dc2626",
        stripe: "#dc2626",
      };
    case "critical-both":
    case "barrier-critical":
      return {
        fill: status === "barrier-critical" ? "#fff7ed" : "#fffaf5",
        stroke: isSelected ? "#0f172a" : "#ea580c",
        strokeWidth: isSelected ? 2.4 : 1.8,
        dash: undefined,
        accent: "#c2410c",
        stripe: "#ea580c",
      };
    case "critical-old":
      return {
        fill: "#f0fdfa",
        stroke: isSelected ? "#0f172a" : "#0d9488",
        strokeWidth: 1.6,
        dash: "5 3",
        accent: "#0f766e",
        stripe: "#0d9488",
      };
    case "endpoint":
      return {
        fill: "#f0fdfa",
        stroke: isSelected ? "#0f172a" : "#0d9488",
        strokeWidth: 1.8,
        dash: undefined,
        accent: "#0f766e",
        stripe: "#0d9488",
      };
    case "barrier":
      return {
        fill: "#f8fafc",
        stroke: isSelected ? "#0f172a" : "#94a3b8",
        strokeWidth: 1.4,
        dash: undefined,
        accent: "#475569",
        stripe: "#64748b",
      };
    default:
      return {
        fill: "#ffffff",
        stroke: isSelected ? "#0f172a" : "#cbd5e1",
        strokeWidth: isSelected ? 2.2 : 1.3,
        dash: undefined,
        accent: "#475569",
        stripe: "#94a3b8",
      };
  }
}

export function DagPlot({ record, dag, outcome, selected, select }) {
  const [viewMode, setViewMode] = useState("logical");
  const [zoom, setZoom] = useState(1);
  const [g, G] = useState(null);

  const logical = useMemo(
    () => buildLogicalDag(record, dag, outcome),
    [record, dag, outcome],
  );

  const rawLayoutMeta = useMemo(() => {
    const base = outcome?.Baseline || computeBaselineReplay(dag);
    const sim = outcome?.Simulated || base;
    return {
      before: new Set(base.Path || []),
      after: new Set(sim.Path || []),
      nodes: (dag?.Nodes || []).map((n) => ({
        ...n,
        width: 120,
        height: 34,
      })),
    };
  }, [dag, outcome]);

  useEffect(() => {
    let live = true;
    const promise =
      viewMode === "logical"
        ? modules().then((m) => m.dagLayout(logical.nodes, logical.edges))
        : modules().then((m) => m.dagLayout(rawLayoutMeta.nodes));
    promise.then((x) => live && G(x)).catch(() => {});
    return () => {
      live = false;
    };
  }, [viewMode, logical, rawLayoutMeta]);

  const logicalEdgeMap = useMemo(
    () => new Map(logical.edges.map((e) => [e.id, e])),
    [logical.edges],
  );

  return (
    <div className="dag-shell">
      <div className="dag-toolbar">
        <div className="segmented" role="group" aria-label="DAG görünüm modu">
          <button
            type="button"
            aria-pressed={viewMode === "logical"}
            onClick={() => setViewMode("logical")}
          >
            Mantıksal işlem akışı ({logical.nodes.length})
          </button>
          <button
            type="button"
            aria-pressed={viewMode === "raw"}
            onClick={() => setViewMode("raw")}
          >
            Ham derleyici düğümleri ({dag?.Nodes?.length || 0})
          </button>
        </div>
        <div className="dag-legend" aria-label="Renk açıklaması">
          <span className="legend-item">
            <i className="swatch crit" /> Aktif kritik yol
          </span>
          {outcome && (
            <>
              <span className="legend-item">
                <i className="swatch crit-new" /> Yeni kritik oldu
              </span>
              <span className="legend-item">
                <i className="swatch crit-old" /> Önceki kritik yol
              </span>
            </>
          )}
          <span className="legend-item">
            <i className="swatch slack" /> Esnek paralel dal (slack)
          </span>
        </div>
        <label className="dag-zoom">
          <span>Yakınlaştırma</span>
          <select
            value={zoom}
            onChange={(e) => setZoom(Number(e.target.value))}
          >
            <option value={0.7}>%70</option>
            <option value={0.85}>%85</option>
            <option value={1}>%100</option>
            <option value={1.2}>%120</option>
          </select>
        </label>
      </div>

      {!g ? (
        <p className="muted">Execution DAG düzeni hesaplanıyor…</p>
      ) : (
        <div className="dag-canvas">
          <svg
            width={Math.ceil((g.width || 400) * zoom)}
            height={Math.ceil((g.height || 160) * zoom)}
            viewBox={`0 0 ${g.width || 400} ${g.height || 160}`}
            aria-label="Yürütme bağımlılıkları"
          >
            <defs>
              <filter id="dag-shadow" x="-6%" y="-6%" width="112%" height="118%">
                <feDropShadow dx="0" dy="2" stdDeviation="2.5" floodColor="#0f172a" floodOpacity="0.08" />
              </filter>
              <marker
                id="dag-arrow"
                viewBox="0 0 10 10"
                refX="8"
                refY="5"
                markerWidth="6"
                markerHeight="6"
                orient="auto-start-reverse"
              >
                <path d="M 0 1 L 10 5 L 0 9 z" fill="#94a3b8" />
              </marker>
              <marker
                id="dag-arrow-crit"
                viewBox="0 0 10 10"
                refX="8"
                refY="5"
                markerWidth="6.5"
                markerHeight="6.5"
                orient="auto-start-reverse"
              >
                <path d="M 0 1 L 10 5 L 0 9 z" fill="#ea580c" />
              </marker>
            </defs>

            {g.edges.flatMap((e) => {
              const meta = viewMode === "logical" ? logicalEdgeMap.get(e.id) : null;
              const isCrit = meta?.critical;
              const wasCrit = meta?.wasCritical && !isCrit;
              return (e.sections || []).map((s, i) => (
                <polyline
                  key={e.id + "-" + i}
                  fill="none"
                  stroke={
                    isCrit ? "#c85c1b" : wasCrit ? "#08716a" : "#98aaa8"
                  }
                  strokeWidth={isCrit ? 2.4 : 1.4}
                  strokeDasharray={wasCrit ? "4 3" : undefined}
                  markerEnd={
                    isCrit ? "url(#dag-arrow-crit)" : "url(#dag-arrow)"
                  }
                  points={[s.startPoint, ...(s.bendPoints || []), s.endPoint]
                    .map((p) => p.x + "," + p.y)
                    .join(" ")}
                />
              ));
            })}

            {g.children.map((v) => {
              const idx = Number(v.id);
              if (viewMode === "raw") {
                const n = dag.Nodes[idx];
                if (!n) return null;
                const isSel = selected === n.Span;
                const isAfter = rawLayoutMeta.after.has(idx);
                const isBefore = rawLayoutMeta.before.has(idx);
                return (
                  <g
                    key={idx}
                    transform={`translate(${v.x} ${v.y})`}
                    style={{ cursor: "pointer" }}
                    onClick={() => select(n.Span)}
                  >
                    <title>{`${idx}: ${n.Service} · ${n.Op} (${n.Role}) ${nsLabel(n.NS)}`}</title>
                    <rect
                      width={v.width || 120}
                      height={v.height || 34}
                      rx="5"
                      fill={isAfter ? "#fff1e6" : "#f4f8f7"}
                      stroke={
                        isSel
                          ? "#17373f"
                          : isAfter
                            ? "#c85c1b"
                            : isBefore
                              ? "#08716a"
                              : "#bfd1cf"
                      }
                      strokeWidth={isSel || isAfter ? 2 : 1.2}
                    />
                    <text
                      x="7"
                      y="15"
                      fontSize="10.5"
                      fontWeight="600"
                      fill="#17373f"
                    >
                      {idx} · {n.Role}
                    </text>
                    <text x="7" y="28" fontSize="9.5" fill="#4d6a6d">
                      {trimText(n.Service.split("/").at(-1), 11)} · {nsLabel(n.NS)}
                    </text>
                  </g>
                );
              }

              const ln = logical.nodes[idx];
              if (!ln) return null;
              const isSel = selected === ln.spanId;
              const style = cardColors(ln.status, isSel);
              const w = v.width || ln.width;
              const h = v.height || ln.height;
              const compact = h <= 50;
              const metricsLine =
                ln.addNS !== 0
                  ? `${nsLabel(ln.baseNS)} → ${nsLabel(ln.simNS)} (+${nsLabel(ln.addNS)})`
                  : ln.slackNS > 0
                    ? `${nsLabel(ln.simNS)} · Slack +${nsLabel(ln.slackNS)}`
                    : ln.role === "join"
                      ? `Bitiş bariyeri · Slack ${nsLabel(ln.slackNS)}`
                      : ln.baseNS > 0
                        ? `${nsLabel(ln.simNS)} · Kritik`
                        : ln.subtitle;

              return (
                <g
                  key={idx}
                  transform={`translate(${v.x} ${v.y})`}
                  style={{ cursor: "pointer" }}
                  onClick={() => select(ln.spanId)}
                >
                  <title>{`${ln.title}\n${ln.subtitle}\nSüre: ${nsLabel(ln.baseNS)} -> ${nsLabel(ln.simNS)}\nSlack: ${nsLabel(ln.slackNS)}`}</title>
                  <rect
                    width={w}
                    height={h}
                    rx="8"
                    fill={style.fill}
                    stroke={style.stroke}
                    strokeWidth={style.strokeWidth}
                    strokeDasharray={style.dash}
                    filter="url(#dag-shadow)"
                  />
                  <rect
                    x="0.5"
                    y="0.5"
                    width="4.5"
                    height={h - 1}
                    rx="2"
                    fill={style.stripe}
                  />
                  <text
                    x="12"
                    y={compact ? "18" : "19"}
                    fontSize="11.5"
                    fontWeight="700"
                    fill="#0f172a"
                  >
                    {trimText(ln.title, compact ? 19 : 25)}
                  </text>
                  <text
                    x="12"
                    y={compact ? "34" : "36"}
                    fontSize="10"
                    fill="#475569"
                  >
                    {trimText(ln.subtitle, compact ? 21 : 27)}
                  </text>
                  {!compact && (
                    <text
                      x="12"
                      y="52"
                      fontSize="10"
                      fontWeight="700"
                      fill={style.accent}
                    >
                      {trimText(metricsLine, 28)}
                    </text>
                  )}
                </g>
              );
            })}
          </svg>
        </div>
      )}
    </div>
  );
}
