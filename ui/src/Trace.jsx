import React, { useState } from "react";
import { DagPlot } from "./Visuals";
import { ms, short } from "./client";
const latency = (ns) =>
  ns > 0 && ns < 1e6
    ? ns.toLocaleString("tr-TR") + " ns"
    : (ns / 1e6).toLocaleString("tr-TR", { maximumFractionDigits: 6 }) + " ms";
export default function Trace({ data, onClose }) {
  const { Record: r, DAG: d } = data.trace,
    o = data.outcome,
    impact = data.pathImpact;
  const [selected, select] = useState(r.Root);
  const spans = Object.values(r.Spans).sort(
    (a, b) => a.Start - b.Start || a.ID.localeCompare(b.ID),
  );
  const start = Math.min(...spans.map((s) => s.Start)),
    duration = Math.max(1, ...spans.map((s) => s.End - start));
  const before = new Set(o?.Baseline.Path || []),
    after = new Set(o?.Simulated.Path || []);
  return (
    <dialog open aria-label="Trace ayrıntısı">
      <header>
        <h2>{r.Endpoint}</h2>
        <button onClick={onClose}>Kapat</button>
      </header>
      <code>{r.Trace}</code>
      <p>
        {o
          ? ms(o.Baseline.NS / 1e6) + " → " + ms(o.Simulated.NS / 1e6) + " ms"
          : "Dışlama · " + d.Reason}
      </p>
      {impact?.MatchedRTTNS > 0 && (
        <p>
          Eşleşen çağrılara toplam {latency(impact.MatchedRTTNS)} eklendi.
          Seçilen senaryo yolunda ek süre {latency(impact.PathAddedNS)},
          bu yolun başlangıçtaki süre farkı {latency(impact.PathHeadroomNS)}.
          Kök gecikmesindeki artış {latency(impact.RootDeltaNS)}.
          {impact.PathChanged && " Seçilen kritik yol değişti."}
          {impact.ScenarioHasTies && " Senaryoda eşit süreli kritik yollar var."}
        </p>
      )}
      <h3>Waterfall</h3>
      <div className="scroll waterfall">
        {spans.map((s) => (
          <button
            key={s.ID}
            className={selected === s.ID ? "active" : ""}
            onClick={() => select(s.ID)}
          >
            <span>
              {short(s.Service)} · {s.Op}
            </span>
            <i>
              <b
                style={{
                  left: ((s.Start - start) / duration) * 100 + "%",
                  width:
                    Math.max(0.4, ((s.End - s.Start) / duration) * 100) + "%",
                }}
              />
            </i>
            <small>{ms((s.End - s.Start) / 1e6)} ms</small>
          </button>
        ))}
      </div>
      {o && (
        <>
          <h3>Execution DAG</h3>
          <DagPlot
            nodes={d.Nodes}
            before={before}
            after={after}
            selected={selected}
            select={select}
          />
          <p>
            Seçili span · {selected}{" "}
            {o.Applied[selected] && " · kural " + o.Applied[selected].Rule}
          </p>
          <div className="scroll">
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
                    onClick={() => select(n.Span)}
                  >
                    <td>{i}</td>
                    <td>{n.Pred?.join(", ") || "—"}</td>
                    <td>
                      {short(n.Service)} · {n.Role}
                    </td>
                    <td>{before.has(i) ? "●" : ""}</td>
                    <td>{after.has(i) ? "●" : ""}</td>
                    <td>{ms(o.Simulated.Slack[i] / 1e6)}</td>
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
