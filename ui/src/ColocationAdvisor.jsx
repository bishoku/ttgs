import React, { useEffect, useMemo, useState } from "react";
import { ms, request, short } from "./client";
import { ColocationChart } from "./Visuals";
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
  const [kindFilter, setKindFilter] = useState("all");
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
    const list = catalog.filter((n) => {
      if (kindFilter === "db" && !n.startsWith("db/")) return false;
      if (kindFilter === "service" && n.startsWith("db/")) return false;
      if (q && !n.toLowerCase().includes(q)) return false;
      return true;
    });
    const pinnedTop = list.filter((n) => anchors.includes(n));
    const rest = list.filter((n) => !anchors.includes(n));
    return [...pinnedTop, ...rest].slice(0, 120);
  }, [catalog, search, kindFilter, anchors]);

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
        render: (s) => (
          <strong className={s.Stats.P95Change > 10 ? "delta-pos" : ""}>
            {s.Stats.P95Change > 0 ? "+" : ""}
            {ms(s.Stats.P95Change)} ms
          </strong>
        ),
      },
      {
        key: "mean",
        label: "Ort. artış (ms)",
        type: "number",
        sortValue: (s) => s.Stats.MeanDelta,
        render: (s) => `${ms(s.Stats.MeanDelta)} ms`,
      },
      {
        key: "red",
        label: "Kazanç (%)",
        type: "number",
        sortValue: (s) => s.ReductionPct,
        render: (s) => (
          <span className={s.ReductionPct > 0 ? "gain" : ""}>
            {s.ReductionPct > 0 ? `-%${ms(s.ReductionPct)}` : "Baz"}
          </span>
        ),
      },
      {
        key: "action",
        label: "",
        render: (s) => (
          <button
            type="button"
            disabled={busy}
            className={
              plan && s.Step === plan.RecommendedStep ? "primary-outline" : ""
            }
            onClick={() => onLaunchScenario(s.Scenario)}
          >
            Tam simüle et →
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
        render: (c) => (
          <div className="row-identity">
            <strong>{short(c.Service)}</strong>
            <small className="muted-id">{c.Service}</small>
          </div>
        ),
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
        key: "balance",
        label: "Çağrı çekim dengesi (Taşınan vs Kalan)",
        type: "number",
        defaultDirection: "descending",
        sortValue: (c) => c.CallsToMoved - c.CallsToStay,
        render: (c) => {
          const total = Math.max(1, c.CallsToMoved + c.CallsToStay);
          const movedPct = (c.CallsToMoved * 100) / total;
          return (
            <div className="coupling-wrap">
              <div className="coupling-bar" title={`Taşınanlarla: ${c.CallsToMoved} · Kalanlarla: ${c.CallsToStay}`}>
                <span className="coupling-moved" style={{ width: `${movedPct}%` }} />
                <span
                  className="coupling-stay"
                  style={{ width: `${100 - movedPct}%` }}
                />
              </div>
              <small>
                <strong className="gain">{c.CallsToMoved.toLocaleString("tr-TR")}</strong>{" "}
                taşınan · {c.CallsToStay.toLocaleString("tr-TR")} kalan
              </small>
            </div>
          );
        },
      },
      {
        key: "soloP95",
        label: "Tek başına ΔP95",
        type: "number",
        sortValue: (c) => c.SoloP95Change,
        render: (c) =>
          c.Status === "anchor" || c.Status === "pinned"
            ? "—"
            : `${c.SoloP95Change > 0 ? "+" : ""}${ms(c.SoloP95Change)} ms`,
      },
      {
        key: "soloMean",
        label: "Tek başına Ort. artış",
        type: "number",
        sortValue: (c) => c.SoloMeanDelta,
        render: (c) =>
          c.Status === "anchor" || c.Status === "pinned"
            ? "—"
            : `${c.SoloMeanDelta > 0 ? "+" : ""}${ms(c.SoloMeanDelta)} ms`,
      },
      {
        key: "note",
        label: "Değerlendirme",
        type: "text",
        sortValue: (c) => c.Note,
        render: (c) => <small>{c.Note}</small>,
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
          Farklı veri merkezine taşınacak ana veritabanı veya servisi seçin.
          Motor, tüm uygun isteklerin kritik yolları üzerinde DC geçiş
          maliyetini hesaplayarak ek gecikmeyi en aza indiren birlikte taşıma
          grubunu bulur.
        </p>

        <form onSubmit={analyze} className="colo-grid">
          <div className="colo-left">
            <div className="selected-chips">
              <small>Seçili ana hedefler ({anchors.length}):</small>
              <div className="badge-row">
                {anchors.map((a) => (
                  <button
                    key={a}
                    type="button"
                    className="chip-btn"
                    title="Seçimden çıkar"
                    onClick={() => setAnchors(anchors.filter((x) => x !== a))}
                  >
                    {short(a)} ×
                  </button>
                ))}
                {anchors.length === 0 && (
                  <small className="err-text">En az bir hedef seçin</small>
                )}
              </div>
            </div>
            <div className="controls">
              <label>
                Ana hedef ara
                <input
                  type="search"
                  value={search}
                  placeholder="DB veya servis filtrele…"
                  onChange={(e) => setSearch(e.target.value)}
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
          </div>

          <div className="colo-right">
            <label>
              DC1 ↔ DC2 arası ek RTT (ms)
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
              En fazla ek servis sayısı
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
            <button
              className="primary"
              disabled={loading || busy || anchors.length === 0}
            >
              {loading ? "Hesaplanıyor…" : "Birlikte taşıma analizi çalıştır"}
            </button>
          </div>
        </form>
      </section>

      {plan && rec && step0 && (
        <section>
          <div className="section-head">
            <div>
              <h2>Önerilen taşıma stratejisi</h2>
              <p className="muted">
                {plan.SampledTraces.toLocaleString("tr-TR")} trace örneği
                üzerinde değerlendirildi (toplam uygun:{" "}
                {plan.TotalEligible.toLocaleString("tr-TR")}).
              </p>
            </div>
            <button
              type="button"
              className="primary-sm"
              disabled={busy}
              onClick={() => onLaunchScenario(rec.Scenario)}
            >
              Önerilen paketi tam simüle et →
            </button>
          </div>

          <div className="vs-grid">
            <div className="vs-card bad">
              <small>YALNIZ HEDEF TAŞINIRSA · ADIM #0</small>
              <h3>+{ms(step0.Stats.P95Change)} ms P95 artışı</h3>
              <p>
                Ortalama artış: <strong>+{ms(step0.Stats.MeanDelta)} ms</strong>{" "}
                · DC geçişi:{" "}
                <strong>{step0.CrossDCCalls.toLocaleString("tr-TR")}</strong>{" "}
                çağrı
              </p>
              <div className="badge-row">
                {(step0.Moved || []).map((id) => (
                  <code key={id} className="chip">
                    {short(id)}
                  </code>
                ))}
              </div>
            </div>

            <div className="vs-arrow">
              <span className="badge state-complete">
                -%{ms(rec.ReductionPct)} ek yük azalması
              </span>
              <span className="arrow-glyph" aria-hidden="true">
                →
              </span>
            </div>

            <div className="vs-card good">
              <small>ÖNERİLEN BİRLİKTE TAŞIMA · ADIM #{rec.Step}</small>
              <h3>+{ms(rec.Stats.P95Change)} ms P95 artışı</h3>
              <p>
                Ortalama artış: <strong>+{ms(rec.Stats.MeanDelta)} ms</strong> ·
                DC geçişi:{" "}
                <strong>{rec.CrossDCCalls.toLocaleString("tr-TR")}</strong>{" "}
                çağrı
              </p>
              <div className="badge-row">
                {(rec.Moved || []).map((id) => (
                  <code key={id} className="chip">
                    {short(id)}
                  </code>
                ))}
              </div>
            </div>
          </div>

          <h3>Adım adım gecikme ve DC geçiş eğrisi</h3>
          <ColocationChart
            steps={plan.Steps}
            recommendedStep={plan.RecommendedStep}
          />

          <SortableTable
            title="Adım adım birlikte taşıma eğrisi"
            columns={stepColumns}
            rows={plan.Steps}
            initialSortKey="step"
            initialDirection="ascending"
            rowKey={(s) => `step-${s.Step}`}
          />

          <h3>Servis bağlılık (coupling) dengesi</h3>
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
