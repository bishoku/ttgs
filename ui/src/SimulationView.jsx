import React, { useEffect, useMemo, useState } from "react";
import { ms, short } from "./client";
import { Chart, EndpointImpactChart } from "./Visuals";
import ScenarioEditor from "./ScenarioEditor";
import SortableTable from "./SortableTable";
import { NodeChip, NodeIdentity, NodeKindBadge } from "./NodeTag";
import TraceHealth from "./TraceHealth";

function severityInfo(stats) {
  const dp95 = stats.P95Change || 0;
  const dmean = stats.MeanDelta || 0;
  const pct =
    stats.Baseline?.P95 > 0 ? (dp95 * 100) / stats.Baseline.P95 : 0;
  if (dp95 < -0.05 || dmean < -0.05) {
    return { key: "improved", label: "İyileşti", cls: "sev-improved" };
  }
  if (dp95 >= 25 || pct >= 25 || dmean >= 20) {
    return { key: "critical", label: "Kritik", cls: "sev-critical" };
  }
  if (dp95 >= 5 || pct >= 5 || dmean >= 2) {
    return { key: "medium", label: "Orta", cls: "sev-medium" };
  }
  if (dp95 > 0.01 || dmean > 0.01 || (stats.Slowed || 0) > 0) {
    return { key: "low", label: "Düşük", cls: "sev-low" };
  }
  return { key: "none", label: "Etkisiz", cls: "sev-none" };
}

function pctLabel(delta, base) {
  if (!Number.isFinite(base) || base <= 0 || !Number.isFinite(delta) || Math.abs(delta) < 0.005) {
    return "";
  }
  const p = (delta * 100) / base;
  return `${p > 0 ? "+" : ""}%${ms(p)}`;
}

function splitEndpointName(name) {
  const parts = String(name || "").split(" · ");
  if (parts.length >= 2) {
    return { main: parts.slice(1).join(" · "), sub: parts[0] };
  }
  return { main: short(name), sub: name };
}

