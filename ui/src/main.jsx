import React, { useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import { request, sourceTypeLabel } from "./client";
import { decodeIndex } from "./indexWire";
import DatasetPanel from "./DatasetPanel";
import Topology from "./Topology";
import SimulationView from "./SimulationView";
import ColocationAdvisor from "./ColocationAdvisor";
import SortableTable from "./SortableTable";
import Trace from "./Trace";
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

  const rebuildDataset = (dsJob) =>
    action(async () => {
      const res = await request(`jobs/${dsJob.ID}/rebuild`, {});
      setWatchedJobId(res.id);
      F(
        `${dsJob.ID.slice(0, 8)} snapshot’ındaki kayıtlı trace’lerden yeni snapshot (${res.id.slice(0, 8)}) oluşturuluyor.`,
      );
      await refreshJobs();
    });

  const deleteJob = (targetJob, depCount = 0) => {
    const label =
      targetJob.Kind === "dataset"
        ? depCount > 0
          ? `${targetJob.ID.slice(0, 8)} snapshot’ı ve buna bağlı ${depCount} simülasyon kalıcı olarak silinecek. Devam edilsin mi?`
          : `${targetJob.ID.slice(0, 8)} snapshot’ı kalıcı olarak silinecek. Devam edilsin mi?`
        : `${targetJob.Scenario?.Name || targetJob.ID.slice(0, 8)} simülasyonu kalıcı olarak silinecek. Devam edilsin mi?`;
    if (typeof window !== "undefined" && !window.confirm(label)) return;
    action(async () => {
      const res = await request(`jobs/${targetJob.ID}`, undefined, "DELETE");
      const deletedSet = new Set(res?.deleted || [targetJob.ID]);
      if (deletedSet.has(run)) {
        R("");
        P(null);
        B(null);
        T(null);
      }
      if (deletedSet.has(id)) {
        I("");
        X(null);
        R("");
        P(null);
        B(null);
        T(null);
      }
      if (tracking && deletedSet.has(tracking.id)) track(null);
      if (deletedSet.has(watchedJobId)) setWatchedJobId("");
      await refreshJobs();
      F(
        deletedSet.size > 1
          ? `${deletedSet.size} kayıt silindi.`
          : "Kayıt silindi.",
      );
    });
  };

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

  const pageMeta =
    tab === "Veri seti"
      ? {
          kicker: "ADIM 1 · VERİ HAZIRLIĞI VE KALİTE",
          title: "Trace Veri Setleri ve Uygunluk Analizi",
          subtitle:
            "Tempo’dan veya JSON dosyalarından trace snapshot’ı oluşturun, nedensellik kurtarma ve dışlama nedenlerini inceleyin.",
        }
      : tab === "Topoloji"
        ? {
            kicker: "ADIM 2 · BAĞIMLILIK HARİTASI",
            title: "Servis ve Veritabanı Bağımlılık Haritası",
            subtitle:
              "Yönlü çağrı grafiğinde düğüm trafiğini inceleyin, tek tıkla RTT senaryosuna veya birlikte taşıma analizine geçin.",
          }
        : tab === "Simülasyon"
          ? {
              kicker: "ADIM 3 · RTT ETKİ SİMÜLASYONU",
              title: "Uçtan Uca Gecikme ve Kritik Yol Simülasyonu",
              subtitle:
                "Servis veya veritabanı taşınmasının P95, ortalama gecikme ve kritik yol üzerindeki etkisini trace bazında ölçün.",
            }
          : {
              kicker: "ADIM 4 · TAŞIMA OPTİMİZASYONU",
              title: "Birlikte Taşıma (Co-Location) Öneri Motoru",
              subtitle:
                "DC geçiş çağrılarını ve en kötü uç ΔP95 artışını en aza indiren optimum servis + veritabanı paketini belirleyin.",
            };

  const datasetOutdated = Boolean(
    activeDatasetJob && cfg?.engine && activeDatasetJob.Engine !== cfg.engine,
  );

  const workflowNext = useMemo(() => {
    if (!id) return null;
    if (tab === "Veri seti") {
      return { label: "Bağımlılık haritasını aç →", target: "Topoloji" };
    }
    if (tab === "Topoloji") {
      return { label: "Gecikme simülasyonu kur →", target: "Simülasyon" };
    }
    if (tab === "Simülasyon") {
      return { label: "Birlikte taşıma analiz et →", target: "Birlikte taşıma" };
    }
    return null;
  }, [id, tab]);

  return (
    <>
      <nav>
        <div className="brand-mark">
          <span className="brand-glyph" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none">
              <circle cx="5" cy="12" r="3" fill="#ffffff" />
              <circle cx="19" cy="6" r="3" fill="#99f6e4" />
              <circle cx="19" cy="18" r="3" fill="#fde68a" />
              <path
                d="M8 11L16 7M8 13L16 17"
                stroke="#ffffff"
                strokeWidth="2"
                strokeLinecap="round"
              />
            </svg>
          </span>
          <div>
            <strong>TTGS</strong>{" "}
            <span className="brand-sub">Gecikme &amp; Kritik Yol Stüdyosu</span>
          </div>
        </div>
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
        <div className="nav-meta">
          {cfg.engine && (
            <span className="nav-pill engine" title="Aktif analiz motoru">
              {cfg.engine}
            </span>
          )}
          <span className="nav-pill">{cfg.tenant || "Tek tenant"}</span>
        </div>
      </nav>

      <div className="workflow-rail" aria-label="Analiz akışı">
        <div className="workflow-rail-inner">
          <div className="workflow-steps">
            {[
              {
                num: 1,
                key: "Veri seti",
                label: "Veri seti",
                done: ds.length > 0,
                meta: activeDatasetJob ? `${activeDatasetJob.Done} trace` : "Başla",
              },
              {
                num: 2,
                key: "Topoloji",
                label: "Bağımlılık haritası",
                done: Boolean(index?.Nodes?.length),
                meta: index?.Nodes?.length ? `${index.Nodes.length} düğüm` : "",
              },
              {
                num: 3,
                key: "Simülasyon",
                label: "Simülasyon",
                done: runs.length > 0,
                meta: runs.length ? `${runs.length} koşu` : "",
              },
              {
                num: 4,
                key: "Birlikte taşıma",
                label: "Birlikte taşıma",
                done: false,
                meta: "",
              },
            ].map((step, idx) => (
              <React.Fragment key={step.key}>
                {idx > 0 && <span className="wf-sep" aria-hidden="true">›</span>}
                <button
                  type="button"
                  className={`wf-step ${tab === step.key ? "active-step" : ""} ${step.done ? "done-step" : ""}`}
                  onClick={() => S(step.key)}
                >
                  <span className="wf-num">{step.done && tab !== step.key ? "✓" : step.num}</span>
                  <span>{step.label}</span>
                  {step.meta && <span className="wf-meta">{step.meta}</span>}
                </button>
              </React.Fragment>
            ))}
          </div>
          {workflowNext && (
            <div className="workflow-cta">
              <button
                type="button"
                className="primary-outline"
                onClick={() => S(workflowNext.target)}
              >
                {workflowNext.label}
              </button>
            </div>
          )}
        </div>
      </div>

      <main>
        <header className="page-head">
          <div>
            <span className="page-kicker">{pageMeta.kicker}</span>
            <h1>{pageMeta.title}</h1>
            <p className="page-subtitle">{pageMeta.subtitle}</p>
          </div>
        </header>
        {err && (
          <aside role="alert">
            <span>{err}</span>
            <button type="button" onClick={() => E("")}>
              Kapat
            </button>
          </aside>
        )}
        {info && tab === "Veri seti" && (
          <div className="run-status" role="status">
            {info}
          </div>
        )}
        {datasetOutdated && (
          <div className="upgrade-banner" role="status">
            <span>
              <strong>Güncel motor hazır ({cfg.engine}):</strong> Aktif snapshot{" "}
              <code>{activeDatasetJob.ID.slice(0, 8)}</code> daha eski{" "}
              <code>{activeDatasetJob.Engine}</code> motoruyla derlenmiş. Ham
              trace’leri tekrar çekmeden güncel motorla yeniden oluşturabilirsiniz.
            </span>
            <button
              type="button"
              className="primary-sm"
              disabled={busy}
              onClick={() => rebuildDataset(activeDatasetJob)}
            >
              {cfg.engine} ile yeniden oluştur
            </button>
          </div>
        )}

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
            onRebuildDataset={rebuildDataset}
            onDeleteJob={deleteJob}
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
                      {j.Spec?.SourceType === "import" ||
                      j.Spec?.SourceType === "rebuild"
                        ? j.Spec?.ImportLabel || sourceTypeLabel(j.Spec)
                        : "Tempo"}{" "}
                      · {j.Done} trace · {j.Started.slice(0, 19)}
                    </option>
                  ))}
                </select>
              </label>
              {activeDatasetJob && index && (
                <div className="snapshot-meta">
                  <span className="badge">
                    {sourceTypeLabel(activeDatasetJob.Spec)}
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
        {index && tab === "Simülasyon" && (
          <SimulationView
            id={id}
            index={index}
            runs={runs}
            run={run}
            setRun={(val) => {
              track(null);
              R(val);
            }}
            report={report}
            tracked={tracked}
            job={job}
            running={running}
            busy={busy}
            pendingTarget={pendingTarget}
            onConsumePendingTarget={() => setPendingTarget("")}
            launchRun={launchRun}
            compare={compare}
            onCompare={(other) => {
              if (other)
                action(async () =>
                  B(await request("compare?a=" + run + "&b=" + other)),
                );
              else B(null);
            }}
            onDeleteRun={deleteJob}
            inspect={showTrace}
          />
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

createRoot(document.getElementById("root")).render(<App />);
