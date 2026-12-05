import React, { useEffect, useId, useRef, useState } from "react";
import { DagPlot } from "./Visuals";
import { ms, short } from "./client";

const latency = (ns) =>
  ns > 0 && ns < 1e6
    ? ns.toLocaleString("tr-TR") + " ns"
    : (ns / 1e6).toLocaleString("tr-TR", { maximumFractionDigits: 6 }) + " ms";

function explainImpact(impact, applied, calls) {
  const {
    MatchedRTTNS,
    PathAddedNS,
    PathHeadroomNS,
    Contributions,
    ScenarioHasTies,
  } = impact;
  const tie = ScenarioHasTies
    ? " Birden fazla yol aynı yanıt süresini veriyor."
    : "";
  if (!MatchedRTTNS) return "Bu isteğe ek RTT uygulanmadı." + tie;

  if (PathHeadroomNS > 0) {
    const target =
      Contributions.length === 1 &&
      calls.get(Contributions[0].Invocation)?.Target;
    const path = target
      ? `${short(target)} çağrısının bulunduğu yol`
      : "Seçilen senaryo yolu";
    const result = impact.RootDeltaNS
      ? "yanıt süresini belirledi"
      : "önceki kritik yolla eşitlendi";
    return (
      `${path} başlangıçta ${latency(PathHeadroomNS)} daha kısaydı. Bu yola ${latency(PathAddedNS)} eklenince ${result}.` +
      tie
    );
  }
  const count = Object.values(applied).filter((match) => match.NS > 0).length;
  const matched = `${count} çağrıya toplam ${latency(MatchedRTTNS)} eklendi.`;
  if (!PathAddedNS)
    return matched + " Ek süre seçilen kritik yolun dışında kaldı." + tie;
  return (
    matched +
    ` Seçilen kritik yola ${Contributions.length} çağrı katkıda bulundu. İstek ${latency(impact.RootDeltaNS)} uzadı.` +
    tie
  );
}

