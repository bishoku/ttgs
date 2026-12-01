import React, { useEffect, useRef, useState } from "react";
let loading;
function modules() {
  return (loading ||= import(
    /* @vite-ignore */ new URL("/visualizations.js", location.origin).href
  ));
}
export function Network({ edges, id, onSelect }) {
  const el = useRef(null),
    [status, F] = useState("");
  useEffect(() => {
    let live = true,
      stop;
    modules()
      .then((m) => {
        if (live && edges.length)
          stop = m.topology(el.current, edges, id, onSelect);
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
  }, [edges, id, onSelect]);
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
  return ok ? <div style={{ height: 240 }} ref={el} /> : null;
}
export function DagPlot({ nodes, before, after, selected, select }) {
  const [g, G] = useState(null);
  useEffect(() => {
    let live = true;
    modules()
      .then((m) => m.dagLayout(nodes))
      .then((x) => live && G(x))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [nodes]);
  if (!g) return null;
  return (
    <div style={{ overflow: "auto", maxHeight: 360 }}>
      <svg
        width={g.width}
        height={g.height}
        aria-label="Yürütme bağımlılıkları"
      >
        {g.edges.flatMap((e) =>
          (e.sections || []).map((s, i) => (
            <polyline
              key={e.id + i}
              fill="none"
              stroke="#98aaa8"
              points={[s.startPoint, ...(s.bendPoints || []), s.endPoint]
                .map((p) => p.x + "," + p.y)
                .join(" ")}
            />
          )),
        )}
        {g.children.map((v) => {
          const i = Number(v.id),
            n = nodes[i];
          return (
            <g
              key={i}
              transform={"translate(" + v.x + " " + v.y + ")"}
              onClick={() => select(n.Span)}
            >
              <rect
                width="72"
                height="22"
                rx="3"
                fill={after.has(i) ? "#b6e6ce" : "#eef2f3"}
                stroke={
                  selected === n.Span
                    ? "#222"
                    : before.has(i)
                      ? "#147c78"
                      : "#cfd5d4"
                }
              />
              <text x="4" y="15" fontSize="10">
                {i} {n.Role}
              </text>
            </g>
          );
        })}
      </svg>
    </div>
  );
}
