import React, { useState, useMemo, useEffect, useRef } from "react";
import { Network } from "./Visuals";
import { short, ms, request, cluster } from "./client";
import SortableTable from "./SortableTable";
import { NodeKindBadge } from "./NodeTag";

const noImpacts = [];

export default function Topology({
  id,
  edges,
  onError,
  examples = {},
  inspect,
  impacts = noImpacts,
  onAddTarget,
  onAnalyzeColocation,
}) {
  const [group, setGroup] = useState(""),
    [focus, setFocus] = useState(""),
    [neighbors, setNeighbors] = useState(null),
    [cut, setCut] = useState(0),
    [nodeSearch, setNodeSearch] = useState(""),
    [kindFilter, setKindFilter] = useState("all"),
    [dirFilter, setDirFilter] = useState("all");
  const [latency, L] = useState(0),
    [impact, M] = useState(0);

  const costs = useMemo(
    () =>
      new Map(
        (impacts || []).map((e) => [
          JSON.stringify([e.Source, e.Target]),
          e.AdditionalMS,
        ]),
      ),
    [impacts],
  );

  const visibleEdge = (e) =>
    e.Count >= cut &&
    e.DurationNS / e.Count / 1e6 >= latency &&
    (costs.size ? costs.get(JSON.stringify([e.Source, e.Target])) || 0 : 0) >=
      impact;

  const catalog = useMemo(() => {
    const nodes = new Set();
    let dbCount = 0;
    let totalCalls = 0;
    const degreeCalls = new Map();
    for (const edge of edges) {
      nodes.add(edge.Source);
      nodes.add(edge.Target);
      totalCalls += edge.Count;
      degreeCalls.set(edge.Source, (degreeCalls.get(edge.Source) || 0) + edge.Count);
      degreeCalls.set(edge.Target, (degreeCalls.get(edge.Target) || 0) + edge.Count);
    }
    const names = [...nodes].sort();
    for (const n of names) {
      if (n.startsWith("db/")) dbCount++;
    }
    const byNode = new Map(names.map((name) => [name, cluster(name)]));
    const hubs = [...names]
      .filter((n) => n && n !== "unknown" && !n.endsWith("/unknown"))
      .sort((a, b) => {
        const ad = a.startsWith("db/") ? 0 : 1;
        const bd = b.startsWith("db/") ? 0 : 1;
        if (ad !== bd) return ad - bd;
        return (degreeCalls.get(b) || 0) - (degreeCalls.get(a) || 0);
      })
      .slice(0, 8);
    return {
      names,
      byNode,
      groups: [...new Set(byNode.values())].sort(),
      dbCount,
      svcCount: names.length - dbCount,
      totalCalls,
      hubs,
    };
  }, [edges]);

  const services = useMemo(() => {
    const q = nodeSearch.trim().toLowerCase();
    return catalog.names.filter((n) => {
      if (group && catalog.byNode.get(n) !== group) return false;
      if (kindFilter === "db" && !n.startsWith("db/")) return false;
      if (kindFilter === "service" && n.startsWith("db/")) return false;
      if (q && !n.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [catalog, group, kindFilter, nodeSearch]);

  useEffect(() => {
    let alive = true;
    setNeighbors(null);
    setDirFilter("all");
    if (focus)
      request("jobs/" + id + "/neighbors?service=" + encodeURIComponent(focus))
        .then((x) => alive && setNeighbors(x))
        .catch((e) => alive && onError(e.message));
    return () => {
      alive = false;
    };
  }, [id, focus]);

  const overview = useMemo(
    () =>
      edges.filter(
        (e) =>
          (!group ||
            catalog.byNode.get(e.Source) === group ||
            catalog.byNode.get(e.Target) === group) &&
          visibleEdge(e),
      ),
    [group, edges, cut, latency, impact, costs, catalog],
  );

  const visible = useMemo(() => {
    const base = (neighbors?.edges || []).filter(visibleEdge);
    if (dirFilter === "inbound") return base.filter((e) => e.Target === focus);
    if (dirFilter === "outbound") return base.filter((e) => e.Source === focus);
    return base;
  }, [neighbors, dirFilter, focus, cut, latency, impact, costs]);

  const focusSummary = useMemo(() => {
    const list = neighbors?.edges || [];
    let inCalls = 0,
      outCalls = 0,
      inDur = 0,
      outDur = 0,
      maxCalls = 1;
    for (const e of list) {
      maxCalls = Math.max(maxCalls, e.Count);
      if (e.Target === focus) {
        inCalls += e.Count;
        inDur += e.DurationNS;
      }
      if (e.Source === focus) {
        outCalls += e.Count;
        outDur += e.DurationNS;
      }
    }
    return {
      inCalls,
      outCalls,
      inAvg: inCalls ? inDur / inCalls / 1e6 : 0,
      outAvg: outCalls ? outDur / outCalls / 1e6 : 0,
      maxCalls,
    };
  }, [neighbors, focus]);

  const neighborColumns = useMemo(() => {
    const cols = [
      {
        key: "dir",
        label: "Yön",
        type: "text",
        sortValue: (e) => (e.Target === focus ? "Gelen" : "Giden"),
        render: (e) =>
          e.Target === focus ? (
            <span className="badge status-beneficial">← Gelen</span>
          ) : (
            <span className="badge status-neutral">→ Giden</span>
          ),
      },
      {
        key: "edge",
        label: "Çağıran → Hedef",
        type: "text",
        sortValue: (e) => `${short(e.Source)} ${short(e.Target)}`,
        render: (e) => (
          <>
            <NodeKindBadge id={e.Source} />{" "}
            <button type="button" onClick={() => setFocus(e.Source)}>
              {short(e.Source)}
            </button>{" "}
            → <NodeKindBadge id={e.Target} />{" "}
            <button type="button" onClick={() => setFocus(e.Target)}>
              {short(e.Target)}
            </button>
          </>
        ),
      },
      {
        key: "count",
        label: "Çağrı",
        type: "number",
        defaultDirection: "descending",
        sortValue: (e) => e.Count,
        render: (e) => (
          <div className="impact-bar-wrap">
            <div className="impact-bar-track">
              <span
                className="impact-bar-base"
                style={{
                  width: `${Math.max(3, (e.Count * 100) / focusSummary.maxCalls)}%`,
                }}
              />
            </div>
            <small>{e.Count.toLocaleString("tr-TR")}</small>
          </div>
        ),
      },
      {
        key: "avg",
        label: "Ort. süre (ms)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (e) => (e.Count ? e.DurationNS / e.Count / 1e6 : 0),
        render: (e) => ms(e.Count ? e.DurationNS / e.Count / 1e6 : 0),
      },
    ];
    if (costs.size > 0) {
      cols.push({
        key: "rtt",
        label: "Senaryo RTT",
        type: "number",
        defaultDirection: "descending",
        sortValue: (e) => costs.get(JSON.stringify([e.Source, e.Target])) || 0,
        render: (e) => {
          const rtt = costs.get(JSON.stringify([e.Source, e.Target])) || 0;
          return rtt ? (
            <strong className={rtt > 0 ? "delta-pos" : "delta-neg"}>
              {rtt > 0 ? "+" : ""}
              {ms(rtt)} ms
            </strong>
          ) : (
            "—"
          );
        },
      });
    }
    cols.push(
      {
        key: "errors",
        label: "Hata",
        type: "number",
        defaultDirection: "descending",
        sortValue: (e) => e.Errors,
        render: (e) => e.Errors.toLocaleString("tr-TR"),
      },
      {
        key: "traces",
        label: "Trace",
        type: "number",
        defaultDirection: "descending",
        sortValue: (e) => e.Traces,
        render: (e) => e.Traces.toLocaleString("tr-TR"),
      },
    );
    return cols;
  }, [focus, focusSummary.maxCalls, costs]);

  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Bağımlılık topolojisi</h2>
          <p className="muted">
            Çağrı yoğunluğu ve senaryo RTT etkisini harita üzerinde inceleyin;
            bir düğüme tıklayarak gelen/giden bağımlılıkları açın.
          </p>
        </div>
        <div className="topo-kpis">
          <span className="topo-kpi-pill">
            <i className="swatch topo-svc" />
            <strong>{catalog.svcCount}</strong> servis
          </span>
          <span className="topo-kpi-pill">
            <i className="swatch topo-db" />
            <strong>{catalog.dbCount}</strong> veritabanı
          </span>
          <span className="topo-kpi-pill">
            <strong>{edges.length.toLocaleString("tr-TR")}</strong> kenar
          </span>
          <span className="topo-kpi-pill">
            <strong>{catalog.totalCalls.toLocaleString("tr-TR")}</strong> çağrı
          </span>
        </div>
      </div>

      <div className="controls">
        <label>
          Küme
          <select
            value={group}
            onChange={(e) => {
              setGroup(e.target.value);
              setFocus("");
            }}
          >
            <option value="">Tüm kümeler</option>
            {catalog.groups.map((g) => (
              <option key={g}>{g}</option>
            ))}
          </select>
        </label>
        <label>
          Servis veya DB ara
          <input
            type="search"
            value={nodeSearch}
            placeholder="Servis, DB veya namespace ara…"
            onChange={(e) => setNodeSearch(e.target.value)}
          />
        </label>
        <label>
          Tür
          <select
            value={kindFilter}
            onChange={(e) => setKindFilter(e.target.value)}
          >
            <option value="all">Tümü</option>
            <option value="db">Veritabanları</option>
            <option value="service">Servisler</option>
          </select>
        </label>
        <label>
          Servis veya DB
          <select value={focus} onChange={(e) => setFocus(e.target.value)}>
            <option value="">Düğüm seçin</option>
            {services.map((k) => (
              <option key={k} value={k}>
                {k}
              </option>
            ))}
          </select>
        </label>
        <label>
          Min. ortalama süre (ms)
          <input
            type="number"
            min="0"
            value={latency}
            onChange={(e) => L(+e.target.value)}
          />
        </label>
        <label>
          Min. ek RTT (ms)
          <input
            type="number"
            min="0"
            value={impact}
            onChange={(e) => M(+e.target.value)}
          />
        </label>
        <label>
          Minimum çağrı
          <input
            type="number"
            min="0"
            value={cut}
            onChange={(e) => setCut(+e.target.value)}
          />
        </label>
      </div>

      <div className="topo-stage">
        <div className="topo-hud" aria-hidden="true">
          <span className="legend-item">
            <i className="swatch topo-svc" /> Mikroservis
          </span>
          <span className="legend-item">
            <i className="swatch topo-db" /> Veritabanı
          </span>
          {costs.size > 0 && (
            <span className="legend-item">
              <i className="swatch topo-hot" /> RTT Etkili
            </span>
          )}
          <span style={{ color: "#64748b" }}>· Düğüme tıklayın</span>
        </div>
        <Network
          edges={overview}
          id={id + "/" + group + "/" + cut + "/" + costs.size}
          onSelect={setFocus}
          impacts={impacts}
        />
      </div>

      <div className="topo-footer">
        <p>
          {overview.length} yönlü kenar · {edges.length - overview.length} gizli
        </p>
        <div className="dag-legend">
          <span className="legend-item">
            <i className="swatch topo-svc" /> Mikroservis
          </span>
          <span className="legend-item">
            <i className="swatch topo-db" /> Veritabanı
          </span>
          {costs.size > 0 && (
            <span className="legend-item">
              <i className="swatch topo-hot" /> Senaryo ek RTT bağlantısı
            </span>
          )}
        </div>
      </div>

      {!focus && catalog.hubs.length > 0 && (
        <div className="hub-bar">
          <small>Hızlı odaklan (yoğun DB ve merkez servisler):</small>
          <div className="badge-row">
            {catalog.hubs.map((h) => (
              <button key={h} type="button" onClick={() => setFocus(h)}>
                <NodeKindBadge id={h} /> {short(h)}
              </button>
            ))}
          </div>
        </div>
      )}

      {focus && neighbors ? (
        <div className="focus-panel">
          <div className="focus-header">
            <div>
              <NodeKindBadge id={focus} /> <strong>{short(focus)}</strong>{" "}
              <span className="badge">{cluster(focus)}</span>
              <div>
                <code>{focus}</code>
              </div>
            </div>
            <div className="focus-actions">
              {onAddTarget && (
                <button
                  type="button"
                  className="primary-sm"
                  onClick={() => onAddTarget(focus)}
                >
                  Simülasyona hedef ekle
                </button>
              )}
              {onAnalyzeColocation && (
                <button type="button" onClick={() => onAnalyzeColocation(focus)}>
                  Birlikte taşıma analizi yap
                </button>
              )}
            </div>
          </div>

          <div className="cards">
            <article>
              <small>← Gelen çağrılar</small>
              <strong>{focusSummary.inCalls.toLocaleString("tr-TR")}</strong>
              <small>Ort. {ms(focusSummary.inAvg)} ms</small>
            </article>
            <article>
              <small>→ Giden çağrılar</small>
              <strong>{focusSummary.outCalls.toLocaleString("tr-TR")}</strong>
              <small>Ort. {ms(focusSummary.outAvg)} ms</small>
            </article>
          </div>

          {Object.keys(examples?.[focus] || {}).length > 0 && (
            <p className="entry-chips">
              Bağlı girişler ·{" "}
              {Object.entries(examples[focus]).map(([name, tid]) => (
                <button key={name} type="button" onClick={() => inspect(tid)}>
                  {name}
                </button>
              ))}
            </p>
          )}
          <Graph edges={visible} focus={focus} select={setFocus} />
          <p>
            {visible.length} yönlü kenar ·{" "}
            {neighbors.hidden + neighbors.edges.length - visible.length} gizli
          </p>
          <SortableTable
            title="Yönlü komşuluklar"
            columns={neighborColumns}
            rows={visible}
            initialSortKey="count"
            initialDirection="descending"
            rowKey={(e) => `${e.Source}\0${e.Target}\0${e.Type}`}
            toolbarExtra={
              <div className="segmented" role="group" aria-label="Yön filtresi">
                {[
                  ["all", "Tümü"],
                  ["inbound", "← Gelen"],
                  ["outbound", "→ Giden"],
                ].map(([k, lbl]) => (
                  <button
                    key={k}
                    type="button"
                    aria-pressed={dirFilter === k}
                    onClick={() => setDirFilter(k)}
                  >
                    {lbl}
                  </button>
                ))}
              </div>
            }
          />
        </div>
      ) : (
        <p>
          {services.length} düğüm · Yönlü komşuluğu görmek için bir düğüm seçin.
        </p>
      )}
    </section>
  );
}

function Graph({ edges, focus, select }) {
  const canvas = useRef(null),
    hits = useRef([]),
    [zoom, Z] = useState(1);
  useEffect(() => {
    const el = canvas.current,
      ctx = el.getContext("2d");
    const draw = () => {
      const w = el.clientWidth,
        h = 340,
        dpr = window.devicePixelRatio || 1;
      el.width = w * dpr;
      el.height = h * dpr;
      ctx.scale(dpr, dpr);
      const nodes = [...new Set(edges.flatMap((e) => [e.Source, e.Target]))]
        .filter((n) => n !== focus)
        .sort();
      const pos = new Map([[focus, [w / 2, h / 2]]]);
      nodes.forEach((n, i) => {
        const a = (2 * Math.PI * i) / nodes.length;
        pos.set(n, [
          w / 2 + Math.cos(a) * Math.max(30, w / 2 - 90) * zoom,
          h / 2 + Math.sin(a) * 115 * zoom,
        ]);
      });
      ctx.strokeStyle = "#7199a6";
      ctx.fillStyle = "#7199a6";
      for (const e of edges) {
        const [x, y] = pos.get(e.Source),
          [u, v] = pos.get(e.Target);
        const a = Math.atan2(v - y, u - x),
          p = u - 10 * Math.cos(a),
          q = v - 10 * Math.sin(a);
        ctx.beginPath();
        ctx.moveTo(x, y);
        ctx.lineTo(p, q);
        ctx.stroke();
        ctx.beginPath();
        ctx.moveTo(p, q);
        ctx.lineTo(p - 8 * Math.cos(a - 0.45), q - 8 * Math.sin(a - 0.45));
        ctx.lineTo(p - 8 * Math.cos(a + 0.45), q - 8 * Math.sin(a + 0.45));
        ctx.fill();
      }
      hits.current = [...pos];
      for (const [n, [x, y]] of pos) {
        ctx.beginPath();
        ctx.fillStyle = n.startsWith("db/")
          ? "#c57b25"
          : n === focus
            ? "#076a66"
            : "#4088a0";
        ctx.arc(x, y, 8, 0, 2 * Math.PI);
        ctx.fill();
        ctx.fillStyle = "#12333a";
        ctx.textAlign = "center";
        if (nodes.length < 26 || zoom > 1.3 || n === focus)
          ctx.fillText(short(n), x, y + 22);
      }
    };
    let ob = new ResizeObserver(draw);
    ob.observe(el);
    return () => ob.disconnect();
  }, [edges, focus, zoom]);
  return (
    <>
      <canvas
        aria-label="Yönlü servis grafiği"
        ref={canvas}
        onClick={(e) => {
          const box = e.currentTarget.getBoundingClientRect(),
            x = e.clientX - box.left,
            y = e.clientY - box.top;
          for (const [n, [u, v]] of hits.current)
            if (Math.hypot(u - x, v - y) < 14) {
              select(n);
              break;
            }
        }}
      />
      <label>
        Yakınlaştırma
        <input
          type="range"
          min=".5"
          max="2"
          step=".1"
          value={zoom}
          onChange={(e) => Z(+e.target.value)}
        />
      </label>
    </>
  );
}