export default function Trace({ data, onClose }) {
  const { Record: r, DAG: d } = data.trace,
    o = data.outcome,
    impact = data.pathImpact;
  const [selected, select] = useState(r.Root);
  const [criticalOnly, setCriticalOnly] = useState(false);
  const [spanSearch, setSpanSearch] = useState("");
  const dialogRef = useRef(null);
  const titleId = useId();

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (!dialog.open) {
      dialog.showModal();
    }
    const handleClose = () => onClose();
    dialog.addEventListener("close", handleClose);

    // Safari fallback for closedby="any" light-dismiss.
    let cleanupFallback = null;
    if (!("closedBy" in HTMLDialogElement.prototype)) {
      let pressedOutside = false;
      const outside = (e) => {
        const rect = dialog.getBoundingClientRect();
        return (
          e.clientX < rect.left ||
          e.clientX > rect.right ||
          e.clientY < rect.top ||
          e.clientY > rect.bottom
        );
      };
      const onDown = (e) => {
        pressedOutside = outside(e);
      };
      const onUp = (e) => {
        if (pressedOutside && outside(e)) dialog.close();
      };
      dialog.addEventListener("pointerdown", onDown);
      dialog.addEventListener("pointerup", onUp);
      cleanupFallback = () => {
        dialog.removeEventListener("pointerdown", onDown);
        dialog.removeEventListener("pointerup", onUp);
      };
    }
    return () => {
      dialog.removeEventListener("close", handleClose);
      cleanupFallback?.();
    };
  }, [onClose]);

  const calls = new Map((r.Calls || []).map((call) => [call.ID, call]));
  const charges = new Map(
    (impact?.Contributions || []).map((c) => [c.Invocation, c.AddedNS]),
  );
  const criticalCalls = new Set(
    (o?.Simulated.Path || [])
      .map((i) => d.Nodes[i].Charge)
      .filter((id) => calls.has(id)),
  );
  const asyncCallSet = new Set(d.AsyncCalls || []);
  const alignedSet = new Set(Object.keys(d.AlignedServers || {}));
  const inferredJoinSet = new Set(d.InferredJoins || []);

  function selectSpan(id) {
    if (!criticalCalls.has(id)) setCriticalOnly(false);
    select(id);
  }

  const spans = Object.values(r.Spans).sort(
    (a, b) => a.Start - b.Start || a.ID.localeCompare(b.ID),
  );
  const start = Math.min(...spans.map((s) => s.Start)),
    duration = Math.max(1, ...spans.map((s) => s.End - start));
  const before = new Set(o?.Baseline.Path || []),
    after = new Set(o?.Simulated.Path || []);
  const selectedSpan = r.Spans[selected];
  const selectedParent = selectedSpan && r.Spans[selectedSpan.Parent];
  const selectedChildren = spans.filter((span) => span.Parent === selected);
  const boundary = d.ClockBoundary;
  const child = boundary && r.Spans[boundary.Child];
  const parent = boundary && r.Spans[boundary.Parent];

  const q = spanSearch.trim().toLowerCase();
  const visibleSpans = spans.filter((s) => {
    if (criticalOnly && !criticalCalls.has(s.ID)) return false;
    if (q) {
      const target = calls.get(s.ID)?.Target || "";
      const hay = `${s.Service} ${s.Op} ${target} ${s.ID}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  return (
    <dialog ref={dialogRef} closedby="any" aria-labelledby={titleId}>
      <header className="dialog-header">
        <div>
          <h1 id={titleId} className="dialog-title">
            {r.Endpoint}
          </h1>
          <div className="badge-row">
            {d.RecoveredRoot && (
              <span className="badge status-beneficial">Kurtarılan kök</span>
            )}
            {alignedSet.size > 0 && (
              <span className="badge status-recommended">
                Saat hizalanan ({alignedSet.size})
              </span>
            )}
            {inferredJoinSet.size > 0 && (
              <span className="badge">
                Çıkarılan join ({inferredJoinSet.size})
              </span>
            )}
            {Object.keys(d.AsyncBranches || {}).length > 0 && (
              <span className="badge status-neutral">
                İzole async ({Object.keys(d.AsyncBranches).length})
              </span>
            )}
          </div>
        </div>
        <button type="button" onClick={() => dialogRef.current?.close()}>
          Kapat
        </button>
      </header>
      {data.scenario && <p>Senaryo · {data.scenario}</p>}
      {data.selection && data.selection !== r.Endpoint && (
        <p>Seçilen sonuç · {data.selection}</p>
      )}
      <p>
        {o ? (
          <strong>
            Bu isteğin süresi · {latency(o.Baseline.NS)}
            {data.scenario &&
              ` → ${latency(o.Simulated.NS)} (+${latency(o.Simulated.NS - o.Baseline.NS)})`}
          </strong>
        ) : data.scenarioReason ? (
          "Gözlenen istek süresi · " +
          latency(d.Observed) +
          ". Hedeflenen dal için yanıtın ne kadar beklediği belirlenemedi."
        ) : (
          "Dışlama · " + d.Reason
        )}
      </p>
      {data.clockBoundaryResolved && (
        <p>
          Bu dışlama önceki hesaptan. Güncel motor bu trace’i modelleyebiliyor.
          Yeni bir senaryo çalıştırarak güncel sonucu alabilirsiniz.
        </p>
      )}
      {child && parent && (
        <div>
          <p>
            Alt span, doğrudan üst span’ın kayıtlı zaman aralığının dışına
            taşıyor.
          </p>
          <p>
            Alt span{" "}
            <button type="button" onClick={() => selectSpan(child.ID)}>
              {short(child.Service)} · {child.Op}
            </button>
            {" · "}Üst span{" "}
            <button type="button" onClick={() => selectSpan(parent.ID)}>
              {short(parent.Service)} · {parent.Op}
            </button>
          </p>
          <ul>
            {boundary.StartsEarlyNS > 0 && (
              <li>
                Alt span {latency(boundary.StartsEarlyNS)} daha erken başladı.
              </li>
            )}
            {boundary.EndsLateNS > 0 && (
              <li>Alt span {latency(boundary.EndsLateNS)} daha geç bitti.</li>
            )}
          </ul>
        </div>
      )}
      {Object.entries(d.OmittedBranches || {}).map(([id, reason]) => (
        <p key={id}>
          <button type="button" onClick={() => selectSpan(id)}>
            {r.Spans[id]?.Op || id}
          </button>{" "}
          ·{" "}
          {reason === "orphan"
            ? "Üst span kayıtta yok."
            : reason === "clock-boundary"
              ? "Span zamanları üst span ile uyuşmuyor."
              : "Üst isteğin bu asenkron dalı bekleyip beklemediği belirsiz."}{" "}
          Yanıt tahmini bu dalı modellemiyor.
        </p>
      ))}
      {Object.entries(d.AsyncBranches || {}).map(([id, reason]) => (
        <p key={id}>
          <button type="button" onClick={() => selectSpan(id)}>
            {short(r.Spans[id]?.Service)} · {r.Spans[id]?.Op || id}
          </button>{" "}
          ·{" "}
          {reason === "async-consumer"
            ? "Asenkron tüketici dalı ana yanıttan izole edildi."
            : reason === "detached-root"
              ? "Ayrık tüketici kökü ana yanıttan izole edildi."
              : "Üst işlem yanıt döndükten sonra kapanan arka plan dalı izole edildi."}
        </p>
      ))}
      {Object.keys(d.AlignedServers || {}).map((id) => (
        <p key={id}>
          <button type="button" onClick={() => selectSpan(id)}>
            {short(r.Spans[id].Service)} · {r.Spans[id].Op}
          </button>{" "}
          için istemci ve sunucu süreleri kendi saatlerinden hesaplandı. Model,
          sunucu işlemini eşleşen istemci çağrısının içine yerleştirdi.
        </p>
      ))}
      {data.scenario && impact && (
        <p>{explainImpact(impact, o.Applied, calls)}</p>
      )}
      <small>
        Trace · <code>{r.Trace}</code>
      </small>
      <h3>Waterfall · gözlenen süreler</h3>
      <div className="waterfall-toolbar">
        <input
          type="search"
          value={spanSearch}
          placeholder="Span, servis veya hedef ara…"
          aria-label="Waterfall span ara"
          onChange={(e) => setSpanSearch(e.target.value)}
        />
        {criticalCalls.size > 0 && (
          <button
            type="button"
            aria-pressed={criticalOnly}
            onClick={() => {
              if (!criticalOnly && !criticalCalls.has(selected)) {
                select(
                  charges.keys().next().value ??
                    criticalCalls.values().next().value,
                );
              }
              setCriticalOnly(!criticalOnly);
            }}
          >
            {criticalOnly ? "Tüm span’ları göster" : "Kritik çağrıları göster"}
          </button>
        )}
      </div>
      <div className="scroll waterfall">
        {visibleSpans.map((s) => {
          const isCritical = criticalCalls.has(s.ID);
          const isAsync = asyncCallSet.has(s.ID) || Boolean(d.AsyncBranches?.[s.ID]);
          const isAligned = alignedSet.has(s.ID);
          return (
            <button
              type="button"
              key={s.ID}
              className={selected === s.ID ? "active" : ""}
              onClick={() => select(s.ID)}
            >
              <span>
                {short(s.Service)} · {s.Op}
                {isCritical && (
                  <small className="badge status-recommended">Kritik</small>
                )}
                {isAligned && (
                  <small className="badge status-beneficial">Hizalı</small>
                )}
                {isAsync && (
                  <small className="badge status-neutral">Async</small>
                )}
                {criticalOnly &&
                  calls.has(s.ID) &&
                  ` → ${short(calls.get(s.ID).Target)}`}
                {criticalOnly && charges.has(s.ID) && (
                  <small> · katkı +{latency(charges.get(s.ID))}</small>
                )}
              </span>
              <i>
                <b
                  className={
                    isCritical ? "bar-critical" : isAsync ? "bar-async" : ""
                  }
                  style={{
                    left: ((s.Start - start) / duration) * 100 + "%",
                    width:
                      Math.max(0.4, ((s.End - s.Start) / duration) * 100) + "%",
                  }}
                />
              </i>
              <small>{ms((s.End - s.Start) / 1e6)} ms</small>
            </button>
          );
        })}
      </div>
      {selectedSpan && (
        <div className="span-relations">
          <h3>Seçili span ve bağlantıları</h3>
          <p>
            <strong>
              {short(selectedSpan.Service)} · {selectedSpan.Op}
            </strong>
            {" · "}
            {latency(selectedSpan.End - selectedSpan.Start)}
            {" · "}
            <code>{selected}</code>
            {d.Reason === "" &&
              !Object.hasOwn(d.Bounds || {}, selected) &&
              " · Yanıt modeli dışında"}
          </p>
          {selectedSpan.Parent && (
            <p>
              Üst span{" "}
              {selectedParent ? (
                <button
                  type="button"
                  onClick={() => selectSpan(selectedParent.ID)}
                >
                  {short(selectedParent.Service)} · {selectedParent.Op}
                </button>
              ) : (
                <>
                  <code>{selectedSpan.Parent}</code> · kayıtta yok
                </>
              )}
            </p>
          )}
          {selectedChildren.length > 0 && (
            <>
              <p>Alt span’lar ({selectedChildren.length})</p>
              <ul>
                {selectedChildren.map((span) => (
                  <li key={span.ID}>
                    <button type="button" onClick={() => selectSpan(span.ID)}>
                      {short(span.Service)} · {span.Op}
                    </button>
                    {" · "}
                    {latency(span.End - span.Start)}
                  </li>
                ))}
              </ul>
            </>
          )}
          {o?.Applied[selected] && (
            <p>Uygulanan kural · {o.Applied[selected].Rule}</p>
          )}
        </div>
      )}
      {o && (
        <>
          <h3>Yanıt modelinin yürütme grafı</h3>
          <DagPlot
            nodes={d.Nodes}
            before={before}
            after={after}
            selected={selected}
            select={selectSpan}
          />
          <div className="scroll table-wrapper">
            <table>
              <thead>
                <tr>
                  {[
                    "Düğüm",
                    "Öncüller",
                    "Segment",
                    "Baseline kritik",
                    "Senaryo kritik",
                    "Slack (ms)",
                  ].map((h) => (
                    <th key={h}>{h}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {d.Nodes.map((n, i) => (
                  <tr
                    key={i}
                    className={selected === n.Span ? "selected" : ""}
                    onClick={() => selectSpan(n.Span)}
                  >
                    <td className="num">{i}</td>
                    <td>{n.Pred?.join(", ") || "—"}</td>
                    <td>
                      {short(n.Service)} · {n.Role}
                    </td>
                    <td>{before.has(i) ? "●" : ""}</td>
                    <td>{after.has(i) ? "●" : ""}</td>
                    <td className="num">{ms(o.Simulated.Slack[i] / 1e6)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </dialog>
  );
}
