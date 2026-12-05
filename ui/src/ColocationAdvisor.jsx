import React, { useEffect, useMemo, useState } from "react";
import { ms, request, short } from "./client";
import SortableTable from "./SortableTable";

const STATUS_LABELS = {
  anchor: "Ana hedef",
  recommended: "Önerilen",
  beneficial: "Faydalı",
  neutral: "Nötr",
  pinned: "Sabit (DC1)",
};

export default function ColocationAdvisor({
  datasetId,
  nodes = [],
  edges = [],
  busy,
  pendingAnchor,
  onConsumePendingAnchor,
  onLaunchScenario,
  onError,
}) {
  const catalog = useMemo(() => {
    const s = new Set(nodes);
    for (const e of edges) {
      s.add(e.Source);
      s.add(e.Target);
    }
    return [...s].sort((a, b) => {
      const ad = a.startsWith("db/") ? 0 : 1;
      const bd = b.startsWith("db/") ? 0 : 1;
      if (ad !== bd) return ad - bd;
      return a.localeCompare(b);
    });
  }, [nodes, edges]);

  const [anchors, setAnchors] = useState(() => {
    const firstDB = catalog.find((n) => n.startsWith("db/")) || catalog[0];
    return firstDB ? [firstDB] : [];
  });
  const [search, setSearch] = useState("");
  const [rttMS, setRttMS] = useState("3");
  const [maxAdd, setMaxAdd] = useState("5");
  const [pinEntries, setPinEntries] = useState(true);
  const [pinOtherDBs, setPinOtherDBs] = useState(true);
  const [loading, setLoading] = useState(false);
  const [plan, setPlan] = useState(null);

  useEffect(() => {
    setPlan(null);
    const firstDB = catalog.find((n) => n.startsWith("db/")) || catalog[0];
    setAnchors(firstDB ? [firstDB] : []);
  }, [datasetId]);

  useEffect(() => {
    if (!pendingAnchor) return;
    setAnchors([pendingAnchor]);
    setPlan(null);
    onConsumePendingAnchor?.();
  }, [pendingAnchor]);

  const filteredCatalog = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list = q
      ? catalog.filter((n) => n.toLowerCase().includes(q))
      : catalog;
    const pinnedTop = list.filter((n) => anchors.includes(n));
    const rest = list.filter((n) => !anchors.includes(n));
    return [...pinnedTop, ...rest].slice(0, 120);
  }, [catalog, search, anchors]);

  async function analyze(e) {
    e.preventDefault();
    if (!anchors.length) return;
    setLoading(true);
    try {
      const res = await request(`jobs/${datasetId}/colocation`, {
        Anchors: anchors,
        AdditionalRTTMS: Number(rttMS),
        MaxAdditions: Number(maxAdd),
        PinEntries: pinEntries,
        PinOtherDBs: pinOtherDBs,
      });
      setPlan(res);
    } catch (err) {
      onError?.(err.message);
    } finally {
      setLoading(false);
    }
  }

  const stepColumns = useMemo(
    () => [
      {
        key: "step",
        label: "Adım",
        type: "number",
        sortValue: (s) => s.Step,
        render: (s) => (
          <>
            <strong>#{s.Step}</strong>{" "}
            {plan && s.Step === plan.RecommendedStep && (
              <span className="badge state-complete">Önerilen</span>
            )}
          </>
        ),
      },
      {
        key: "added",
        label: "Bu adımda eklenen",
        type: "text",
        sortValue: (s) => (s.Added || []).map(short).join(", "),
        render: (s) =>
          (s.Added || []).map((id) => (
            <code key={id} className="chip">
              {short(id)}
            </code>
          )),
      },
      {
        key: "moved",
        label: "Toplam taşınan",
        type: "number",
        sortValue: (s) => (s.Moved || []).length,
        render: (s) => `${(s.Moved || []).length} düğüm`,
      },
      {
        key: "cross",
        label: "DC geçiş çağrısı",
        type: "number",
        sortValue: (s) => s.CrossDCCalls,
        render: (s) => s.CrossDCCalls.toLocaleString("tr-TR"),
      },
      {
        key: "p95",
        label: "ΔP95 (ms)",
        type: "number",
        sortValue: (s) => s.Stats.P95Change,
        render: (s) => ms(s.Stats.P95Change),
      },
      {
        key: "mean",
        label: "Ort. artış (ms)",
        type: "number",
        sortValue: (s) => s.Stats.MeanDelta,
        render: (s) => ms(s.Stats.MeanDelta),
      },
      {
        key: "red",
        label: "Kazanç (%)",
        type: "number",
        sortValue: (s) => s.ReductionPct,
        render: (s) => `${ms(s.ReductionPct)}%`,
      },
      {
        key: "action",
        label: "",
        render: (s) => (
          <button
            type="button"
            disabled={busy}
            onClick={() => onLaunchScenario(s.Scenario)}
          >
            Bu grubu tam simüle et
          </button>
        ),
      },
    ],
    [plan, busy, onLaunchScenario],
  );

  const candidateColumns = useMemo(
    () => [
      {
        key: "svc",
        label: "Servis / Veritabanı",
        type: "text",
        sortValue: (c) => c.Service,
        render: (c) => <code>{c.Service}</code>,
      },
      {
        key: "status",
        label: "Durum",
        type: "text",
        sortValue: (c) => c.Status,
        render: (c) => (
          <span className={`badge status-${c.Status}`}>
            {STATUS_LABELS[c.Status] || c.Status}
          </span>
        ),
      },
      {
        key: "toMoved",
        label: "Taşınanlarla çağrı",
        type: "number",
        sortValue: (c) => c.CallsToMoved,
        render: (c) => c.CallsToMoved.toLocaleString("tr-TR"),
      },
      {
        key: "toStay",
        label: "Kalanlarla çağrı",
        type: "number",
        sortValue: (c) => c.CallsToStay,
        render: (c) => c.CallsToStay.toLocaleString("tr-TR"),
      },
      {
        key: "soloMean",
        label: "Tek başına Ort. artış (ms)",
        type: "number",
        sortValue: (c) => c.SoloMeanDelta,
        render: (c) =>
          c.Status === "anchor" || c.Status === "pinned"
            ? "—"
            : ms(c.SoloMeanDelta),
      },
      {
        key: "soloP95",
        label: "Tek başına ΔP95 (ms)",
        type: "number",
        sortValue: (c) => c.SoloP95Change,
        render: (c) =>
          c.Status === "anchor" || c.Status === "pinned"
            ? "—"
            : ms(c.SoloP95Change),
      },
      {
        key: "note",
        label: "Değerlendirme",
        type: "text",
        sortValue: (c) => c.Note,
        render: (c) => c.Note,
      },
    ],
    [],
  );

  const step0 = plan?.Steps?.[0];
  const rec = plan?.Steps?.[plan.RecommendedStep];

  return (
    <>
      <section>
        <h2>Birlikte taşıma (Co-Location) danışmanı</h2>
        <p className="muted">
          Taşınacak veritabanı veya servisi seçin. Motor, tüm uygun isteklerin
          Execution DAG kritik yolları üzerinde DC kesit maliyetini hesaplayarak
          ek gecikmeyi en aza indiren birlikte taşıma grubunu önerir.
        </p>
        <form onSubmit={analyze}>
          <div className="controls">
            <label>
              Ana hedef(ler) ara
              <input
                type="search"
                value={search}
                placeholder="DB veya servis filtrele…"
                onChange={(e) => setSearch(e.target.value)}
              />
            </label>
            <label>
              DC’ler arası ek RTT (ms)
              <input
                type="number"
                min="0.1"
                max="86400000"
                step="any"
                required
                value={rttMS}
                onChange={(e) => setRttMS(e.target.value)}
              />
            </label>
            <label>
              En fazla ek servis
              <input
                type="number"
                min="1"
                max="15"
                step="1"
                required
                value={maxAdd}
                onChange={(e) => setMaxAdd(e.target.value)}
              />
            </label>
          </div>
          <div className="check-grid scroll-sm">
            {filteredCatalog.map((id) => {
              const checked = anchors.includes(id);
              return (
                <label key={id} className="check-item">
                  <input
                    type="checkbox"
                    checked={checked}
                    onChange={(e) =>
                      setAnchors(
                        e.target.checked
                          ? [...anchors, id]
                          : anchors.filter((x) => x !== id),
                      )
                    }
                  />
                  <span>
                    {id.startsWith("db/") && <span className="badge db">DB</span>}{" "}
                    <code>{id}</code>
                  </span>
                </label>
              );
            })}
          </div>
          <div className="check-row">
            <label className="mode-toggle">
              <input
                type="checkbox"
                checked={pinEntries}
                onChange={(e) => setPinEntries(e.target.checked)}
              />
              Giriş (gateway) servislerini mevcut DC’de sabit tut
            </label>
            <label className="mode-toggle">
              <input
                type="checkbox"
                checked={pinOtherDBs}
                onChange={(e) => setPinOtherDBs(e.target.checked)}
              />
              Diğer veritabanlarını mevcut DC’de sabit tut
            </label>
          </div>
          <button
            className="primary"
            disabled={loading || busy || anchors.length === 0}
          >
            {loading ? "Hesaplanıyor…" : "Birlikte taşıma analizi çalıştır"}
          </button>
        </form>
      </section>

      {plan && rec && step0 && (
        <section>
          <h2>Optimizasyon sonucu</h2>
          <p className="muted">
            {plan.SampledTraces.toLocaleString("tr-TR")} trace örneği üzerinde
            değerlendirildi (toplam uygun: {plan.TotalEligible.toLocaleString("tr-TR")}).
          </p>
          <div className="cards">
            <article>
              <small>Yalnız hedef ΔP95 → Önerilen ΔP95</small>
              <strong>
                {ms(step0.Stats.P95Change)} → {ms(rec.Stats.P95Change)} ms
              </strong>
            </article>
            <article>
              <small>Ağırlıklı gecikme kazancı</small>
              <strong>%{ms(rec.ReductionPct)}</strong>
            </article>
            <article>
              <small>DC geçiş çağrısı (önce → sonra)</small>
              <strong>
                {step0.CrossDCCalls.toLocaleString("tr-TR")} →{" "}
                {rec.CrossDCCalls.toLocaleString("tr-TR")}
              </strong>
            </article>
            <article>
              <small>Önerilen taşınacak paket</small>
              <strong>{rec.Moved.length} düğüm</strong>
            </article>
          </div>

          <h3>Adım adım birlikte taşıma eğrisi</h3>
          <SortableTable
            title="Adım adım birlikte taşıma eğrisi"
            columns={stepColumns}
            rows={plan.Steps}
            initialSortKey="step"
            initialDirection="ascending"
            rowKey={(s) => `step-${s.Step}`}
          />

          <h3>Servis bağlılık (coupling) analizi</h3>
          <SortableTable
            title="Servis bağlılık analizi"
            columns={candidateColumns}
            rows={plan.Candidates || []}
            searchPlaceholder="Servis veya durum ara…"
            searchValue={(c) => `${c.Service} ${c.Status} ${c.Note}`}
            rowKey={(c) => c.Service}
          />
        </section>
      )}
    </>
  );
}
