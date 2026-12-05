import React, { useEffect, useId, useMemo, useRef, useState } from "react";
import { DagPlot } from "./Visuals";
import {
  buildLogicalDag,
  computeBaselineReplay,
  summarizeCriticalBreakdown,
} from "./dagModel";
import { ms, short } from "./client";
import { NodeKindBadge } from "./NodeTag";
import { describeExclusion } from "./TraceHealth";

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

const STEP_STATUS_LABELS = {
  "critical-new": "Yeni Kritik Yol",
  "critical-both": "Kritik Yol",
  "critical-old": "Eski Kritik Yol",
  "barrier-critical": "Kritik Bariyer",
  barrier: "Paralel Bariyer",
  endpoint: "Giriş / Yanıt",
  "parallel-slack": "Esnek Dal",
};

export default function Trace({ data, onClose }) {
  const { Record: r, DAG: d } = data.trace,
    o = data.outcome,
    impact = data.pathImpact;
  const [selected, select] = useState(r.Root);
  const [criticalOnly, setCriticalOnly] = useState(false);
  const [spanSearch, setSpanSearch] = useState("");
  const [alignedView, setAlignedView] = useState(false);
  const [waterfallMode, setWaterfallMode] = useState("service-db");
  const [studioTab, setStudioTab] = useState(
    d.Reason === "" && d.Nodes?.length > 0 ? "flow" : "waterfall",
  );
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

  const calls = useMemo(
    () => new Map((r.Calls || []).map((call) => [call.ID, call])),
    [r.Calls],
  );
  const charges = useMemo(
    () =>
      new Map(
        (impact?.Contributions || []).map((c) => [c.Invocation, c.AddedNS]),
      ),
    [impact],
  );
  const effectiveReplay = useMemo(
    () => o?.Simulated || (d.Reason === "" ? computeBaselineReplay(d) : null),
    [o, d],
  );
  const criticalCalls = useMemo(
    () =>
      new Set(
        (effectiveReplay?.Path || [])
          .map((i) => d.Nodes?.[i]?.Charge)
          .filter((id) => id && calls.has(id)),
      ),
    [effectiveReplay, d.Nodes, calls],
  );
  const asyncCallSet = useMemo(() => new Set(d.AsyncCalls || []), [d.AsyncCalls]);
  const alignedMap = d.AlignedServers || {};
  const alignedCount = Object.keys(alignedMap).length;
  const reconciledMap = d.ReconciledSpans || {};
  const reconciledCount = Object.keys(reconciledMap).length;
  const reattachedCount = Object.keys(d.ReattachedOrphans || {}).length;
  const asyncEntries = Object.entries(d.AsyncBranches || {});
  const omittedEntries = Object.entries(d.OmittedBranches || {});
  const inferredJoinSet = useMemo(
    () => new Set(d.InferredJoins || []),
    [d.InferredJoins],
  );

  function selectSpan(id) {
    if (!criticalCalls.has(id)) setCriticalOnly(false);
    if (waterfallMode === "service-db" && !serviceDbIdSet.has(id)) {
      setWaterfallMode("raw");
    }
    select(id);
  }

  // Compute hierarchical pre-order span trees:
  // 1) rawOrderedSpans: full OTel span hierarchy (including all INTERNAL wrappers)
  // 2) serviceDbSpans: clean service & DB call tree (collapses same-service INTERNAL/wrapper spans
  //    and merges paired RPC CLIENT + remote entry spans into a single service hop)
  const { rawOrderedSpans, serviceDbSpans } = useMemo(() => {
    const all = Object.values(r.Spans || {});
    const childrenByParent = new Map();
    const roots = [];
    for (const s of all) {
      if (!s.Parent || !r.Spans[s.Parent]) {
        roots.push(s);
      } else {
        if (!childrenByParent.has(s.Parent)) childrenByParent.set(s.Parent, []);
        childrenByParent.get(s.Parent).push(s);
      }
    }
    const sortByTime = (arr) =>
      arr.sort((a, b) => a.Start - b.Start || a.ID.localeCompare(b.ID));
    sortByTime(roots);
    for (const list of childrenByParent.values()) sortByTime(list);

    const rawOut = [];
    function walkRaw(s, depth, inheritedOffset, parentAlignedStart, parentAlignedEnd) {
      let ownOffset = inheritedOffset;
      if (alignedMap[s.ID] !== undefined) {
        ownOffset += alignedMap[s.ID];
      }
      const dispStart = alignedView ? s.Start + ownOffset : s.Start;
      const dispEnd = alignedView ? s.End + ownOffset : s.End;
      const rawParent = s.Parent ? r.Spans[s.Parent] : null;
      const pStart = alignedView ? parentAlignedStart : rawParent?.Start;
      const pEnd = alignedView ? parentAlignedEnd : rawParent?.End;

      const earlyNS =
        pStart !== undefined && dispStart < pStart ? pStart - dispStart : 0;
      const lateNS =
        pEnd !== undefined && dispEnd > pEnd ? dispEnd - pEnd : 0;

      rawOut.push({
        span: s,
        depth,
        dispStart,
        dispEnd,
        earlyNS,
        lateNS,
      });
      for (const ch of childrenByParent.get(s.ID) || []) {
        const childInherited =
          ch.Service === s.Service || alignedMap[ch.ID] !== undefined
            ? ownOffset
            : 0;
        walkRaw(ch, depth + 1, childInherited, dispStart, dispEnd);
      }
    }
    for (const rootSpan of roots) walkRaw(rootSpan, 0, 0, undefined, undefined);

    const svcOut = [];
    function walkServiceDb(
      s,
      depth,
      inheritedOffset,
      parentAlignedStart,
      parentAlignedEnd,
      inheritedAsync,
    ) {
      let ownOffset = inheritedOffset;
      if (alignedMap[s.ID] !== undefined) {
        ownOffset += alignedMap[s.ID];
      }
      const dispStart = alignedView ? s.Start + ownOffset : s.Start;
      const dispEnd = alignedView ? s.End + ownOffset : s.End;
      const rawParent = s.Parent ? r.Spans[s.Parent] : null;
      const pStart = alignedView ? parentAlignedStart : rawParent?.Start;
      const pEnd = alignedView ? parentAlignedEnd : rawParent?.End;
      const earlyNS =
        pStart !== undefined && dispStart < pStart ? pStart - dispStart : 0;
      const lateNS =
        pEnd !== undefined && dispEnd > pEnd ? dispEnd - pEnd : 0;

      const call = calls.get(s.ID);
      const isAsyncHere =
        inheritedAsync ||
        asyncCallSet.has(s.ID) ||
        Boolean(d.AsyncBranches?.[s.ID]) ||
        s.Kind === "CONSUMER" ||
        s.Detached;
      const isRoot = s.ID === r.Root || !rawParent;
      const isCrossService = Boolean(rawParent && rawParent.Service !== s.Service);
      const children = childrenByParent.get(s.ID) || [];

      const nextChildOffset = (ch, baseOffset, baseSvc) =>
        ch.Service === baseSvc || alignedMap[ch.ID] !== undefined
          ? baseOffset
          : 0;

      // 1) DB call
      if (call?.Type === "db" || (s.DB && !s.Wrapper)) {
        const target = call?.Target || s.DB;
        svcOut.push({
          span: s,
          depth,
          dispStart,
          dispEnd,
          earlyNS,
          lateNS,
          nodeId: target,
          label: short(target),
          sublabel: s.Op && s.Op !== "db.operation" ? s.Op : "",
          isAsync: isAsyncHere,
          isAligned: alignedMap[s.ID] !== undefined,
        });
        for (const ch of children) {
          walkServiceDb(
            ch,
            depth + 1,
            nextChildOffset(ch, ownOffset, s.Service),
            dispStart,
            dispEnd,
            isAsyncHere,
          );
        }
        return;
      }

      // 2) RPC CLIENT call (merge with paired remote SERVER / cross-service entry span)
      if (call?.Type === "rpc") {
        let remoteSpan =
          call.Paired && call.Server ? r.Spans[call.Server] : null;
        if (!remoteSpan) {
          const crossChildren = children.filter(
            (ch) => ch.Service !== s.Service,
          );
          if (crossChildren.length === 1) {
            remoteSpan = crossChildren[0];
          }
        }
        if (remoteSpan) {
          const targetId = remoteSpan.Service || call.Target;
          const mergedAsync =
            isAsyncHere ||
            Boolean(d.AsyncBranches?.[remoteSpan.ID]) ||
            remoteSpan.Detached;
          svcOut.push({
            span: s,
            pairedServer: remoteSpan,
            depth,
            dispStart,
            dispEnd,
            earlyNS,
            lateNS,
            nodeId: targetId,
            label: short(targetId),
            sublabel: remoteSpan.Op || s.Op,
            isAsync: mergedAsync,
            isAligned:
              alignedMap[remoteSpan.ID] !== undefined ||
              alignedMap[s.ID] !== undefined,
          });
          let remoteOffset = nextChildOffset(remoteSpan, ownOffset, s.Service);
          if (alignedMap[remoteSpan.ID] !== undefined) {
            remoteOffset += alignedMap[remoteSpan.ID];
          }
          const remoteStart = alignedView
            ? remoteSpan.Start + remoteOffset
            : remoteSpan.Start;
          const remoteEnd = alignedView
            ? remoteSpan.End + remoteOffset
            : remoteSpan.End;
          for (const ch of childrenByParent.get(remoteSpan.ID) || []) {
            walkServiceDb(
              ch,
              depth + 1,
              nextChildOffset(ch, remoteOffset, remoteSpan.Service),
              remoteStart,
              remoteEnd,
              mergedAsync,
            );
          }
          for (const ch of children) {
            if (ch.ID === remoteSpan.ID) continue;
            walkServiceDb(
              ch,
              depth + 1,
              nextChildOffset(ch, ownOffset, s.Service),
              dispStart,
              dispEnd,
              isAsyncHere,
            );
          }
          return;
        }
        svcOut.push({
          span: s,
          depth,
          dispStart,
          dispEnd,
          earlyNS,
          lateNS,
          nodeId: call.Target,
          label: short(call.Target),
          sublabel: s.Op,
          isAsync: isAsyncHere,
          isAligned: alignedMap[s.ID] !== undefined,
        });
        for (const ch of children) {
          walkServiceDb(
            ch,
            depth + 1,
            nextChildOffset(ch, ownOffset, s.Service),
            dispStart,
            dispEnd,
            isAsyncHere,
          );
        }
        return;
      }

      // 3) Root service or direct cross-service entry span
      if (isRoot || isCrossService) {
        svcOut.push({
          span: s,
          depth,
          dispStart,
          dispEnd,
          earlyNS,
          lateNS,
          nodeId: s.Service,
          label: short(s.Service),
          sublabel: s.Op,
          isAsync: isAsyncHere,
          isAligned: alignedMap[s.ID] !== undefined,
        });
        for (const ch of children) {
          walkServiceDb(
            ch,
            depth + 1,
            nextChildOffset(ch, ownOffset, s.Service),
            dispStart,
            dispEnd,
            isAsyncHere,
          );
        }
        return;
      }

      // 4) Same-service INTERNAL / UNSPECIFIED / Wrapper / PRODUCER -> collapse through
      for (const ch of children) {
        walkServiceDb(
          ch,
          depth,
          nextChildOffset(ch, ownOffset, s.Service),
          parentAlignedStart,
          parentAlignedEnd,
          isAsyncHere,
        );
      }
    }
    for (const rootSpan of roots) {
      walkServiceDb(rootSpan, 0, 0, undefined, undefined, false);
    }

    return { rawOrderedSpans: rawOut, serviceDbSpans: svcOut };
  }, [r.Spans, r.Root, calls, asyncCallSet, d.AsyncBranches, alignedMap, alignedView]);

  const serviceDbIdSet = useMemo(
    () => new Set(serviceDbSpans.map((x) => x.span.ID)),
    [serviceDbSpans],
  );
  const orderedSpans =
    waterfallMode === "service-db" ? serviceDbSpans : rawOrderedSpans;

  const timeBounds = useMemo(() => {
    if (!orderedSpans.length) return { start: 0, duration: 1 };
    const start = Math.min(...orderedSpans.map((x) => x.dispStart));
    const end = Math.max(...orderedSpans.map((x) => x.dispEnd));
    return { start, duration: Math.max(1, end - start) };
  }, [orderedSpans]);

  const breakdown = useMemo(
    () =>
      d.Reason === "" ? summarizeCriticalBreakdown(r, d, o) : null,
    [r, d, o],
  );
  const logical = useMemo(
    () => (d.Reason === "" ? buildLogicalDag(r, d, o) : { nodes: [], edges: [] }),
    [r, d, o],
  );

  const selectedSpan = r.Spans[selected];
  const selectedParent = selectedSpan && r.Spans[selectedSpan.Parent];
  const selectedChildren = useMemo(
    () =>
      Object.values(r.Spans)
        .filter((span) => span.Parent === selected)
        .sort((a, b) => a.Start - b.Start || a.ID.localeCompare(b.ID)),
    [r.Spans, selected],
  );

  const boundary = d.ClockBoundary;
  const child = boundary && r.Spans[boundary.Child];
  const parent = boundary && r.Spans[boundary.Parent];

  const q = spanSearch.trim().toLowerCase();
  const visibleSpans = orderedSpans.filter(({ span: s }) => {
    if (criticalOnly && !criticalCalls.has(s.ID)) return false;
    if (q) {
      const target = calls.get(s.ID)?.Target || "";
      const hay = `${s.Service} ${s.Op} ${target} ${s.ID}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const before = new Set(o?.Baseline.Path || []);
  const after = new Set(o?.Simulated.Path || []);

  const criticalStrip = useMemo(() => {
    if (!logical.nodes.length) return [];
    return logical.nodes.filter(
      (ln) =>
        ln.isCrit ||
        ln.status === "endpoint" ||
        ln.status === "critical-new" ||
        ln.status === "critical-both",
    );
  }, [logical.nodes]);

  const diagCount =
    omittedEntries.length +
    asyncEntries.length +
    (child && parent ? 1 : 0) +
    (d.Reason ? 1 : 0);
  const deltaNS = o ? o.Simulated.NS - o.Baseline.NS : 0;

  return (
    <dialog ref={dialogRef} closedby="any" aria-labelledby={titleId}>
      <div className="trace-sticky-head">
        <header className="dialog-header">
          <div>
            <h1 id={titleId} className="dialog-title">
              {r.Endpoint}
            </h1>
            <div className="badge-row">
              {data.scenario && (
                <span className="badge">Senaryo: {data.scenario}</span>
              )}
              <span className="badge">Trace: {r.Trace.slice(0, 12)}</span>
              {d.RecoveredRoot && (
                <span className="badge status-beneficial">Kurtarılan kök</span>
              )}
              {reattachedCount > 0 && (
                <span
                  className="badge status-recommended"
                  title="Üst span’ı eksik olan ön-plan servis alt ağaçları zaman/hedef eşleşmesiyle isteğe yeniden bağlandı"
                >
                  Yeniden bağlanan yetim ({reattachedCount})
                </span>
              )}
              {d.CollapsedInternal > 0 && (
                <span
                  className="badge status-recommended"
                  title="Aynı servis içindeki ara INTERNAL sarmalayıcı span’lar katlanarak altındaki harici RPC/DB çağrıları doğrudan üst span’a bağlandı"
                >
                  Katlanan internal ({d.CollapsedInternal})
                </span>
              )}
              {reconciledCount > 0 && (
                <span className="badge status-recommended">
                  Senkron kurtarılan ({reconciledCount})
                </span>
              )}
              {alignedCount > 0 && (
                <span className="badge status-recommended">
                  Saat hizalanan ({alignedCount})
                </span>
              )}
              {inferredJoinSet.size > 0 && (
                <span className="badge">
                  Çıkarılan join ({inferredJoinSet.size})
                </span>
              )}
              {asyncEntries.length > 0 && (
                <span className="badge status-neutral">
                  İzole async ({asyncEntries.length})
                </span>
              )}
              {omittedEntries.length > 0 && (
                <span className="badge state-failed">
                  Model dışı ({omittedEntries.length})
                </span>
              )}
            </div>
          </div>
          <button
            type="button"
            className="trace-close-btn"
            onClick={() => dialogRef.current?.close()}
          >
            Kapat ✕
          </button>
        </header>

        <div className="trace-summary-bar">
          <div className="trace-latency-hero">
            {o ? (
              <>
                <strong>
                  {latency(o.Baseline.NS)}
                  {data.scenario ? ` → ${latency(o.Simulated.NS)}` : ""}
                </strong>
                {data.scenario && (
                  <span
                    className={`trace-delta-pill ${
                      deltaNS < 0 ? "improved" : deltaNS === 0 ? "zero" : ""
                    }`}
                  >
                    {deltaNS > 0 ? "+" : ""}
                    {latency(deltaNS)}
                  </span>
                )}
              </>
            ) : d.Reason === "" ? (
              <strong>Baseline: {latency(d.Observed)}</strong>
            ) : (
              <>
                <strong>Gözlenen: {latency(d.Observed)}</strong>
                <span className="trace-delta-pill">
                  Dışlandı: {describeExclusion(d.Reason).label}
                </span>
              </>
            )}
          </div>

          <div
            className="trace-tabs"
            role="tablist"
            aria-label="Trace inceleme görünümleri"
          >
            {d.Reason === "" && d.Nodes?.length > 0 && (
              <button
                type="button"
                role="tab"
                aria-selected={studioTab === "flow"}
                onClick={() => setStudioTab("flow")}
              >
                Yürütme Akışı &amp; Kritik Yol
              </button>
            )}
            <button
              type="button"
              role="tab"
              aria-selected={studioTab === "waterfall"}
              onClick={() => setStudioTab("waterfall")}
            >
              Servis &amp; DB Waterfall ({serviceDbSpans.length})
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={studioTab === "diagnostics"}
              onClick={() => setStudioTab("diagnostics")}
            >
              Tanılama &amp; Dışlama ({diagCount})
            </button>
          </div>
        </div>
      </div>

      <div className="trace-body">
        {data.selection && data.selection !== r.Endpoint && (
          <p className="muted">Seçilen sonuç · {data.selection}</p>
        )}
        {data.scenarioReason && (
          <div className="notice-box warn">
            <strong>{describeExclusion(data.scenarioReason).label}:</strong>{" "}
            {describeExclusion(data.scenarioReason).why}{" "}
            <span>{describeExclusion(data.scenarioReason).action}</span>
          </div>
        )}
        {d.Reason !== "" && (
          <div className="notice-box warn">
            <strong>
              Trace model dışı ({describeExclusion(d.Reason).label}):
            </strong>{" "}
            {describeExclusion(d.Reason).why}{" "}
            <span>{describeExclusion(d.Reason).action}</span>
          </div>
        )}
        {data.clockBoundaryResolved && (
          <p className="impact-story">
            Bu dışlama önceki hesaptan. Güncel motor bu trace’i modelleyebiliyor.
            Yeni bir senaryo çalıştırarak güncel sonucu alabilirsiniz.
          </p>
        )}

        {studioTab === "diagnostics" && (
          <>
            {child && parent && (
              <div className="notice-box warn">
                <p>
                  <strong>Saat sınırı uyarısı:</strong> Alt span, doğrudan üst
                  span’ın kayıtlı zaman aralığının dışına taşıyor.
                </p>
                <p>
                  Alt span{" "}
                  <button
                    type="button"
                    onClick={() => {
                      setStudioTab("waterfall");
                      selectSpan(child.ID);
                    }}
                  >
                    {short(child.Service)} · {child.Op}
                  </button>
                  {" · "}Üst span{" "}
                  <button
                    type="button"
                    onClick={() => {
                      setStudioTab("waterfall");
                      selectSpan(parent.ID);
                    }}
                  >
                    {short(parent.Service)} · {parent.Op}
                  </button>
                  {boundary.StartsEarlyNS > 0 &&
                    ` · ${latency(boundary.StartsEarlyNS)} erken başladı`}
                  {boundary.EndsLateNS > 0 &&
                    ` · ${latency(boundary.EndsLateNS)} geç bitti`}
                </p>
              </div>
            )}
            {omittedEntries.length > 0 && (
              <div className="notice-box warn">
                <strong>
                  Model dışı bırakılan belirsiz dallar ({omittedEntries.length}):
                </strong>
                <ul className="diag-list">
                  {omittedEntries.map(([id, reason]) => (
                    <li key={id}>
                      <button
                        type="button"
                        onClick={() => {
                          setStudioTab("waterfall");
                          selectSpan(id);
                        }}
                      >
                        {r.Spans[id]?.Op || id}
                      </button>{" "}
                      ·{" "}
                      {reason === "orphan"
                        ? "Üst span kayıtta yok."
                        : reason === "clock-boundary"
                          ? "Span zamanları saat/tolerans sınırlarını aşıyor."
                          : "Üst isteğin bu dalı bekleyip beklemediği belirsiz."}{" "}
                      Yanıt tahmini bu dalı kapsamıyor.
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {asyncEntries.length > 0 && (
              <details className="diag-group" open>
                <summary>
                  Ön-plan yanıtından izole edilen asenkron dallar (
                  {asyncEntries.length})
                </summary>
                <ul className="diag-list">
                  {asyncEntries.map(([id, reason]) => (
                    <li key={id}>
                      <button
                        type="button"
                        onClick={() => {
                          setStudioTab("waterfall");
                          selectSpan(id);
                        }}
                      >
                        {short(r.Spans[id]?.Service)} · {r.Spans[id]?.Op || id}
                      </button>{" "}
                      ·{" "}
                      {reason === "async-producer"
                        ? "Kafka/mesaj yayını (PRODUCER) yanıtı beklemeyen asenkron dal olarak ayrıldı."
                        : reason === "async-consumer"
                          ? "Mesaj tüketici dalı (CONSUMER) ana yanıttan izole edildi."
                          : reason === "detached-root"
                            ? "Ayrık tüketici / arka plan kökü ana yanıttan izole edildi."
                            : "Üst işlem yanıt döndükten sonra kapanan arka plan dalı izole edildi."}
                    </li>
                  ))}
                </ul>
              </details>
            )}
            {(alignedCount > 0 || reconciledCount > 0 || reattachedCount > 0) && (
              <details className="diag-group" open>
                <summary>
                  Otomatik kurtarma ve saat hizalama ({reattachedCount} yetim +{" "}
                  {reconciledCount} zarf + {alignedCount} RPC saat düzeltmesi)
                </summary>
                <ul className="diag-list">
                  {Object.entries(d.ReattachedOrphans || {}).map(([oid, pid]) => (
                    <li key={`orp-${oid}`}>
                      <button
                        type="button"
                        onClick={() => {
                          setStudioTab("waterfall");
                          selectSpan(oid);
                        }}
                      >
                        {short(r.Spans[oid]?.Service)} · {r.Spans[oid]?.Op || oid}
                      </button>{" "}
                      yetim alt ağacı{" "}
                      <code>{r.Spans[pid]?.Op || pid}</code> altına yeniden bağlandı.
                    </li>
                  ))}
                  {Object.entries(reconciledMap).map(([id, deltaNS]) => (
                    <li key={`rec-${id}`}>
                      <button
                        type="button"
                        onClick={() => {
                          setStudioTab("waterfall");
                          selectSpan(id);
                        }}
                      >
                        {short(r.Spans[id]?.Service)} · {r.Spans[id]?.Op || id}
                      </button>{" "}
                      için {latency(deltaNS)} küçük zaman taşması senkron üst
                      zarfa alındı.
                    </li>
                  ))}
                  {Object.keys(alignedMap).map((id) => (
                    <li key={`aln-${id}`}>
                      <button
                        type="button"
                        onClick={() => {
                          setStudioTab("waterfall");
                          selectSpan(id);
                        }}
                      >
                        {short(r.Spans[id]?.Service)} · {r.Spans[id]?.Op || id}
                      </button>{" "}
                      için ham saat kayması ({alignedMap[id] >= 0 ? "+" : ""}
                      {latency(alignedMap[id])}) eşleşen istemci çağrısı içine
                      hizalandı.
                    </li>
                  ))}
                </ul>
              </details>
            )}
            {diagCount === 0 &&
              alignedCount === 0 &&
              reconciledCount === 0 &&
              reattachedCount === 0 && (
                <p className="muted">
                  Bu trace’te dışlanan dal, saat sınırı uyarısı veya asenkron
                  izolasyon bulunmuyor.
                </p>
              )}
          </>
        )}

        {studioTab === "flow" && d.Reason === "" && d.Nodes?.length > 0 && (
          <>
            {data.scenario && impact && (
              <p className="impact-story">
                {explainImpact(impact, o.Applied, calls)}
              </p>
            )}
            {breakdown && (
              <div className="breakdown-box">
                <h3>Kritik yol süre kırılımı</h3>
                <div className="breakdown-bar" role="img" aria-label="Kritik yol süre dağılımı">
                  {breakdown.localPct > 0 && (
                    <span
                      className="seg-local"
                      style={{ width: breakdown.localPct + "%" }}
                      title={`Yerel işlem: ${latency(breakdown.localNS)}`}
                    />
                  )}
                  {breakdown.rpcPct > 0 && (
                    <span
                      className="seg-rpc"
                      style={{ width: breakdown.rpcPct + "%" }}
                      title={`Servisler arası RPC: ${latency(breakdown.rpcNS)}`}
                    />
                  )}
                  {breakdown.dbPct > 0 && (
                    <span
                      className="seg-db"
                      style={{ width: breakdown.dbPct + "%" }}
                      title={`Veritabanı: ${latency(breakdown.dbNS)}`}
                    />
                  )}
                  {breakdown.addedPct > 0 && (
                    <span
                      className="seg-rtt"
                      style={{ width: breakdown.addedPct + "%" }}
                      title={`Senaryo ek RTT: ${latency(breakdown.addedNS)}`}
                    />
                  )}
                </div>
                <div className="breakdown-legend">
                  <span>
                    <i className="swatch seg-local" /> Yerel CPU:{" "}
                    <strong>{latency(breakdown.localNS)}</strong> ({ms(breakdown.localPct)}%)
                  </span>
                  <span>
                    <i className="swatch seg-rpc" /> Servisler arası RPC:{" "}
                    <strong>{latency(breakdown.rpcNS)}</strong> ({ms(breakdown.rpcPct)}%)
                  </span>
                  <span>
                    <i className="swatch seg-db" /> Veritabanı:{" "}
                    <strong>{latency(breakdown.dbNS)}</strong> ({ms(breakdown.dbPct)}%)
                  </span>
                  {breakdown.addedNS > 0 && (
                    <span>
                      <i className="swatch seg-rtt" /> Senaryo ek RTT:{" "}
                      <strong>+{latency(breakdown.addedNS)}</strong> ({ms(breakdown.addedPct)}%)
                    </span>
                  )}
                </div>
              </div>
            )}

            {criticalStrip.length > 0 && (
              <div className="crit-strip">
                <div className="crit-strip-head">
                  <span>
                    Kritik yol özeti ({criticalStrip.length} adım · en uzun zincir)
                  </span>
                  <small>Adıma tıklayarak Waterfall’da odaklanın</small>
                </div>
                <div className="crit-chain">
                  {criticalStrip.map((ln, idx) => (
                    <React.Fragment key={`cs-${ln.id}`}>
                      {idx > 0 && (
                        <span className="crit-arrow" aria-hidden="true">
                          →
                        </span>
                      )}
                      <button
                        type="button"
                        className={`crit-node-pill ${ln.addNS > 0 ? "added" : ""}`}
                        onClick={() => {
                          selectSpan(ln.spanId);
                          setStudioTab("waterfall");
                        }}
                      >
                        {ln.role !== "join" && (
                          <NodeKindBadge
                            id={ln.role === "db" ? "db/x" : ln.service}
                          />
                        )}
                        <span>{ln.title}</span>
                        {ln.addNS > 0 ? (
                          <strong>+{ms(ln.addNS / 1e6)} ms</strong>
                        ) : ln.simNS > 0 ? (
                          <small>{ms(ln.simNS / 1e6)} ms</small>
                        ) : null}
                      </button>
                    </React.Fragment>
                  ))}
                </div>
              </div>
            )}

            <h3>Execution DAG · yürütme akışı ve paralel bariyerler</h3>
            <DagPlot
              record={r}
              dag={d}
              outcome={o}
              selected={selected}
              select={selectSpan}
            />
            {logical.nodes.length > 0 && (
              <div className="table-wrapper scroll">
                <table>
                  <thead>
                    <tr>
                      <th>Adım</th>
                      <th>Servis / Hedef</th>
                      <th>İşlem</th>
                      <th className="num">Baseline (ms)</th>
                      <th className="num">Ek RTT (ms)</th>
                      <th className="num">Senaryo (ms)</th>
                      <th className="num">Slack (ms)</th>
                      <th>Durum</th>
                    </tr>
                  </thead>
                  <tbody>
                    {logical.nodes.map((ln, idx) => (
                      <tr
                        key={ln.id}
                        className={selected === ln.spanId ? "selected" : ""}
                        onClick={() => selectSpan(ln.spanId)}
                      >
                        <td className="num">{idx + 1}</td>
                        <td>
                          {ln.role !== "join" && (
                            <>
                              <NodeKindBadge
                                id={ln.role === "db" ? "db/x" : ln.service}
                              />{" "}
                            </>
                          )}
                          <strong>{ln.title}</strong>
                        </td>
                        <td>{ln.subtitle}</td>
                        <td className="num">{ms(ln.baseNS / 1e6)}</td>
                        <td className="num">
                          {ln.addNS !== 0 ? `+${ms(ln.addNS / 1e6)}` : "—"}
                        </td>
                        <td className="num">{ms(ln.simNS / 1e6)}</td>
                        <td className="num">{ms(ln.slackNS / 1e6)}</td>
                        <td>
                          <span
                            className={`badge ${
                              ln.status === "critical-new"
                                ? "state-failed"
                                : ln.isCrit
                                  ? "status-recommended"
                                  : ln.status === "critical-old"
                                    ? "status-beneficial"
                                    : ""
                            }`}
                          >
                            {STEP_STATUS_LABELS[ln.status] || ln.status}
                          </span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}

        {studioTab === "waterfall" && (
          <>
            <h3>Waterfall · servis &amp; DB çağrı ağacı ve zaman çizelgesi</h3>
      <div className="waterfall-toolbar">
        <div
          className="segmented"
          role="group"
          aria-label="Waterfall görünüm modu"
        >
          <button
            type="button"
            aria-pressed={waterfallMode === "service-db"}
            onClick={() => setWaterfallMode("service-db")}
          >
            Servis &amp; DB ({serviceDbSpans.length})
          </button>
          <button
            type="button"
            aria-pressed={waterfallMode === "raw"}
            onClick={() => setWaterfallMode("raw")}
          >
            Ham span’lar ({rawOrderedSpans.length})
          </button>
        </div>
        <input
          type="search"
          value={spanSearch}
          placeholder="Span, servis veya hedef ara…"
          aria-label="Waterfall span ara"
          onChange={(e) => setSpanSearch(e.target.value)}
        />
        {alignedCount > 0 && (
          <button
            type="button"
            aria-pressed={alignedView}
            onClick={() => setAlignedView(!alignedView)}
          >
            {alignedView
              ? "Ham kayıtlı saatleri göster"
              : "Hizalanmış model saatlerini göster"}
          </button>
        )}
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
        {visibleSpans.map((row) => {
          const { span: s, depth, dispStart, dispEnd, earlyNS, lateNS } = row;
          const isServiceDb = waterfallMode === "service-db";
          const isCritical = criticalCalls.has(s.ID);
          const isAsync =
            row.isAsync !== undefined
              ? row.isAsync
              : asyncCallSet.has(s.ID) || Boolean(d.AsyncBranches?.[s.ID]);
          const isAligned =
            row.isAligned !== undefined
              ? row.isAligned
              : alignedMap[s.ID] !== undefined;
          const isUnmodeled =
            d.Reason === "" &&
            !isAsync &&
            !Object.hasOwn(d.Bounds || {}, s.ID) &&
            !(row.pairedServer && Object.hasOwn(d.Bounds || {}, row.pairedServer.ID));
          const hasSkew = earlyNS > 0 || lateNS > 0;
          return (
            <button
              type="button"
              key={s.ID}
              className={selected === s.ID ? "active" : ""}
              onClick={() => select(s.ID)}
            >
              <span style={{ paddingLeft: `${Math.min(depth, 8) * 14}px` }}>
                {depth > 0 && <small className="tree-branch">└</small>}
                {isServiceDb ? (
                  <>
                    <NodeKindBadge id={row.nodeId} />{" "}
                    <strong>{row.label}</strong>
                    {row.sublabel && (
                      <small className="muted"> · {row.sublabel}</small>
                    )}
                  </>
                ) : (
                  <>
                    {short(s.Service)} · {s.Op}
                  </>
                )}
                {isCritical && (
                  <small className="badge status-recommended">Kritik</small>
                )}
                {isAligned && (
                  <small className="badge status-beneficial">Hizalı</small>
                )}
                {isAsync && (
                  <small className="badge status-neutral">Async</small>
                )}
                {isUnmodeled && (
                  <small
                    className="badge state-failed"
                    title="Bu çağrı saat/ebeveyn uyuşmazlığı nedeniyle yanıt DAG’ı dışında kaldı"
                  >
                    Model dışı
                  </small>
                )}
                {!isServiceDb && earlyNS > 0 && (
                  <small className="badge state-failed">
                    Erken -{ms(earlyNS / 1e6)} ms
                  </small>
                )}
                {!isServiceDb && lateNS > 0 && (
                  <small className="badge state-failed">
                    {isAsync ? "Taşma" : "Geç"} +{ms(lateNS / 1e6)} ms
                  </small>
                )}
                {!isServiceDb && calls.has(s.ID) && (
                  <>
                    {" → "}
                    <NodeKindBadge id={calls.get(s.ID).Target} />{" "}
                    {short(calls.get(s.ID).Target)}
                  </>
                )}
                {charges.has(s.ID) && (criticalOnly || isServiceDb) && (
                  <small> · +{latency(charges.get(s.ID))}</small>
                )}
              </span>
              <i>
                <b
                  className={
                    hasSkew
                      ? "bar-skew"
                      : isCritical
                        ? "bar-critical"
                        : isAsync
                          ? "bar-async"
                          : ""
                  }
                  style={{
                    left:
                      ((dispStart - timeBounds.start) / timeBounds.duration) *
                        100 +
                      "%",
                    width:
                      Math.max(
                        0.4,
                        ((dispEnd - dispStart) / timeBounds.duration) * 100,
                      ) + "%",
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
        <details>
          <summary>
            Gelişmiş: Ham derleyici segmentleri ({d.Nodes.length} düğüm)
          </summary>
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
        </details>
      )}
          </>
        )}
      </div>
    </dialog>
  );
}
