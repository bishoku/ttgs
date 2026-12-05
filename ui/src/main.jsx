import React, { useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import { ms, request } from "./client";
import { decodeIndex } from "./indexWire";
import DatasetPanel from "./DatasetPanel";
import Topology from "./Topology";
import { Chart } from "./Visuals";
import Trace from "./Trace";
import ScenarioEditor from "./ScenarioEditor";
import ColocationAdvisor from "./ColocationAdvisor";
import SortableTable from "./SortableTable";
import "./style.css";

const TABS = ["Veri seti", "Topoloji", "Simülasyon", "Birlikte taşıma"];

function App() {
  const [cfg, C] = useState({}),
    [jobs, J] = useState([]),
    [id, I] = useState(""),
    [run, R] = useState(""),
    [index, X] = useState(null),
    [report, P] = useState(null),
    [trace, T] = useState(null),
    [compare, B] = useState(null);
  const [err, E] = useState(""),
    [info, F] = useState(""),
    [busy, U] = useState(false),
    [tracking, track] = useState(null),
    [watchedJobId, setWatchedJobId] = useState(""),
    [pendingTarget, setPendingTarget] = useState(""),
    [pendingAnchor, setPendingAnchor] = useState(""),
    [tab, S] = useState("Veri seti");

  const ds = useMemo(
      () => jobs.filter((j) => j.Kind === "dataset" && j.State === "complete"),
      [jobs],
    ),
    runs = useMemo(
      () =>
        jobs.filter(
          (j) => j.Kind === "run" && j.Dataset === id && j.State === "complete",
        ),
      [jobs, id],
    );

  const activeDatasetJob = jobs.find((j) => j.ID === id);
  const resultRules = runs.find((j) => j.ID === run)?.Scenario?.Rules || [];
  const tracked = tracking?.dataset === id ? tracking : null;
  const job = tracked && jobs.find((j) => j.ID === tracked.id);
  const running =
    tracked && (!job || ["queued", "running"].includes(job.State));

  useEffect(() => {
    if (job?.State === "complete") R(job.ID);
  }, [job?.ID, job?.State]);

  async function action(fn) {
    E("");
    U(true);
    try {
      await fn();
    } catch (e) {
      E(e.message);
    } finally {
      U(false);
    }
  }

  const refreshJobs = () =>
    request("jobs").then((x) => {
      J(x);
      return x;
    });

  useEffect(() => {
    let alive = true;
    request("config")
      .then((c) => {
        if (alive) C(c);
      })
      .catch((e) => alive && E(e.message));

    const refresh = () =>
      request("jobs")
        .then((x) => {
          if (alive) J(x);
        })
        .catch((e) => alive && E(e.message));
    refresh();
    const timer = setInterval(refresh, 3000);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);

  // SSE live progress stream for active job
  const activeStreamId = useMemo(() => {
    if (tracked && (!job || ["queued", "running"].includes(job.State))) {
      return tracked.id;
    }
    if (watchedJobId) {
      const wj = jobs.find((x) => x.ID === watchedJobId);
      if (!wj || ["queued", "running"].includes(wj.State)) {
        return watchedJobId;
      }
    }
    return "";
  }, [tracked, job, watchedJobId, jobs]);

  useEffect(() => {
    if (!activeStreamId || typeof EventSource === "undefined") return;
    const es = new EventSource("/api/jobs/" + activeStreamId + "/events");
    es.onmessage = (ev) => {
      try {
        const updated = JSON.parse(ev.data);
        J((prev) => {
          const idx = prev.findIndex((x) => x.ID === updated.ID);
          if (idx === -1) return [updated, ...prev];
          const copy = [...prev];
          copy[idx] = updated;
          return copy;
        });
        if (updated.State === "complete" && updated.Kind === "dataset") {
          I(updated.ID);
          R("");
          setWatchedJobId("");
        }
        if (!["queued", "running"].includes(updated.State)) {
          es.close();
          refreshJobs().catch(() => {});
        }
      } catch {}
    };
    es.onerror = () => {
      es.close();
    };
    return () => es.close();
  }, [activeStreamId]);

  useEffect(() => {
    if (!id && ds.length) I(ds[0].ID);
  }, [ds, id]);

  useEffect(() => {
    let live = true;
    X(null);
    P(null);
    T(null);
    B(null);
    track(null);
    if (id)
      request("jobs/" + id + "/index?format=compact-v1")
        .then(decodeIndex)
        .then((x) => {
          if (live) X(x);
        })
        .catch((e) => live && E(e.message));
    return () => {
      live = false;
    };
  }, [id]);

  useEffect(() => {
    let live = true;
    P(null);
    T(null);
    B(null);
    if (run)
      request("jobs/" + run + "/report")
        .then((x) => live && P(x))
        .catch((e) => live && E(e.message));
    return () => {
      live = false;
    };
  }, [run]);

  const showTrace = (tid, selection) =>
    action(async () =>
      T({
        ...(await request("jobs/" + (run || id) + "/trace/" + tid)),
        jobID: run || id,
        scenario: run
          ? runs.find((j) => j.ID === run)?.Scenario.Name || run.slice(0, 8)
          : null,
        selection,
      }),
    );

  const launchRun = (scenario, switchTab = false) =>
    action(async () => {
      const result = await request("runs", { Dataset: id, Scenario: scenario });
      R("");
      track({
        id: result.id,
        dataset: id,
        name: scenario.Name || "RTT senaryosu",
      });
      if (switchTab) S("Simülasyon");
      await refreshJobs();
    });

  const entryRows = useMemo(() => {
    if (!index?.Endpoints) return [];
    return Object.entries(index.Endpoints).map(([name, counts]) => {
      const eligible = (counts.eligible || 0) + (counts["eligible-partial"] || 0);
      const total = Object.values(counts).reduce((a, b) => a + b, 0);
      const excluded = total - eligible;
      return {
        name,
        eligible,
        partial: counts["eligible-partial"] || 0,
        excluded,
        total,
        example: index.Examples?.[name] || "",
        summary: Object.entries(counts)
          .map(([k, n]) => `${k} ${n}`)
          .join(" · "),
      };
    });
  }, [index]);

  const entryColumns = useMemo(
    () => [
      {
        key: "name",
        label: "Giriş işlemi",
        type: "text",
        sortValue: (r) => r.name,
        render: (r) =>
          r.example ? (
            <button type="button" onClick={() => showTrace(r.example)}>
              {r.name}
            </button>
          ) : (
            r.name
          ),
      },
      {
        key: "total",
        label: "Toplam",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.total,
        render: (r) => r.total,
      },
      {
        key: "eligible",
        label: "Uygun",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.eligible,
        render: (r) => r.eligible,
      },
      {
        key: "excluded",
        label: "Dışlanan",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.excluded,
        render: (r) => r.excluded,
      },
      {
        key: "detail",
        label: "Dağılım",
        type: "text",
        sortValue: (r) => r.summary,
        render: (r) => <small>{r.summary}</small>,
      },
    ],
    [id, run],
  );

  const compareRows = useMemo(() => {
    if (!compare) return [];
    const aMap = new Map(
      (compare[0].Endpoints || []).map((x) => [x.Name, x.Stats]),
    );
    const bMap = new Map(
      (compare[1].Endpoints || []).map((x) => [x.Name, x.Stats]),
    );
    const names = [...new Set([...aMap.keys(), ...bMap.keys()])].sort();
    return names.map((name) => {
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
        render: (r) => r.name,
      },
      {
        key: "aP95",
        label: "Senaryo A ΔP95 (ms)",
        type: "number",
        sortValue: (r) => r.aP95,
        render: (r) => ms(r.aP95),
      },
      {
        key: "bP95",
        label: "Senaryo B ΔP95 (ms)",
        type: "number",
        sortValue: (r) => r.bP95,
        render: (r) => ms(r.bP95),
      },
      {
        key: "diff",
        label: "Fark (B − A ms)",
        type: "number",
        sortValue: (r) => r.diff,
        render: (r) => (
          <strong className={r.diff < 0 ? "gain" : r.diff > 0 ? "loss" : ""}>
            {r.diff > 0 ? "+" : ""}
            {ms(r.diff)}
          </strong>
        ),
      },
      {
        key: "aMean",
        label: "A Ort. (ms)",
        type: "number",
        sortValue: (r) => r.aMean,
        render: (r) => ms(r.aMean),
      },
      {
        key: "bMean",
        label: "B Ort. (ms)",
        type: "number",
        sortValue: (r) => r.bMean,
        render: (r) => ms(r.bMean),
      },
    ],
    [],
  );

  const pageHeading =
    tab === "Veri seti"
      ? "Trace veri setleri"
      : tab === "Topoloji"
        ? "Servis bağımlılıkları"
        : tab === "Simülasyon"
          ? "Gecikme simülasyonu"
          : "Birlikte taşıma optimizasyonu";

  return (
    <>
      <nav>
        <strong>TTGS</strong>
        <span>Trace analizi</span>
        <div className="tab-strip" role="tablist" aria-label="Çalışma alanları">
          {TABS.map((n) => (
            <button
              type="button"
              role="tab"
              aria-selected={tab === n}
              key={n}
              className={tab === n ? "on" : ""}
              onClick={() => S(n)}
            >
              {n}
            </button>
          ))}
        </div>
      </nav>
      <main>
        <header>
          <div>
            <small>ÇALIŞMA ALANI</small>
            <h1>{pageHeading}</h1>
          </div>
          <code>{cfg.tenant || "Tek tenant"}</code>
        </header>
        {err && (
          <aside role="alert">
            {err}{" "}
            <button type="button" onClick={() => E("")}>
              Kapat
            </button>
          </aside>
        )}
        {info && tab === "Veri seti" && <p role="status">{info}</p>}

        {tab === "Veri seti" && (
          <DatasetPanel
            cfg={cfg}
            jobs={jobs}
            activeDatasetId={id}
            activeIndex={index}
            busy={busy}
            onBusyAction={action}
            onInfo={F}
            onJobStarted={setWatchedJobId}
            onJobsRefresh={refreshJobs}
            onOpenJob={(j) => {
              if (j.Kind === "dataset") {
                I(j.ID);
                R("");
                S("Topoloji");
              } else {
                I(j.Dataset);
                track(null);
                S("Simülasyon");
                R(j.ID);
              }
            }}
          />
        )}

        {tab !== "Veri seti" && (
          <section className="snapshot-bar">
            <div className="snapshot-bar-inner">
              <label>
                Aktif snapshot
                <select
                  value={id}
                  onChange={(e) => {
                    I(e.target.value);
                    R("");
                  }}
                >
                  <option value="">Seçin</option>
                  {ds.map((j) => (
                    <option key={j.ID} value={j.ID}>
                      {j.ID.slice(0, 8)} ·{" "}
                      {j.Spec?.SourceType === "import"
                        ? j.Spec?.ImportLabel || "İçe Aktarım"
                        : "Tempo"}{" "}
                      · {j.Done} trace · {j.Started.slice(0, 19)}
                    </option>
                  ))}
                </select>
              </label>
              {activeDatasetJob && index && (
                <div className="snapshot-meta">
                  <span className="badge">
                    {activeDatasetJob.Spec?.SourceType === "import"
                      ? "Toplu İçe Aktarım"
                      : "Tempo"}
                  </span>
                  <span>
                    {index.Ingestion?.Fetched ?? 0} trace ·{" "}
                    {index.Ingestion?.Spans ?? 0} span ·{" "}
                    {index.Nodes?.length ?? 0} düğüm
                  </span>
                </div>
              )}
            </div>
          </section>
        )}

        {index && tab === "Topoloji" && (
          <>
            <section>
              <label>
                Topoloji senaryosu
                <select
                  value={run}
                  onChange={(e) => {
                    track(null);
                    R(e.target.value);
                  }}
                >
                  <option value="">Baseline</option>
                  {runs.map((j) => (
                    <option key={j.ID} value={j.ID}>
                      {j.Scenario.Name}
                    </option>
                  ))}
                </select>
              </label>
            </section>
            <Topology
              id={id}
              edges={index.Edges}
              onError={E}
              examples={index.EndpointsByNode}
              inspect={showTrace}
              impacts={report?.EdgeImpacts}
              onAddTarget={(target) => {
                setPendingTarget(target);
                S("Simülasyon");
              }}
              onAnalyzeColocation={(anchor) => {
                setPendingAnchor(anchor);
                S("Birlikte taşıma");
              }}
            />
            <section>
              <h2>Giriş işlemleri</h2>
              <SortableTable
                title="Giriş işlemleri"
                columns={entryColumns}
                rows={entryRows}
                initialSortKey="total"
                initialDirection="descending"
                searchPlaceholder="Giriş işlemi ara…"
                searchValue={(r) => `${r.name} ${r.summary}`}
                rowKey={(r) => r.name}
              />
            </section>
          </>
        )}

        {tab === "Simülasyon" && !id && (
          <p>
            Simülasyonu başlatmak için Veri seti sekmesinde bir snapshot
            oluşturun.
          </p>
        )}
        {tab === "Simülasyon" && id && !index && !err && (
          <p role="status">Snapshot hedefleri yükleniyor…</p>
        )}
        {index && (
          <div hidden={tab !== "Simülasyon"}>
            <ScenarioEditor
              key={id}
              edges={index.Edges}
              nodes={index.Nodes}
              busy={busy || !!running}
              pendingTarget={pendingTarget}
              onConsumePendingTarget={() => setPendingTarget("")}
              launch={(scenario) => launchRun(scenario, false)}
            />
          </div>
        )}
        {index && tab === "Simülasyon" && (
          <>
            <section>
              <h2>Simülasyon sonucu</h2>
              {tracked && (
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
                    <p>
                      {report && run === job.ID
                        ? "Simülasyon tamamlandı. Önceki ve yeni yanıt süreleri aşağıda."
                        : "Hesaplama tamamlandı. Rapor yükleniyor."}
                    </p>
                  ) : (
                    <p>
                      {job.State === "canceled"
                        ? "Simülasyon iptal edildi."
                        : "Simülasyon tamamlanamadı."}{" "}
                      {job.Error}
                    </p>
                  )}
                </div>
              )}
              {!tracked && !run && (
                <p>Bir senaryo çalıştırın veya önceki sonuçlardan birini açın.</p>
              )}
              <label>
                Tamamlanan senaryo
                <select
                  disabled={!!running}
                  value={run}
                  onChange={(e) => {
                    track(null);
                    R(e.target.value);
                  }}
                >
                  <option value="">Seçin</option>
                  {runs.map((j) => (
                    <option key={j.ID} value={j.ID}>
                      {j.Scenario.Name} · {j.ID.slice(0, 8)}
                    </option>
                  ))}
                </select>
              </label>
              {report && (
                <>
                  <div className="cards">
                    {[
                      ["Uygun trace", report.Overall.N],
                      [
                        "Ortalama artış",
                        report.Overall.N
                          ? ms(report.Overall.MeanDelta) + " ms"
                          : "—",
                      ],
                      [
                        "P95 değişimi",
                        report.Overall.N
                          ? ms(report.Overall.P95Change) + " ms"
                          : "—",
                      ],
                      ["Eşleşen çağrı", report.Matched],
                    ].map(([l, v]) => (
                      <article key={l}>
                        <small>{l}</small>
                        <strong>{v}</strong>
                      </article>
                    ))}
                  </div>
                  {report.SlowedTraces != null && report.Overall.N > 0 && (
                    <p>
                      Senaryoda {report.Overall.N} isteğin{" "}
                      {report.SlowedTraces} tanesinin yanıt süresi değişti.
                    </p>
                  )}
                  {report.Overall.N > 0 && (
                    <p>
                      İsteklerin %95’i gözlenen veride{" "}
                      {ms(report.Overall.Baseline.P95)} ms, simülasyonda{" "}
                      {ms(report.Overall.Simulated.P95)} ms içinde tamamlandı.
                    </p>
                  )}
                  {resultRules.length > 0 &&
                    resultRules.every(
                      (rule) => rule.Target && !rule.Source && !rule.Service,
                    ) && (
                      <ul aria-label="Hedeflere uygulanan RTT">
                        {resultRules.map((rule, i) => (
                          <li key={i}>
                            {rule.Target} · çağrı başına +{rule.AdditionalRTTMS}{" "}
                            ms · hesaba giren {report.Hits?.[i] ?? 0} eşleşme
                            {report.AsyncHits?.[i] > 0 &&
                              ` · izole async dallarda ${report.AsyncHits[i]} eşleşme`}
                            {report.ExcludedHits?.[i] > 0 &&
                              ` · dışlanan isteklerde ${report.ExcludedHits[i]} eşleşme`}
                          </li>
                        ))}
                      </ul>
                    )}
                  {report.Overall.N > 0 ? (
                    <Chart stats={report.Overall} />
                  ) : (
                    <p>
                      Bu senaryoda etkisi hesaplanabilen istek bulunamadı.
                    </p>
                  )}
                  {report.Excluded["uncertain-response-dependency"] > 0 && (
                    <p>
                      {report.Excluded["uncertain-response-dependency"]}{" "}
                      istekte hedeflenen çağrının yanıtla bağı belirsiz. Bu
                      istekler RTT hesabına alınmadı.
                    </p>
                  )}
                  {report.AsyncTraces > 0 && (
                    <p>
                      {report.AsyncTraces} istekte async/arka plan dalları ana
                      yanıttan izole edilerek simülasyona dahil edildi.
                    </p>
                  )}
                  {report.PartialModels > 0 && (
                    <p>
                      {report.PartialModels} istekte gecikme, trace’in
                      modellenebilen bölümü üzerinden tahmin edildi.
                    </p>
                  )}
                  <p>
                    {report.Scope?.includes("N/n")
                      ? "Örnekleme ağırlıklarıyla hesaplandı"
                      : "Gözlenen istekler eşit ağırlıkla hesaplandı"}{" "}
                    · Dışlanan kayıt:{" "}
                    {Object.values(report.Excluded).reduce((a, b) => a + b, 0)}
                  </p>
                  {[
                    ["Endpoint etkisi", report.Endpoints],
                    ["Giriş servisi etkisi", report.Entries],
                    ["İç servis etkisi", report.Services],
                    [
                      "Toplam ağırlıklı artışa göre girişler",
                      report.WeightedEndpoints || [],
                    ],
                  ].map(([title, rows]) => (
                    <Rank
                      key={title}
                      title={title}
                      rows={rows}
                      inspect={showTrace}
                    />
                  ))}
                  <h3>Veritabanı etkisi</h3>
                  {Object.keys(report.DB || {}).length === 0 ? (
                    <p className="muted">Veritabanı çağrısı yok.</p>
                  ) : (
                    Object.entries(report.DB).map(([k, v]) => (
                      <p key={k}>
                        <code>{k}</code> · {v.Matched}/{v.Calls} eşleşme ·{" "}
                        {v.Critical} kritik işlem
                      </p>
                    ))
                  )}
                  <div className="compare-box">
                    <label>
                      Karşılaştırılacak senaryo (A/B)
                      <select
                        defaultValue=""
                        key={run}
                        onChange={(e) => {
                          const other = e.target.value;
                          if (other)
                            action(async () =>
                              B(
                                await request(
                                  "compare?a=" + run + "&b=" + other,
                                ),
                              ),
                            );
                          else B(null);
                        }}
                      >
                        <option value="">Seçin</option>
                        {runs
                          .filter((j) => j.ID !== run)
                          .map((j) => (
                            <option key={j.ID} value={j.ID}>
                              {j.Scenario.Name} · {j.ID.slice(0, 8)}
                            </option>
                          ))}
                      </select>
                    </label>
                    {compare && (
                      <>
                        <p>
                          Genel P95 değişimi · A{" "}
                          {ms(compare[0].Overall.P95Change)} ms / B{" "}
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
                  </div>
                </>
              )}
            </section>
          </>
        )}

        {tab === "Birlikte taşıma" && !id && (
          <p>
            Analiz için Veri seti sekmesinde bir snapshot oluşturun veya seçin.
          </p>
        )}
        {tab === "Birlikte taşıma" && id && !index && !err && (
          <p role="status">Snapshot kataloğu yükleniyor…</p>
        )}
        {index && tab === "Birlikte taşıma" && (
          <ColocationAdvisor
            datasetId={id}
            nodes={index.Nodes}
            edges={index.Edges}
            busy={busy || !!running}
            pendingAnchor={pendingAnchor}
            onConsumePendingAnchor={() => setPendingAnchor("")}
            onLaunchScenario={(sc) => launchRun(sc, true)}
            onError={E}
          />
        )}

        {trace && trace.jobID === (run || id) && (
          <Trace
            key={trace.trace.Record.Trace}
            data={trace}
            onClose={() => T(null)}
          />
        )}
      </main>
    </>
  );
}

function Rank({ title, rows, inspect }) {
  const columns = useMemo(
    () => [
      {
        key: "name",
        label: "İşlem",
        type: "text",
        sortValue: (r) => r.Name,
        render: (r) => r.Name,
      },
      {
        key: "n",
        label: "N",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.N,
        render: (r) => r.Stats.N,
      },
      {
        key: "p95range",
        label: "P95 önce → sonra (ms)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.Simulated.P95,
        render: (r) =>
          `${ms(r.Stats.Baseline.P95)} → ${ms(r.Stats.Simulated.P95)}`,
      },
      {
        key: "p95change",
        label: "ΔP95 (ms)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.P95Change,
        render: (r) => ms(r.Stats.P95Change),
      },
      {
        key: "deltap95",
        label: "P95(Δ) (ms)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (r) => r.Stats.Delta.P95,
        render: (r) => ms(r.Stats.Delta.P95),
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
      {
        key: "action",
        label: "",
        render: ({ Name, Stats: s }) => (
          <button type="button" onClick={() => inspect(s.Example, Name)}>
            {s.Delta.P95 === 0 && s.WeightedTotal === 0
              ? "Örnek isteği aç"
              : title === "İç servis etkisi"
                ? "En çok yavaşlayan çağrının isteğini aç"
                : "En çok yavaşlayan isteği aç"}
          </button>
        ),
      },
    ],
    [title, inspect],
  );

  return (
    <>
      <h3>{title}</h3>
      <SortableTable
        title={title}
        columns={columns}
        rows={rows || []}
        searchPlaceholder="İşlem filtrele…"
        searchValue={(r) => r.Name}
        rowKey={(r) => r.Name}
      />
    </>
  );
}

createRoot(document.getElementById("root")).render(<App />);