export default function SimulationView({
  id,
  index,
  runs,
  run,
  setRun,
  report,
  tracked,
  job,
  running,
  busy,
  pendingTarget,
  onConsumePendingTarget,
  launchRun,
  compare,
  onCompare,
  onDeleteRun,
  inspect,
}) {
  const [editorOpen, setEditorOpen] = useState(!run);
  const [dim, setDim] = useState("endpoints");
  const [onlyImpacted, setOnlyImpacted] = useState(true);
  const [showAdvanced, setShowAdvanced] = useState(false);

  useEffect(() => {
    if (pendingTarget) {
      setEditorOpen(true);
    }
  }, [pendingTarget]);

  useEffect(() => {
    if (!run && !tracked) setEditorOpen(true);
    else if (report && !pendingTarget) setEditorOpen(false);
  }, [run, report?.ScenarioHash]);

  useEffect(() => {
    if (compare) setDim("compare");
    else if (dim === "compare") setDim("endpoints");
  }, [compare]);

  const activeRunJob = runs.find((j) => j.ID === run);
  const resultRules = activeRunJob?.Scenario?.Rules || [];
  const dcMovedNodes = useMemo(() => {
    const net = activeRunJob?.Scenario?.Network;
    if (!net?.After) return [];
    const def = net.DefaultDC || "dc1";
    return Object.entries(net.After)
      .filter(([, dc]) => dc && dc !== def)
      .map(([id]) => id)
      .sort();
  }, [activeRunJob]);
  const overall = report?.Overall;

  const topEndpoint = useMemo(() => {
    if (!report?.Endpoints?.length) return null;
    return report.Endpoints[0];
  }, [report]);

  const activeRankRows = useMemo(() => {
    if (!report) return [];
    let list = [];
    if (dim === "endpoints") list = report.Endpoints || [];
    else if (dim === "entries") list = report.Entries || [];
    else if (dim === "services") list = report.Services || [];
    else return [];

    if (!onlyImpacted) return list;
    const impacted = list.filter((r) => severityInfo(r.Stats).key !== "none");
    return impacted.length ? impacted : list;
  }, [report, dim, onlyImpacted]);

  const maxP95 = useMemo(() => {
    let m = 1;
    for (const r of activeRankRows) {
      m = Math.max(m, r.Stats.Simulated?.P95 || 0, r.Stats.Baseline?.P95 || 0);
    }
    return m;
  }, [activeRankRows]);

  const rankColumns = useMemo(() => {
    const baseCols = [
      {
        key: "name",
        label: dim === "services" ? "Mikroservis" : "İşlem / Endpoint",
        type: "text",
        sortValue: (r) => r.Name,
        render: (r) => {
          const { main, sub } = splitEndpointName(r.Name);
          const sev = severityInfo(r.Stats);
          const showType = dim === "entries" || dim === "services";
          return (
            <div className="row-identity">
              <div className="row-title-line">
                {showType && <NodeKindBadge id={r.Name} />}
                <strong>{main}</strong>
                <span className={`badge ${sev.cls}`}>{sev.label}</span>
              </div>
              {dim === "endpoints" && sub ? (
                <small className="muted-id">
                  <NodeKindBadge id={sub} /> {sub}
                </small>
              ) : (
                <small className="muted-id">{sub}</small>
              )}
            </div>
          );
        },
      },
      {
        key: "bar",
        label: "P95 etki profili",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.P95Change,
        render: (r) => {
          const b = r.Stats.Baseline?.P95 || 0;
          const s = r.Stats.Simulated?.P95 || 0;
          const d = r.Stats.P95Change || 0;
          const baseW = Math.max(2, (Math.min(b, s) * 100) / maxP95);
          const deltaW = (Math.abs(d) * 100) / maxP95;
          return (
            <div
              className="impact-bar-wrap"
              title={`Baseline P95: ${ms(b)} ms · Senaryo P95: ${ms(s)} ms`}
            >
              <div className="impact-bar-track">
                <span className="impact-bar-base" style={{ width: `${baseW}%` }} />
                {deltaW > 0 && (
                  <span
                    className={`impact-bar-delta ${d < 0 ? "improved" : ""}`}
                    style={{ width: `${deltaW}%` }}
                  />
                )}
              </div>
              <small className="num">
                {ms(b)} → <strong>{ms(s)} ms</strong>
              </small>
            </div>
          );
        },
      },
      {
        key: "mean",
        label: "Ortalama (ms)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.MeanDelta,
        render: (r) => {
          const s = r.Stats;
          const hasMean = Number.isFinite(s.BaselineMean) && s.BaselineMean > 0;
          const p = pctLabel(s.MeanDelta, s.BaselineMean);
          const d = s.MeanDelta || 0;
          return (
            <div className="metric-cell">
              <span
                className={
                  d > 0.01 ? "delta-pos" : d < -0.01 ? "delta-neg" : "delta-zero"
                }
              >
                {d > 0.01 ? `+${ms(d)}` : d < -0.01 ? ms(d) : "0"} ms{" "}
                {p && <small>({p})</small>}
              </span>
              {hasMean && (
                <small className="muted">
                  {ms(s.BaselineMean)} → {ms(s.SimulatedMean)}
                </small>
              )}
            </div>
          );
        },
      },
      {
        key: "p95",
        label: "ΔP95 (ms)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.P95Change,
        render: (r) => {
          const d = r.Stats.P95Change || 0;
          const p = pctLabel(d, r.Stats.Baseline?.P95);
          return (
            <div className="metric-cell">
              <span
                className={
                  d > 0.01 ? "delta-pos" : d < -0.01 ? "delta-neg" : "delta-zero"
                }
              >
                {d > 0.01 ? `+${ms(d)}` : d < -0.01 ? ms(d) : "0"} ms
              </span>
              {p && <small className="muted">{p}</small>}
            </div>
          );
        },
      },
      {
        key: "slowed",
        label: "Yavaşlayan",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => (r.Stats.N ? (r.Stats.Slowed || 0) / r.Stats.N : 0),
        render: (r) => {
          const slowed = r.Stats.Slowed || 0;
          const n = r.Stats.N || 0;
          const rate = n ? Math.round((slowed * 100) / n) : 0;
          return (
            <div className="metric-cell">
              <span>
                {slowed} / {n}
              </span>
              <small className="muted">%{rate}</small>
            </div>
          );
        },
      },
    ];

    if (showAdvanced) {
      baseCols.push(
        {
          key: "deltap95",
          label: "P95(Δ) ms",
          type: "number",
          defaultDirection: "descending",
          sortValue: (r) => r.Stats.Delta?.P95 || 0,
          render: (r) => ms(r.Stats.Delta?.P95),
        },
        {
          key: "weighted",
          label: "ΣwΔ (ms)",
          type: "number",
          defaultDirection: "descending",
          sortValue: (r) => r.Stats.WeightedTotal,
          render: (r) => ms(r.Stats.WeightedTotal),
        },
        {
          key: "ci95",
          label: "%95 GA",
          render: (r) => r.Stats.CI95?.map(ms).join(" – ") || "—",
        },
      );
    }

    baseCols.push({
      key: "action",
      label: "",
      render: ({ Name, Stats: s }) => {
        const hasChange = (s.Delta?.P95 || 0) !== 0 || s.WeightedTotal !== 0;
        return (
          <button
            type="button"
            className={hasChange ? "primary-outline" : ""}
            onClick={() => inspect(s.Example, Name)}
          >
            {hasChange ? "Kritik Trace →" : "Örnek Trace"}
          </button>
        );
      },
    });
    return baseCols;
  }, [dim, maxP95, showAdvanced, inspect]);

  const dbRows = useMemo(
    () =>
      Object.entries(report?.DB || {}).map(([name, v]) => ({
        name,
        ...v,
        critRatio: v.Calls ? (v.Critical * 100) / v.Calls : 0,
      })),
    [report],
  );

  const dbColumns = useMemo(
    () => [
      {
        key: "name",
        label: "Veritabanı",
        type: "text",
        sortValue: (r) => r.name,
        render: (r) => <NodeIdentity id={r.name} />,
      },
      {
        key: "calls",
        label: "Toplam Çağrı",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Calls,
        render: (r) => r.Calls.toLocaleString("tr-TR"),
      },
      {
        key: "matched",
        label: "Kural Eşleşen",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Matched,
        render: (r) => r.Matched.toLocaleString("tr-TR"),
      },
      {
        key: "critical",
        label: "Kritik Yolda",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Critical,
        render: (r) => (
          <div className="impact-bar-wrap">
            <div className="impact-bar-track">
              <span
                className="impact-bar-delta"
                style={{ width: `${Math.min(100, r.critRatio)}%` }}
              />
            </div>
            <small>
              <strong>{r.Critical}</strong> / {r.Calls} (%{ms(r.critRatio)})
            </small>
          </div>
        ),
      },
    ],
    [],
  );

  const edgeColumns = useMemo(
    () => [
      {
        key: "source",
        label: "Çağıran Servis",
        type: "text",
        sortValue: (r) => r.Source,
        render: (r) => <NodeIdentity id={r.Source} />,
      },
      {
        key: "target",
        label: "Hedef Servis / DB",
        type: "text",
        sortValue: (r) => r.Target,
        render: (r) => <NodeIdentity id={r.Target} />,
      },
      {
        key: "rtt",
        label: "Uygulanan Ek RTT",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.AdditionalMS,
        render: (r) => (
          <span className={r.AdditionalMS > 0 ? "delta-pos" : "delta-neg"}>
            {r.AdditionalMS > 0 ? "+" : ""}
            {ms(r.AdditionalMS)} ms
          </span>
        ),
      },
    ],
    [],
  );

  const compareRows = useMemo(() => {
    if (!compare) return [];
    const aMap = new Map(
      (compare[0].Endpoints || []).map((x) => [x.Name, x.Stats]),
    );
    const bMap = new Map(
      (compare[1].Endpoints || []).map((x) => [x.Name, x.Stats]),
    );
    return [...new Set([...aMap.keys(), ...bMap.keys()])].sort().map((name) => {
      const a = aMap.get(name);
      const b = bMap.get(name);
      const aP95 = a?.P95Change ?? 0;
      const bP95 = b?.P95Change ?? 0;
      return {
        name,
        aP95,
        bP95,
        diff: bP95 - aP95,
        aMean: a?.MeanDelta ?? 0,
        bMean: b?.MeanDelta ?? 0,
      };
    });
  }, [compare]);

  const compareColumns = useMemo(
    () => [
      {
        key: "name",
        label: "Endpoint",
        type: "text",
        sortValue: (r) => r.name,
        render: (r) => {
          const { main, sub } = splitEndpointName(r.name);
          return (
            <div className="row-identity">
              <strong>{main}</strong>
              <small className="muted-id">{sub}</small>
            </div>
          );
        },
      },
      {
        key: "aP95",
        label: "Senaryo A ΔP95",
        type: "number",
        sortValue: (r) => r.aP95,
        render: (r) => `${r.aP95 > 0 ? "+" : ""}${ms(r.aP95)} ms`,
      },
      {
        key: "bP95",
        label: "Senaryo B ΔP95",
        type: "number",
        sortValue: (r) => r.bP95,
        render: (r) => `${r.bP95 > 0 ? "+" : ""}${ms(r.bP95)} ms`,
      },
      {
        key: "diff",
        label: "Fark (B − A)",
        type: "number",
        sortValue: (r) => r.diff,
        render: (r) => (
          <strong className={r.diff < 0 ? "gain" : r.diff > 0 ? "loss" : ""}>
            {r.diff > 0 ? "+" : ""}
            {ms(r.diff)} ms{" "}
            {r.diff < -0.05 && <span className="badge sev-improved">B daha hızlı</span>}
            {r.diff > 0.05 && <span className="badge sev-critical">B daha yavaş</span>}
          </strong>
        ),
      },
      {
        key: "aMean",
        label: "A Ort. Artış",
        type: "number",
        sortValue: (r) => r.aMean,
        render: (r) => `${ms(r.aMean)} ms`,
      },
      {
        key: "bMean",
        label: "B Ort. Artış",
        type: "number",
        sortValue: (r) => r.bMean,
        render: (r) => `${ms(r.bMean)} ms`,
      },
    ],
    [],
  );

  const slowedPct =
    overall?.N > 0 ? Math.round(((report.SlowedTraces || 0) * 100) / overall.N) : 0;

  return (
    <>
      <section className="sim-control-bar">
        <div className="sim-control-row">
          <label>
            Tamamlanan senaryo
            <select
              disabled={!!running}
              value={run}
              onChange={(e) => {
                setRun(e.target.value);
              }}
            >
              <option value="">Senaryo seçin…</option>
              {runs.map((j) => (
                <option key={j.ID} value={j.ID}>
                  {j.Scenario.Name} · {j.ID.slice(0, 8)}
                </option>
              ))}
            </select>
          </label>
          {report && (
            <label>
              A/B karşılaştırma
              <select
                defaultValue=""
                key={run}
                onChange={(e) => onCompare(e.target.value)}
              >
                <option value="">Karşılaştırılacak senaryo…</option>
                {runs
                  .filter((j) => j.ID !== run)
                  .map((j) => (
                    <option key={j.ID} value={j.ID}>
                      {j.Scenario.Name} · {j.ID.slice(0, 8)}
                    </option>
                  ))}
              </select>
            </label>
          )}
          <div className="sim-control-actions">
            {activeRunJob && !running && onDeleteRun && (
              <button
                type="button"
                className="danger-outline"
                disabled={busy}
                onClick={() => onDeleteRun(activeRunJob)}
              >
                Senaryoyu sil
              </button>
            )}
            <button
              type="button"
              className={editorOpen ? "" : "primary-sm"}
              onClick={() => setEditorOpen(!editorOpen)}
            >
              {editorOpen ? "Senaryo editörünü gizle" : "+ Yeni senaryo çalıştır"}
            </button>
          </div>
        </div>

        {resultRules.length > 0 && report && (
          <div className="badge-row" aria-label="Senaryo kuralları">
            {resultRules.map((rule, i) => {
              const id = rule.Target || rule.Service;
              return (
                <span key={i} className="badge status-beneficial">
                  <NodeKindBadge id={id} />{" "}
                  {rule.Source ? `${short(rule.Source)} → ` : ""}
                  {short(id)} · +{rule.AdditionalRTTMS} ms ({report.Hits?.[i] ?? 0}{" "}
                  çağrı
                  {report.AsyncHits?.[i] > 0 && `, ${report.AsyncHits[i]} async`})
                </span>
              );
            })}
          </div>
        )}

        {dcMovedNodes.length > 0 && report && (
          <div className="badge-row" aria-label="Taşınan bileşenler">
            <small className="muted">DC2’ye taşınan bileşenler:</small>
            {dcMovedNodes.map((nid) => (
              <NodeChip key={nid} id={nid} />
            ))}
          </div>
        )}
      </section>

      {editorOpen && (
        <ScenarioEditor
          key={id}
          edges={index.Edges}
          nodes={index.Nodes}
          busy={busy || !!running}
          pendingTarget={pendingTarget}
          onConsumePendingTarget={onConsumePendingTarget}
          launch={(scenario) => launchRun(scenario, false)}
        />
      )}

      {tracked && (
        <section>
          <div role="status" className="run-status">
            <strong>{tracked.name}</strong>
            {running ? (
              <>
                <p>
                  {job?.State === "running"
                    ? "Kayıtlı istekler inceleniyor. Eşleşen çağrılara ek RTT uygulanıyor ve kritik yollar yeniden hesaplanıyor."
                    : "Senaryo sırada. Hesaplama tamamlandığında sonuç burada açılacak."}
                </p>
                {job?.Total > 0 && (
                  <>
                    <progress
                      value={job.Done}
                      max={job.Total}
                      aria-label="İncelenen kayıtlar"
                    />{" "}
                    {job.Done} / {job.Total} kayıt incelendi
                  </>
                )}
              </>
            ) : job.State === "complete" ? (
              <p>Simülasyon tamamlandı.</p>
            ) : (
              <p>
                {job.State === "canceled"
                  ? "Simülasyon iptal edildi."
                  : "Simülasyon tamamlanamadı."}{" "}
                {job.Error}
              </p>
            )}
          </div>
        </section>
      )}

      {report && overall && (
        <>
          <section>
            <div className="section-head">
              <div>
                <h2>Yönetici etki özeti</h2>
                <p className="muted">
                  {overall.N} uygun trace üzerinden hesaplandı
                  {report.Scope?.includes("N/n")
                    ? " (katman örnekleme ağırlıklı)"
                    : " (tam gözlem)"}
                  {Object.values(report.Excluded || {}).reduce((a, b) => a + b, 0) >
                    0 &&
                    ` · ${Object.values(report.Excluded).reduce((a, b) => a + b, 0)} dışlanan kayıt`}
                </p>
              </div>
              {report.AsyncTraces > 0 && (
                <span className="badge status-neutral">
                  {report.AsyncTraces} istekte async dallar izole edildi
                </span>
              )}
            </div>

            <div className="hero-cards">
              <article className={`hero-card ${overall.MeanDelta > 0 ? "hot" : ""}`}>
                <small>Ortalama yanıt süresi</small>
                <strong>
                  {overall.N
                    ? `${ms(overall.BaselineMean)} → ${ms(overall.SimulatedMean)} ms`
                    : "—"}
                </strong>
                <span className="hero-sub">
                  {overall.N
                    ? `${overall.MeanDelta > 0 ? "+" : ""}${ms(overall.MeanDelta)} ms ${pctLabel(overall.MeanDelta, overall.BaselineMean)}`
                    : "Veri yok"}
                </span>
              </article>

              <article className={`hero-card ${overall.P95Change > 0 ? "hot" : ""}`}>
                <small>Uç gecikme (P95)</small>
                <strong>
                  {overall.N
                    ? `${ms(overall.Baseline.P95)} → ${ms(overall.Simulated.P95)} ms`
                    : "—"}
                </strong>
                <span className="hero-sub">
                  {overall.N
                    ? `${overall.P95Change > 0 ? "+" : ""}${ms(overall.P95Change)} ms ${pctLabel(overall.P95Change, overall.Baseline.P95)}`
                    : "Veri yok"}
                </span>
              </article>

              <article className="hero-card">
                <small>Yavaşlayan istek oranı</small>
                <strong>
                  {report.SlowedTraces ?? 0} / {overall.N}{" "}
                  <small>(%{slowedPct})</small>
                </strong>
                <div className="mini-meter">
                  <span style={{ width: `${slowedPct}%` }} />
                </div>
              </article>

              <article className="hero-card">
                <small>En çok yavaşlayan giriş</small>
                {topEndpoint ? (
                  <>
                    <strong>{splitEndpointName(topEndpoint.Name).main}</strong>
                    <div className="hero-foot">
                      <span className="delta-pos">
                        {topEndpoint.Stats.P95Change > 0 ? "+" : ""}
                        {ms(topEndpoint.Stats.P95Change)} ms P95
                      </span>
                      <button
                        type="button"
                        className="link-btn"
                        onClick={() =>
                          inspect(topEndpoint.Stats.Example, topEndpoint.Name)
                        }
                      >
                        Trace’i aç →
                      </button>
                    </div>
                  </>
                ) : (
                  <strong>—</strong>
                )}
              </article>

              <article className="hero-card">
                <small>Kuralla eşleşen çağrı</small>
                <strong>{report.Matched.toLocaleString("tr-TR")}</strong>
                <span className="hero-sub">
                  {report.PartialModels > 0
                    ? `${report.PartialModels} kısmi model dahil`
                    : "Tam kapsama"}
                </span>
              </article>
            </div>

            {overall.N > 0 ? (
              <div className="dual-charts">
                <div className="chart-panel">
                  <h3>En çok etkilenen girişler (P95 önce + eklenen)</h3>
                  <EndpointImpactChart
                    endpoints={report.Endpoints}
                    onSelectTrace={inspect}
                  />
                </div>
                <div className="chart-panel">
                  <h3>Genel dağılım (Ortalama, P50, P90, P95)</h3>
                  <Chart stats={overall} />
                </div>
              </div>
            ) : (
              <p>Bu senaryoda etkisi hesaplanabilen istek bulunamadı.</p>
            )}
          </section>

          {(Object.keys(report.Excluded || {}).length > 0 ||
            report.PartialModels > 0) && (
            <section>
              <TraceHealth
                title="Bu simülasyonda trace kapsamı ve dışlama nedenleri"
                eligible={Math.max(0, overall.N - (report.PartialModels || 0))}
                partial={report.PartialModels || 0}
                excludedMap={report.Excluded || {}}
                compact
              />
            </section>
          )}

          <section>
            <div className="section-head">
              <h2>Detaylı etki kırılımı</h2>
              <div className="segmented" role="tablist" aria-label="Etki boyutları">
                {[
                  ["endpoints", `Endpointler (${report.Endpoints?.length || 0})`],
                  ["entries", `Giriş servisleri (${report.Entries?.length || 0})`],
                  ["services", `İç servisler (${report.Services?.length || 0})`],
                  ["db", `Veritabanları (${dbRows.length})`],
                  ["edges", `Ağ kenarları (${report.EdgeImpacts?.length || 0})`],
                  ...(compare ? [["compare", "A/B karşılaştırması"]] : []),
                ].map(([k, label]) => (
                  <button
                    key={k}
                    type="button"
                    role="tab"
                    aria-selected={dim === k}
                    aria-pressed={dim === k}
                    onClick={() => setDim(k)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {["endpoints", "entries", "services"].includes(dim) && (
              <SortableTable
                title="Simülasyon etki tablosu"
                columns={rankColumns}
                rows={activeRankRows}
                initialSortKey="p95"
                initialDirection="descending"
                searchPlaceholder="İşlem veya servis ara…"
                searchValue={(r) => r.Name}
                rowKey={(r) => `${dim}:${r.Name}`}
                toolbarExtra={
                  <div className="toolbar-toggles">
                    <label className="check-item">
                      <input
                        type="checkbox"
                        checked={onlyImpacted}
                        onChange={(e) => setOnlyImpacted(e.target.checked)}
                      />
                      Yalnız etkilenenler (Δ ≠ 0)
                    </label>
                    <label className="check-item">
                      <input
                        type="checkbox"
                        checked={showAdvanced}
                        onChange={(e) => setShowAdvanced(e.target.checked)}
                      />
                      Gelişmiş istatistikler
                    </label>
                  </div>
                }
              />
            )}

            {dim === "db" && (
              <SortableTable
                title="Veritabanı kritikliği"
                columns={dbColumns}
                rows={dbRows}
                initialSortKey="critical"
                initialDirection="descending"
                searchPlaceholder="Veritabanı ara…"
                searchValue={(r) => r.name}
                rowKey={(r) => r.name}
              />
            )}

            {dim === "edges" && (
              <SortableTable
                title="Senaryonun etkilediği ağ bağlantıları"
                columns={edgeColumns}
                rows={report.EdgeImpacts || []}
                initialSortKey="rtt"
                initialDirection="descending"
                searchPlaceholder="Servis veya DB ara…"
                searchValue={(r) => `${r.Source} ${r.Target}`}
                rowKey={(r) => `${r.Source}->${r.Target}`}
              />
            )}

            {dim === "compare" && compare && (
              <>
                <p className="muted">
                  Genel P95 değişimi · <strong>Senaryo A:</strong>{" "}
                  {ms(compare[0].Overall.P95Change)} ms vs{" "}
                  <strong>Senaryo B:</strong>{" "}
                  {ms(compare[1].Overall.P95Change)} ms
                </p>
                <SortableTable
                  title="Senaryo A/B endpoint karşılaştırması"
                  columns={compareColumns}
                  rows={compareRows}
                  initialSortKey="diff"
                  initialDirection="ascending"
                  searchPlaceholder="Karşılaştırmada endpoint ara…"
                  searchValue={(r) => r.name}
                  rowKey={(r) => r.name}
                />
              </>
            )}
          </section>
        </>
      )}
    </>
  );
}
