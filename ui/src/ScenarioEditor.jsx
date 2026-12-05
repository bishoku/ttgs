import React, { useEffect, useId, useMemo, useState } from "react";
import { short, typedShort } from "./client";
import { NodeChip, NodeKindBadge } from "./NodeTag";

export default function ScenarioEditor({
  edges,
  nodes = [],
  busy,
  pendingTarget,
  onConsumePendingTarget,
  launch,
}) {
  const catalogNodes = useMemo(() => {
    const s = new Set(nodes);
    for (const e of edges) {
      s.add(e.Source);
      s.add(e.Target);
    }
    return [...s]
      .filter((n) => n && n !== "unknown" && !n.endsWith("/unknown"))
      .sort();
  }, [edges, nodes]);

  const targets = useMemo(
    () =>
      [...new Set(edges.map((e) => e.Target))]
        .filter((n) => n && n !== "unknown" && !n.endsWith("/unknown"))
        .sort(),
    [edges],
  );
  const rpcServices = useMemo(
    () => catalogNodes.filter((n) => !n.startsWith("db/")),
    [catalogNodes],
  );
  const outboundSources = useMemo(
    () => new Set(edges.map((e) => e.Source)),
    [edges],
  );

  const defaultTarget =
    edges.find((e) => e.Type === "db")?.Target || targets[0] || "";

  const [mode, setMode] = useState("rules");
  const [rows, setRows] = useState(() =>
    defaultTarget
      ? [
          {
            kind: "target",
            source: "",
            target: defaultTarget,
            direction: "both",
            ms: "3",
            mult: "1",
          },
        ]
      : [],
  );
  const [dcRTT, setDcRTT] = useState("3");
  const [dcSearch, setDcSearch] = useState("");
  const [dcMoved, setDcMoved] = useState(() =>
    defaultTarget ? [defaultTarget] : [],
  );
  const [causalMode, setCausalMode] = useState("standard");
  const [json, setJson] = useState("");
  const [error, setError] = useState("");

  const targetsListId = useId();
  const sourcesListId = useId();
  const servicesListId = useId();

  useEffect(() => {
    if (!pendingTarget) return;
    setMode("rules");
    const isDB = pendingTarget.startsWith("db/");
    const nextKind = isDB ? "target" : "service";
    setRows((prev) => {
      if (
        prev.some(
          (r) =>
            (r.kind === "target" || r.kind === "service") &&
            r.target === pendingTarget,
        )
      ) {
        return prev;
      }
      return [
        ...prev,
        {
          kind: nextKind,
          source: "",
          target: pendingTarget,
          direction: "both",
          ms: "3",
          mult: "1",
        },
      ];
    });
    onConsumePendingTarget?.();
  }, [pendingTarget]);

  const dcFilteredNodes = useMemo(() => {
    const q = dcSearch.trim().toLowerCase();
    const sorted = [...catalogNodes].sort((a, b) => {
      const aMoved = dcMoved.includes(a) ? 0 : 1;
      const bMoved = dcMoved.includes(b) ? 0 : 1;
      if (aMoved !== bMoved) return aMoved - bMoved;
      const aDB = a.startsWith("db/") ? 0 : 1;
      const bDB = b.startsWith("db/") ? 0 : 1;
      if (aDB !== bDB) return aDB - bDB;
      return a.localeCompare(b);
    });
    if (!q) return sorted.slice(0, 120);
    return sorted.filter((n) => n.toLowerCase().includes(q)).slice(0, 120);
  }, [catalogNodes, dcSearch, dcMoved]);

  function updateRow(index, patch) {
    setRows((prev) =>
      prev.map((row, i) => (i === index ? { ...row, ...patch } : row)),
    );
  }

  function buildScenarioFromRules() {
    const rules = [];
    for (const row of rows) {
      const val = Number(row.ms);
      const mult = Number(row.mult || 1);
      if (!Number.isFinite(mult) || mult <= 0 || mult > 100) {
        throw new Error("RTT çarpanı (0, 100] aralığında olmalıdır.");
      }
      const multField = Math.abs(mult - 1) > 1e-6 ? { RTTMultiplier: mult } : {};
      if (row.kind === "service") {
        if (!row.target) throw new Error("Servis seçimi gerekli.");
        rules.push({
          Service: row.target,
          Direction: row.direction || "both",
          AdditionalRTTMS: val,
          ...multField,
        });
      } else if (row.kind === "pair") {
        if (!row.source || !row.target)
          throw new Error("Çift kuralı için hem kaynak hem hedef seçin.");
        rules.push({
          Source: row.source,
          Target: row.target,
          AdditionalRTTMS: val,
          ...multField,
        });
      } else {
        if (!row.target) throw new Error("Hedef seçimi gerekli.");
        rules.push({
          Target: row.target,
          AdditionalRTTMS: val,
          ...multField,
        });
      }
    }
    const dirLabel = {
      both: "gelen+giden",
      inbound: "gelen",
      outbound: "giden",
    };
    return {
      Name: rows
        .map((row) => {
          const m = Number(row.mult || 1);
          const mSuffix = Math.abs(m - 1) > 1e-6 ? ` ×${m}` : "";
          return row.kind === "pair"
            ? `${typedShort(row.source)}→${typedShort(row.target)} +${row.ms} ms${mSuffix}`
            : row.kind === "service"
              ? `${typedShort(row.target)} (${dirLabel[row.direction] || "gelen+giden"}) +${row.ms} ms${mSuffix}`
              : `${typedShort(row.target)} +${row.ms} ms${mSuffix}`;
        })
        .join(", "),
      Rules: rules,
      StrictAsync: causalMode === "strict" || undefined,
      BestEffort: causalMode === "best_effort" || undefined,
    };
  }

  function buildScenarioFromDC() {
    const rtt = Number(dcRTT);
    if (!Number.isFinite(rtt) || rtt < 0) {
      throw new Error("Geçerli bir DC ek RTT (ms) girin.");
    }
    if (!dcMoved.length) {
      throw new Error("Taşınacak en az bir servis veya veritabanı seçin.");
    }
    const after = {};
    for (const id of dcMoved) after[id] = "dc2";
    const summary =
      dcMoved.length <= 2
        ? dcMoved.map(typedShort).join(" + ")
        : `${typedShort(dcMoved[0])} +${dcMoved.length - 1} diğer`;
    return {
      Name: `DC2 taşıma (${summary}, ${rtt} ms)`,
      StrictAsync: causalMode === "strict" || undefined,
      BestEffort: causalMode === "best_effort" || undefined,
      Network: {
        DefaultDC: "dc1",
        Before: {},
        After: after,
        RTT: {
          dc1: { dc1: 0, dc2: rtt },
          dc2: { dc1: rtt, dc2: 0 },
        },
      },
    };
  }

  function submit(event) {
    event.preventDefault();
    setError("");
    let scenario;
    try {
      if (mode === "json") {
        scenario = JSON.parse(json);
        if (!scenario || Array.isArray(scenario) || typeof scenario !== "object") {
          setError("Senaryoyu bir JSON nesnesi olarak girin.");
          return;
        }
      } else if (mode === "dc") {
        scenario = buildScenarioFromDC();
      } else {
        scenario = buildScenarioFromRules();
      }
    } catch (e) {
      setError(
        e instanceof SyntaxError
          ? "JSON okunamadı. Tırnakları, virgülleri ve parantezleri kontrol edin."
          : e.message,
      );
      return;
    }
    launch(scenario);
  }

  function switchMode(next) {
    setError("");
    if (next === "json" && !json.trim()) {
      try {
        const preview =
          mode === "dc" ? buildScenarioFromDC() : buildScenarioFromRules();
        setJson(JSON.stringify(preview, null, 2));
      } catch {}
    }
    setMode(next);
  }

  return (
    <section>
      <div className="section-head">
        <div>
          <h2>RTT ve taşıma senaryosu</h2>
          <p className="muted">
            Hedef/bağlantı bazında ek RTT kuralları girin veya bir DC2 taşıma
            grubu tanımlayıp tüm kritik yolları yeniden hesaplayın.
          </p>
        </div>
        <div className="segmented" role="group" aria-label="Senaryo düzenleme modu">
          <button
            type="button"
            aria-pressed={mode === "rules"}
            onClick={() => switchMode("rules")}
          >
            Hedef / bağlantı kuralları
          </button>
          <button
            type="button"
            aria-pressed={mode === "dc"}
            onClick={() => switchMode("dc")}
          >
            DC taşıma editörü
          </button>
          <button
            type="button"
            aria-pressed={mode === "json"}
            onClick={() => switchMode("json")}
          >
            Gelişmiş JSON
          </button>
        </div>
      </div>

      <datalist id={targetsListId}>
        {targets.map((t) => (
          <option key={t} value={t} />
        ))}
      </datalist>
      <datalist id={sourcesListId}>
        {catalogNodes.map((n) => (
          <option key={n} value={n} />
        ))}
      </datalist>
      <datalist id={servicesListId}>
        {rpcServices.map((s) => (
          <option key={s} value={s} />
        ))}
      </datalist>

      <form onSubmit={submit}>
        <fieldset disabled={busy} className="scenario-fields">
          {mode === "rules" && (
            <>
              {rows.map((row, i) => {
                const microAsTarget =
                  row.kind === "target" &&
                  row.target &&
                  !row.target.startsWith("db/") &&
                  outboundSources.has(row.target);
                return (
                  <React.Fragment key={i}>
                    <div className="controls rule-row">
                      <label>
                        Kural tipi
                        <select
                          value={row.kind}
                          onChange={(e) => {
                            const nextKind = e.target.value;
                            updateRow(i, {
                              kind: nextKind,
                              target:
                                nextKind === "service"
                                  ? row.target && !row.target.startsWith("db/")
                                    ? row.target
                                    : rpcServices[0] || ""
                                  : row.target || defaultTarget,
                            });
                          }}
                        >
                          <option value="target">
                            Yalnız Hedefe Gelen (DB / Servis)
                          </option>
                          <option value="service">
                            Servis Taşıma (Gelen + Giden RPC/DB)
                          </option>
                          <option value="pair">Kaynak → Hedef Çifti</option>
                        </select>
                      </label>
                      {row.kind === "pair" && (
                        <label>
                          <span>
                            Kaynak servis{" "}
                            {row.source && <NodeKindBadge id={row.source} />}
                          </span>
                          <input
                            list={sourcesListId}
                            required
                            value={row.source}
                            placeholder="Kaynak servis ara…"
                            onChange={(e) =>
                              updateRow(i, { source: e.target.value })
                            }
                          />
                        </label>
                      )}
                      <label>
                        <span>
                          {row.kind === "service"
                            ? "Servis"
                            : "Hedef servis veya veritabanı"}{" "}
                          {row.target && <NodeKindBadge id={row.target} />}
                        </span>
                        <input
                          list={
                            row.kind === "service" ? servicesListId : targetsListId
                          }
                          required
                          value={row.target}
                          placeholder="Hedef ara veya seç…"
                          onChange={(e) => updateRow(i, { target: e.target.value })}
                        />
                      </label>
                      {row.kind === "service" && (
                        <label>
                          Yön
                          <select
                            value={row.direction}
                            onChange={(e) =>
                              updateRow(i, { direction: e.target.value })
                            }
                          >
                            <option value="both">
                              both (gelen + giden DB/RPC)
                            </option>
                            <option value="inbound">inbound (yalnız gelen)</option>
                            <option value="outbound">
                              outbound (giden DB/RPC)
                            </option>
                          </select>
                        </label>
                      )}
                      <label>
                        Çağrı başına ek RTT (ms)
                        <input
                          type="number"
                          min="0"
                          max="86400000"
                          step="any"
                          required
                          value={row.ms}
                          onChange={(e) => updateRow(i, { ms: e.target.value })}
                        />
                      </label>
                      <label className="mult-field" title="Sorgu başı network turu (örn. büyük JDBC fetch için 2×)">
                        RTT çarpanı
                        <input
                          type="number"
                          min="0.1"
                          max="100"
                          step="any"
                          value={row.mult ?? "1"}
                          onChange={(e) => updateRow(i, { mult: e.target.value })}
                        />
                      </label>
                      <button
                        type="button"
                        aria-label={short(row.target) + " hedefini kaldır"}
                        onClick={() => setRows(rows.filter((_, n) => n !== i))}
                      >
                        Kaldır
                      </button>
                    </div>
                    {microAsTarget && (
                      <div className="rule-hint">
                        <span>
                          Not: <strong>Yalnız Hedefe Gelen</strong> seçiliyken{" "}
                          <code>{short(row.target)}</code> servisine yalnızca gelen
                          çağrılar gecikir; bu servisin yaptığı giden DB/RPC
                          çağrıları dahil edilmez.
                        </span>
                        <button
                          type="button"
                          onClick={() =>
                            updateRow(i, {
                              kind: "service",
                              direction: "both",
                            })
                          }
                        >
                          Servis Taşıma (Gelen + Giden) yap
                        </button>
                      </div>
                    )}
                  </React.Fragment>
                );
              })}
              <button
                type="button"
                disabled={!targets.length && !catalogNodes.length}
                onClick={() =>
                  setRows([
                    ...rows,
                    {
                      kind: "target",
                      source: "",
                      target:
                        targets.find((t) => !rows.some((r) => r.target === t)) ||
                        defaultTarget,
                      direction: "both",
                      ms: "3",
                      mult: "1",
                    },
                  ])
                }
              >
                + Kural ekle
              </button>
              {!targets.length && (
                <p>
                  Bu snapshot içinde gecikme uygulanabilecek bir çağrı hedefi
                  bulunamadı.
                </p>
              )}
            </>
          )}

          {mode === "dc" && (
            <div className="dc-editor">
              <div className="controls">
                <label>
                  DC1 ↔ DC2 arası ek RTT (ms)
                  <input
                    type="number"
                    min="0"
                    max="86400000"
                    step="any"
                    required
                    value={dcRTT}
                    onChange={(e) => setDcRTT(e.target.value)}
                  />
                </label>
                <label>
                  Taşınacak servis / DB ara
                  <input
                    type="search"
                    value={dcSearch}
                    placeholder="İsim veya namespace filtrele…"
                    onChange={(e) => setDcSearch(e.target.value)}
                  />
                </label>
              </div>
              <p className="muted">
                Seçili <strong>{dcMoved.length}</strong> bileşen{" "}
                <code>dc2</code> veri merkezine taşınır; diğer tüm bileşenler{" "}
                <code>dc1</code> içinde kalır.
              </p>
              {dcMoved.length > 0 && (
                <div className="badge-row">
                  {dcMoved.map((nid) => (
                    <NodeChip
                      key={nid}
                      id={nid}
                      onRemove={() =>
                        setDcMoved(dcMoved.filter((x) => x !== nid))
                      }
                    />
                  ))}
                </div>
              )}
              <div className="check-grid scroll-sm">
                {dcFilteredNodes.map((id) => {
                  const checked = dcMoved.includes(id);
                  return (
                    <label key={id} className="check-item">
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={(e) =>
                          setDcMoved(
                            e.target.checked
                              ? [...dcMoved, id]
                              : dcMoved.filter((x) => x !== id),
                          )
                        }
                      />
                      <span>
                        <NodeKindBadge id={id} /> <code>{id}</code>
                      </span>
                    </label>
                  );
                })}
              </div>
            </div>
          )}

          {mode === "json" && (
            <label>
              Senaryo JSON
              <textarea
                required
                value={json}
                placeholder={'{"Name":"Taşıma","Rules":[]}'}
                onChange={(e) => {
                  setJson(e.target.value);
                  setError("");
                }}
              />
            </label>
          )}

          <label className="mode-toggle">
            Nedensellik ve belirsiz dal politikası
            <select
              value={causalMode}
              onChange={(e) => setCausalMode(e.target.value)}
            >
              <option value="standard">
                Standart (Senkron zarf kurtarma + Kafka/PRODUCER async izolasyonu)
              </option>
              <option value="best_effort">
                Esnek / Best-Effort (Kısmi veya orphan belirsizliklerinde de bağlı yolu simüle et)
              </option>
              <option value="strict">
                Katı (Async veya belirsiz dal hedefle eşleşirse isteği dışla)
              </option>
            </select>
          </label>

          {error && <p role="alert">{error}</p>}
          <div>
            <button
              className="primary"
              disabled={
                mode === "json"
                  ? !json.trim()
                  : mode === "dc"
                    ? !dcMoved.length
                    : !rows.length
              }
            >
              Senaryoyu çalıştır
            </button>
          </div>
        </fieldset>
      </form>
    </section>
  );
}
