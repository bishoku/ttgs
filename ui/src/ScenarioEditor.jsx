import React, { useState } from "react";
import { short } from "./client";

export default function ScenarioEditor({ edges, busy, launch }) {
  const targets = React.useMemo(() => [...new Set(edges.map(e => e.Target))].sort(), [edges]);
  const [rows, setRows] = useState(() => targets.length
    ? [{ target: edges.find(e => e.Type === "db")?.Target || targets[0], ms: "3" }]
    : []);
  const [jsonMode, setJsonMode] = useState(false);
  const [json, setJson] = useState("");
  const [error, setError] = useState("");
  const selected = new Set(rows.map(row => row.target));
  const available = targets.filter(target => !selected.has(target));
  function update(index, patch) {
    setRows(rows.map((row, i) => i === index ? { ...row, ...patch } : row));
  }
  function submit(event) {
    event.preventDefault();
    setError("");
    let scenario;
    if (jsonMode) {
      try { scenario = JSON.parse(json); }
      catch { setError("JSON okunamadı. Tırnakları, virgülleri ve parantezleri kontrol edin."); return; }
      if (!scenario || Array.isArray(scenario) || typeof scenario !== "object") {
        setError("Senaryoyu bir JSON nesnesi olarak girin."); return;
      }
    } else {
      scenario = {
        Name: rows.map(row => short(row.target) + " +" + row.ms + " ms").join(", "),
        Rules: rows.map(row => ({ Target: row.target, AdditionalRTTMS: Number(row.ms) })),
      };
    }
    launch(scenario);
  }
  return <section>
    <h2>RTT senaryosu</h2>
    <p>Seçtiğiniz hedefe yapılan her çağrıya gidiş-dönüş süresi (RTT) ekleyin. Simülasyon kayıtlı isteklerin kritik yolunu yeniden hesaplar ve yanıt sürelerini karşılaştırır.</p>
    <form onSubmit={submit}>
      <fieldset disabled={busy} className="scenario-fields">
        <label className="mode-toggle"><input type="checkbox" checked={jsonMode}
          onChange={e => { setJsonMode(e.target.checked); setError(""); }} /> Gelişmiş kuralları JSON ile gir</label>
        {jsonMode ? <label>Senaryo JSON
          <textarea required value={json} placeholder={'{"Name":"Taşıma","Rules":[]}'}
            onChange={e => { setJson(e.target.value); setError(""); }} />
        </label> : <>
          {rows.map((row, i) => <div className="controls rule-row" key={i}>
            <label>Hedef servis veya veritabanı
              <select value={row.target} onChange={e => update(i, { target: e.target.value })}>
                {targets.filter(target => target === row.target || !selected.has(target)).map(target =>
                  <option key={target}>{target}</option>)}
              </select>
            </label>
            <label>Çağrı başına ek RTT (ms)
              <input type="number" min="0" max="86400000" step="any" required value={row.ms}
                onChange={e => update(i, { ms: e.target.value })} />
            </label>
            <button type="button" aria-label={short(row.target) + " hedefini kaldır"}
              onClick={() => setRows(rows.filter((_, n) => n !== i))}>Kaldır</button>
          </div>)}
          <button type="button" disabled={!available.length}
            onClick={() => setRows([...rows, { target: available[0], ms: "3" }])}>+ Hedef ekle</button>
          {!targets.length && <p>Bu snapshot içinde gecikme uygulanabilecek bir çağrı hedefi bulunamadı.</p>}
        </>}
        {error && <p role="alert">{error}</p>}
        <div><button className="primary" disabled={jsonMode ? !json.trim() : !rows.length}>Senaryoyu çalıştır</button></div>
      </fieldset>
    </form>
  </section>;
}
