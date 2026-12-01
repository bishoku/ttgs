import React, { useState, useEffect } from "react";
import { createRoot } from "react-dom/client";
import { request, ms, short } from "./client";
import { decodeIndex } from "./indexWire";
import Topology from "./Topology";
import { Chart } from "./Visuals";
import Trace from "./Trace";
import "./style.css";
const utc = (v) => new Date(v).toISOString().slice(0, 19);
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
    [start, A] = useState("2025-12-01T00:00:00"),
    [end, Z] = useState("2025-12-01T00:02:00"),
    [query, Q] = useState("{}"),
    [target, K] = useState(""),
    [rtt, V] = useState(3),
    [advanced, H] = useState(""),
    [tab, S] = useState("Veri seti");
  const ds = jobs.filter((j) => j.Kind === "dataset" && j.State === "complete"),
    runs = jobs.filter(
      (j) => j.Kind === "run" && j.Dataset === id && j.State === "complete",
    );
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
  useEffect(() => {
    let alive = true;
    request("config")
      .then((c) => {
        if (!alive) return;
        C(c);
        if (!c.source.includes("mocktempo")) {
          A(utc(Date.now() - 300000));
          Z(utc(Date.now()));
        }
      })
      .catch((e) => E(e.message));
    const refresh = () =>
      request("jobs")
        .then((x) => {
          if (alive) J(x);
        })
        .catch((e) => alive && E(e.message));
    refresh();
    const timer = setInterval(refresh, 2000);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);
  useEffect(() => {
    if (!id && ds.length) I(ds[0].ID);
  }, [jobs, id]);
  useEffect(() => {
    let live = true;
    X(null);
    P(null);
    T(null);
    B(null);
    H("");
    if (id)
      request("jobs/" + id + "/index?format=compact-v1")
        .then(decodeIndex)
        .then((x) => {
          if (live) {
            X(x);
            K(
              (x.Edges.find((e) => e.Type === "db") || x.Edges[0])?.Target ||
                "",
            );
          }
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
  const submit = async (path, body) => {
    const x = await request(path, body);
    J(await request("jobs"));
    F("İş başlatıldı · " + x.id.slice(0, 8));
  };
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
  return (
    <>
      <nav>
        <strong>TTGS</strong>
        <span>Trace analizi</span>
        {["Veri seti", "Topoloji", "Simülasyon"].map((n) => (
          <button
            key={n}
            className={tab === n ? "on" : ""}
            onClick={() => S(n)}
          >
            {n}
          </button>
        ))}
      </nav>
      <main>
        <header>
          <div>
            <small>ÇALIŞMA ALANI</small>
            <h1>
              {tab === "Veri seti"
                ? "Trace veri setleri"
                : tab === "Topoloji"
                  ? "Servis bağımlılıkları"
                  : "Gecikme simülasyonu"}
            </h1>
          </div>
          <code>{cfg.tenant || "Tek tenant"}</code>
        </header>
        {err && (
          <aside role="alert">
            {err} <button onClick={() => E("")}>Kapat</button>
          </aside>
        )}
        {info && <p role="status">{info}</p>}
        {tab === "Veri seti" && (
          <>
            <section>
              <header>
                <h2>Tempo kaynağı</h2>
                <button
                  disabled={busy}
                  onClick={() =>
                    action(async () => {
                      await request("connection");
                      F("Tempo araması başarılı");
                    })
                  }
                >
                  Bağlantıyı denetle
                </button>
              </header>
              <code>{cfg.source}</code>
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  action(() =>
                    submit("datasets", {
                      Start: Date.parse(start + "Z") / 1000,
                      End: Date.parse(end + "Z") / 1000,
                      Query: query,
                    }),
                  );
                }}
              >
                <div className="controls">
                  <label>
                    Başlangıç · UTC
                    <input
                      required
                      type="datetime-local"
                      step="1"
                      value={start}
                      onChange={(e) => A(e.target.value)}
                    />
                  </label>
                  <label>
                    Bitiş · UTC
                    <input
                      required
                      type="datetime-local"
                      step="1"
                      value={end}
                      onChange={(e) => Z(e.target.value)}
                    />
                  </label>
                  <label>
                    TraceQL
                    <input value={query} onChange={(e) => Q(e.target.value)} />
                  </label>
                </div>
                <button className="primary" disabled={busy}>
                  Snapshot oluştur
                </button>
              </form>
            </section>
            <section>
              <h2>İş geçmişi</h2>
              {!jobs.length ? (
                <p>Henüz snapshot oluşturulmadı.</p>
              ) : (
                <div className="scroll">
                  <table>
                    <thead>
                      <tr>
                        {["İş", "Tür", "Durum", "İlerleme", ""].map((s, i) => (
                          <th key={i}>{s}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {jobs.map((j) => (
                        <tr key={j.ID}>
                          <td>
                            <code>{j.ID.slice(0, 8)}</code>
                          </td>
                          <td>{j.Kind}</td>
                          <td>
                            {j.State} {j.Error}
                          </td>
                          <td>
                            {j.Done} / {j.Total}
                          </td>
                          <td>
                            {j.State === "complete" ? (
                              <button
                                onClick={() => {
                                  if (j.Kind === "dataset") {
                                    I(j.ID);
                                    R("");
                                    S("Topoloji");
                                  } else {
                                    I(j.Dataset);
                                    S("Simülasyon");
                                    R(j.ID);
                                  }
                                }}
                              >
                                Aç
                              </button>
                            ) : (
                              <button
                                disabled={busy}
                                onClick={() =>
                                  action(() =>
                                    request(
                                      "jobs/" +
                                        j.ID +
                                        "/" +
                                        (["running", "queued"].includes(j.State)
                                          ? "cancel"
                                          : "resume"),
                                      {},
                                    ),
                                  )
                                }
                              >
                                {["running", "queued"].includes(j.State)
                                  ? "İptal"
                                  : "Devam"}
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
          </>
        )}
        {tab !== "Veri seti" && (
          <section>
            <label>
              Snapshot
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
                    {j.ID.slice(0, 8)} · {j.Done} trace ·{" "}
                    {j.Started.slice(0, 19)}
                  </option>
                ))}
              </select>
            </label>
          </section>
        )}
        {index && tab === "Topoloji" && (
          <>
            <section>
              <label>
                Topoloji senaryosu
                <select value={run} onChange={(e) => R(e.target.value)}>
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
            />
            <section>
              <h2>Giriş işlemleri</h2>
              {Object.entries(index.Endpoints).map(([k, v]) => (
                <p key={k}>
                  <button onClick={() => showTrace(index.Examples[k])}>
                    {k}
                  </button>{" "}
                  {Object.entries(v)
                    .map(([name, n]) => name + " " + n)
                    .join(" · ")}
                </p>
              ))}
            </section>
          </>
        )}
        {index && tab === "Simülasyon" && (
          <>
            <section>
              <h2>RTT senaryosu</h2>
              <div className="controls">
                <label>
                  Hedef
                  <select value={target} onChange={(e) => K(e.target.value)}>
                    {[...new Set(index.Edges.map((e) => e.Target))]
                      .sort()
                      .map((k) => (
                        <option key={k}>{k}</option>
                      ))}
                  </select>
                </label>
                <label>
                  Çağrı başına ek RTT (ms)
                  <input
                    type="number"
                    min="0"
                    step=".1"
                    value={rtt}
                    onChange={(e) => V(e.target.value)}
                  />
                </label>
              </div>
              <details>
                <summary>Çoklu kural ve DC yerleşimi · JSON</summary>
                <textarea
                  aria-label="Senaryo JSON"
                  placeholder={'{"Name":"taşıma","Rules":[]}'}
                  value={advanced}
                  onChange={(e) => H(e.target.value)}
                />
              </details>
              <button
                className="primary"
                disabled={busy || (!target && !advanced)}
                onClick={() =>
                  action(() =>
                    submit("runs", {
                      Dataset: id,
                      Scenario: advanced
                        ? JSON.parse(advanced)
                        : {
                            Name: short(target) + " +" + rtt + " ms",
                            Rules: [
                              { Target: target, AdditionalRTTMS: Number(rtt) },
                            ],
                          },
                    }),
                  )
                }
              >
                Senaryoyu çalıştır
              </button>
            </section>
            <section>
              <h2>Sonuçlar</h2>
              <label>
                Tamamlanan senaryo
                <select value={run} onChange={(e) => R(e.target.value)}>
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
                      ["Ortalama artış", ms(report.Overall.MeanDelta) + " ms"],
                      ["P95 değişimi", ms(report.Overall.P95Change) + " ms"],
                      ["Eşleşen çağrı", report.Matched],
                    ].map(([l, v]) => (
                      <article key={l}>
                        <small>{l}</small>
                        <strong>{v}</strong>
                      </article>
                    ))}
                  </div>
                  <Chart stats={report.Overall} />
                  <p>
                    {report.Scope} · dışlanan{" "}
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
                  {Object.entries(report.DB).map(([k, v]) => (
                    <p key={k}>
                      {k} · {v.Matched}/{v.Calls} eşleşme · {v.Critical} kritik
                      işlem
                    </p>
                  ))}
                  <label>
                    Karşılaştırılacak senaryo
                    <select
                      defaultValue=""
                      key={run}
                      onChange={(e) => {
                        const other = e.target.value;
                        if (other)
                          action(async () =>
                            B(
                              await request("compare?a=" + run + "&b=" + other),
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
                    <p>
                      P95 değişimi · A {ms(compare[0].Overall.P95Change)} ms / B{" "}
                      {ms(compare[1].Overall.P95Change)} ms
                    </p>
                  )}
                </>
              )}
            </section>
          </>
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
  return (
    <>
      <h3>{title}</h3>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              {[
                "İşlem",
                "N",
                "P95 önce → sonra (ms)",
                "ΔP95 (ms)",
                "P95(Δ) (ms)",
                "ΣwΔ (ms)",
                "%95 GA",
                "",
              ].map((s, i) => (
                <th key={i}>{s}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map(({ Name, Stats: s }) => (
              <tr key={Name}>
                <td>{Name}</td>
                <td>{s.N}</td>
                <td>
                  {ms(s.Baseline.P95)} → {ms(s.Simulated.P95)}
                </td>
                <td>{ms(s.P95Change)}</td>
                <td>{ms(s.Delta.P95)}</td>
                <td>{ms(s.WeightedTotal)}</td>
                <td>{s.CI95?.map(ms).join(" – ") || "—"}</td>
                <td>
                  <button onClick={() => inspect(s.Example, Name)}>
                    {s.Delta.P95 === 0 && s.WeightedTotal === 0
                      ? "Örnek isteği aç"
                      : title === "İç servis etkisi"
                        ? "En çok yavaşlayan çağrının isteğini aç"
                        : "En çok yavaşlayan isteği aç"}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
createRoot(document.getElementById("root")).render(<App />);
