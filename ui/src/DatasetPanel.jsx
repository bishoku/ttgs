import React, { useEffect, useRef, useState } from "react";
import { formatBytes, request, uploadImport } from "./client";

export default function DatasetPanel({
  cfg,
  jobs,
  activeDatasetId,
  activeIndex,
  busy,
  onBusyAction,
  onInfo,
  onOpenJob,
  onJobStarted,
  onJobsRefresh,
}) {
  const [mode, setMode] = useState("tempo");
  const [start, setStart] = useState("2025-12-01T00:00:00");
  const [end, setEnd] = useState("2025-12-01T00:02:00");
  const [query, setQuery] = useState("{}");
  const [traceLimit, setTraceLimit] = useState("");
  const [perStratum, setPerStratum] = useState("");

  // Import state
  const [files, setFiles] = useState([]);
  const [dragging, setDragging] = useState(false);
  const [importLabel, setImportLabel] = useState("");
  const [importStart, setImportStart] = useState("");
  const [importEnd, setImportEnd] = useState("");
  const [importMaxTraces, setImportMaxTraces] = useState("");
  const [importPerStratum, setImportPerStratum] = useState("");
  const [uploadPct, setUploadPct] = useState(null);
  const [localDir, setLocalDir] = useState({ enabled: false, files: [] });
  const [selectedLocal, setSelectedLocal] = useState([]);
  const fileInputRef = useRef(null);

  useEffect(() => {
    if (cfg?.source && !cfg.source.includes("mocktempo")) {
      const now = Date.now();
      setStart(new Date(now - 300000).toISOString().slice(0, 19));
      setEnd(new Date(now).toISOString().slice(0, 19));
    }
  }, [cfg?.source]);

  useEffect(() => {
    let alive = true;
    request("imports")
      .then((res) => {
        if (alive && res) setLocalDir(res);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  function addFiles(list) {
    const incoming = [...(list || [])];
    if (!incoming.length) return;
    setFiles((prev) => {
      const seen = new Set(prev.map((f) => f.name + ":" + f.size));
      const merged = [...prev];
      for (const f of incoming) {
        if (!seen.has(f.name + ":" + f.size)) {
          merged.push(f);
        }
      }
      return merged;
    });
  }

  function handleTempoSubmit(e) {
    e.preventDefault();
    onBusyAction(async () => {
      const res = await request("datasets", {
        Start: Date.parse(start + "Z") / 1000,
        End: Date.parse(end + "Z") / 1000,
        Query: query,
        ...(traceLimit === ""
          ? {}
          : {
              Limit: Math.min(10000, Number(traceLimit)),
              MaxTraces: Number(traceLimit),
            }),
        ...(perStratum === "" ? {} : { PerStratum: Number(perStratum) }),
      });
      onInfo(
        "Snapshot oluşturma isteği alındı. İş geçmişinden canlı ilerlemeyi izleyebilirsiniz.",
      );
      onJobStarted?.(res.id);
      await onJobsRefresh();
    });
  }

  function handleImportSubmit(e) {
    e.preventDefault();
    if (!files.length) return;
    onBusyAction(async () => {
      const fd = new FormData();
      for (const f of files) fd.append("files", f);
      if (importLabel.trim()) fd.append("label", importLabel.trim());
      if (importStart)
        fd.append("start", String(Math.floor(Date.parse(importStart + "Z") / 1000)));
      if (importEnd)
        fd.append("end", String(Math.floor(Date.parse(importEnd + "Z") / 1000)));
      if (importMaxTraces !== "") fd.append("maxTraces", importMaxTraces);
      if (importPerStratum !== "") fd.append("perStratum", importPerStratum);

      setUploadPct(0);
      try {
        const res = await uploadImport(fd, (loaded, total) => {
          setUploadPct(total > 0 ? Math.round((loaded / total) * 100) : 0);
        });
        setFiles([]);
        setImportLabel("");
        onInfo("Trace dosyaları yüklendi ve birleştirme/derleme işi başlatıldı.");
        onJobStarted?.(res.id);
        await onJobsRefresh();
      } finally {
        setUploadPct(null);
      }
    });
  }

  function handleLocalImport(e) {
    e.preventDefault();
    if (!selectedLocal.length) return;
    onBusyAction(async () => {
      const res = await request("datasets/import-local", {
        Files: selectedLocal,
        Label: importLabel.trim() || undefined,
        Start: importStart ? Math.floor(Date.parse(importStart + "Z") / 1000) : 0,
        End: importEnd ? Math.floor(Date.parse(importEnd + "Z") / 1000) : 0,
        MaxTraces: importMaxTraces === "" ? 0 : Number(importMaxTraces),
        PerStratum: importPerStratum === "" ? 0 : Number(importPerStratum),
      });
      setSelectedLocal([]);
      onInfo("Sunucu dizinindeki trace dosyaları için içe aktarım başlatıldı.");
      onJobStarted?.(res.id);
      await onJobsRefresh();
    });
  }

  const activeJob = jobs.find((j) => j.ID === activeDatasetId);

  return (
    <>
      <section>
        <div className="section-head">
          <div>
            <h2>Veri kaynağı seçimi</h2>
            <p className="muted">
              Canlı Tempo endpoint’inden zaman aralığı çekin veya toplanmış OTLP /
              Tempo / Jaeger trace dosyalarını toplu içe aktarın.
            </p>
          </div>
          <div className="segmented" role="group" aria-label="Veri kaynağı türü">
            <button
              type="button"
              aria-pressed={mode === "tempo"}
              onClick={() => setMode("tempo")}
            >
              Tempo kaynağı
            </button>
            <button
              type="button"
              aria-pressed={mode === "import"}
              onClick={() => setMode("import")}
            >
              Toplu dosya içe aktar
            </button>
          </div>
        </div>

        {mode === "tempo" ? (
          <div className="source-box">
            <div className="source-meta">
              <span>
                <strong>Endpoint:</strong> <code>{cfg.source || "—"}</code>
              </span>
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  onBusyAction(async () => {
                    await request("connection");
                    onInfo("Tempo bağlantısı ve arama endpoint’i doğrulandı.");
                  })
                }
              >
                Bağlantıyı denetle
              </button>
            </div>
            <form onSubmit={handleTempoSubmit}>
              <div className="controls">
                <label>
                  Başlangıç · UTC
                  <input
                    required
                    type="datetime-local"
                    step="1"
                    value={start}
                    onChange={(e) => setStart(e.target.value)}
                  />
                </label>
                <label>
                  Bitiş · UTC
                  <input
                    required
                    type="datetime-local"
                    step="1"
                    value={end}
                    onChange={(e) => setEnd(e.target.value)}
                  />
                </label>
                <label>
                  TraceQL filtresi
                  <input value={query} onChange={(e) => setQuery(e.target.value)} />
                </label>
                <label>
                  Maksimum trace
                  <input
                    type="number"
                    min="1"
                    max="250000"
                    step="1"
                    value={traceLimit}
                    placeholder="Örn. 10000"
                    onChange={(e) => setTraceLimit(e.target.value)}
                  />
                </label>
                <label>
                  Katman kotası (PerStratum)
                  <input
                    type="number"
                    min="0"
                    max="10000"
                    step="1"
                    value={perStratum}
                    placeholder="Tam sayım"
                    onChange={(e) => setPerStratum(e.target.value)}
                  />
                </label>
              </div>
              <button className="primary" disabled={busy}>
                Tempo’dan snapshot oluştur
              </button>
            </form>
          </div>
        ) : (
          <div className="source-box">
            <form onSubmit={handleImportSubmit}>
              <div
                className={`dropzone ${dragging ? "dragging" : ""}`}
                onDragOver={(e) => {
                  e.preventDefault();
                  setDragging(true);
                }}
                onDragLeave={() => setDragging(false)}
                onDrop={(e) => {
                  e.preventDefault();
                  setDragging(false);
                  addFiles(e.dataTransfer.files);
                }}
              >
                <p>
                  <strong>Trace dosyalarını buraya sürükleyin</strong> veya{" "}
                  <button
                    type="button"
                    onClick={() => fileInputRef.current?.click()}
                  >
                    Dosya seçin
                  </button>
                </p>
                <small>
                  Desteklenen biçimler: OTLP Collector <code>.ndjson</code> /{" "}
                  <code>.jsonl</code>, Tempo JSON, Jaeger JSON, sıkıştırılmış{" "}
                  <code>.gz</code>, <code>.tar.gz</code>, <code>.zip</code>. Parçalı{" "}
                  <code>resourceSpans</code> satırları otomatik olarak{" "}
                  <code>traceId</code> bazında birleştirilir.
                </small>
                <input
                  ref={fileInputRef}
                  type="file"
                  multiple
                  accept=".json,.ndjson,.jsonl,.gz,.tgz,.tar,.zip"
                  hidden
                  onChange={(e) => {
                    addFiles(e.target.files);
                    e.target.value = "";
                  }}
                />
              </div>

              {files.length > 0 && (
                <ul className="file-list" aria-label="Yüklenecek dosyalar">
                  {files.map((f, idx) => (
                    <li key={f.name + f.size}>
                      <span>
                        <code>{f.name}</code>{" "}
                        <small>({formatBytes(f.size)})</small>
                      </span>
                      <button
                        type="button"
                        onClick={() =>
                          setFiles(files.filter((_, i) => i !== idx))
                        }
                      >
                        Kaldır
                      </button>
                    </li>
                  ))}
                </ul>
              )}

              <div className="controls">
                <label>
                  Veri seti etiketi (opsiyonel)
                  <input
                    value={importLabel}
                    placeholder="Örn. Prod checkout 15 dk dump"
                    onChange={(e) => setImportLabel(e.target.value)}
                  />
                </label>
                <label>
                  Başlangıç filtresi · UTC (opsiyonel)
                  <input
                    type="datetime-local"
                    step="1"
                    value={importStart}
                    onChange={(e) => setImportStart(e.target.value)}
                  />
                </label>
                <label>
                  Bitiş filtresi · UTC (opsiyonel)
                  <input
                    type="datetime-local"
                    step="1"
                    value={importEnd}
                    onChange={(e) => setImportEnd(e.target.value)}
                  />
                </label>
                <label>
                  Maksimum trace
                  <input
                    type="number"
                    min="1"
                    max="250000"
                    value={importMaxTraces}
                    placeholder="Tümü"
                    onChange={(e) => setImportMaxTraces(e.target.value)}
                  />
                </label>
                <label>
                  Katman kotası
                  <input
                    type="number"
                    min="0"
                    max="10000"
                    value={importPerStratum}
                    placeholder="Tam sayım"
                    onChange={(e) => setImportPerStratum(e.target.value)}
                  />
                </label>
              </div>

              {uploadPct !== null && (
                <div className="upload-progress" role="status">
                  <progress value={uploadPct} max="100" />{" "}
                  <span>%{uploadPct} yüklendi</span>
                </div>
              )}

              <button
                className="primary"
                disabled={busy || files.length === 0}
              >
                Dosyaları içe aktar ve snapshot oluştur
              </button>
            </form>

            {localDir.enabled && (
              <form className="local-import-box" onSubmit={handleLocalImport}>
                <h3>Sunucu İçe Aktarma Dizini (IMPORT_DIR)</h3>
                {localDir.files.length === 0 ? (
                  <p className="muted">
                    Dizinde desteklenen trace dosyası bulunamadı.
                  </p>
                ) : (
                  <>
                    <div className="check-grid">
                      {localDir.files.map((f) => {
                        const checked = selectedLocal.includes(f.name);
                        return (
                          <label key={f.name} className="check-item">
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={(e) =>
                                setSelectedLocal(
                                  e.target.checked
                                    ? [...selectedLocal, f.name]
                                    : selectedLocal.filter((n) => n !== f.name),
                                )
                              }
                            />
                            <span>
                              <code>{f.name}</code>{" "}
                              <small>({formatBytes(f.size)})</small>
                            </span>
                          </label>
                        );
                      })}
                    </div>
                    <button
                      type="submit"
                      disabled={busy || selectedLocal.length === 0}
                    >
                      Seçili sunucu dosyalarını içe aktar
                    </button>
                  </>
                )}
              </form>
            )}
          </div>
        )}
      </section>

      {activeIndex && activeJob && (
        <section>
          <h2>
            Aktif snapshot kalitesi ve nedensellik özeti ·{" "}
            <code>{activeJob.ID.slice(0, 8)}</code>
          </h2>
          <div className="cards">
            <article>
              <small>Alınan trace</small>
              <strong>{activeIndex.Ingestion?.Fetched ?? 0}</strong>
            </article>
            <article>
              <small>Toplam span</small>
              <strong>{activeIndex.Ingestion?.Spans ?? 0}</strong>
            </article>
            <article>
              <small>Saat hizalanan RPC</small>
              <strong>{activeIndex.CausalStats?.["aligned-rpc"] ?? 0}</strong>
            </article>
            {(activeIndex.CausalStats?.["reconciled-sync"] ?? 0) > 0 && (
              <article>
                <small>Senkron zarf kurtarılan</small>
                <strong>
                  {activeIndex.CausalStats?.["reconciled-sync"] ?? 0}
                </strong>
              </article>
            )}
            <article>
              <small>Çıkarılan paralel join</small>
              <strong>{activeIndex.CausalStats?.["inferred-join"] ?? 0}</strong>
            </article>
            <article>
              <small>İzole async dal</small>
              <strong>{activeIndex.CausalStats?.["async-isolated"] ?? 0}</strong>
            </article>
            <article>
              <small>Kurtarılan kök</small>
              <strong>{activeIndex.CausalStats?.["recovered-root"] ?? 0}</strong>
            </article>
          </div>
          {Object.keys(activeIndex.Quality || {}).length > 0 && (
            <p className="muted">
              Veri kalitesi sinyalleri:{" "}
              {Object.entries(activeIndex.Quality)
                .map(([k, v]) => `${k}: ${v}`)
                .join(" · ")}
            </p>
          )}
        </section>
      )}

      <section>
        <h2>İş geçmişi</h2>
        {!jobs.length ? (
          <p className="muted">Henüz snapshot veya simülasyon işi oluşturulmadı.</p>
        ) : (
          <div
            tabIndex={0}
            role="region"
            aria-label="İş geçmişi"
            className="table-wrapper"
          >
            <table>
              <thead>
                <tr>
                  <th>İş</th>
                  <th>Tür / Kaynak</th>
                  <th>Durum</th>
                  <th className="num">İlerleme</th>
                  <th>İşlem</th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((j) => {
                  const isActive = ["running", "queued"].includes(j.State);
                  const sourceLabel =
                    j.Kind === "dataset"
                      ? j.Spec?.SourceType === "import"
                        ? `İçe Aktarım · ${j.Spec?.ImportLabel || "dosya"}`
                        : `Tempo · ${j.Spec?.Query || "{}"}`
                      : `Simülasyon · ${j.Scenario?.Name || j.Dataset?.slice(0, 8)}`;
                  return (
                    <tr key={j.ID}>
                      <td>
                        <code>{j.ID.slice(0, 8)}</code>
                      </td>
                      <td>
                        <span className={`badge ${j.Kind}`}>{j.Kind}</span>{" "}
                        {sourceLabel}
                      </td>
                      <td>
                        <span className={`badge state-${j.State}`}>
                          {j.State}
                        </span>{" "}
                        {j.Error && <small className="err-text">{j.Error}</small>}
                      </td>
                      <td className="num">
                        {isActive && j.Total > 0 ? (
                          <progress value={j.Done} max={j.Total} />
                        ) : null}{" "}
                        {j.Done} / {j.Total}
                      </td>
                      <td>
                        {j.State === "complete" ? (
                          <button type="button" onClick={() => onOpenJob(j)}>
                            Aç
                          </button>
                        ) : (
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() =>
                              onBusyAction(() =>
                                request(
                                  "jobs/" +
                                    j.ID +
                                    "/" +
                                    (isActive ? "cancel" : "resume"),
                                  {},
                                ),
                              )
                            }
                          >
                            {isActive ? "İptal" : "Devam"}
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </>
  );
}
