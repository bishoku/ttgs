import React from "react";

export const EXCLUSION_CATALOG = {
  "clock-boundary": {
    label: "Saat / zarf sınırı aşımı",
    severity: "warn",
    why: "Alt span zaman aralığı üst span’ın sınırlarını kabul edilebilir saat farkı toleransının ötesinde aşıyor.",
    action:
      "Snapshot’ı güncel motorla yeniden oluşturun veya simülasyonda Esnek (Best-Effort) politikasını deneyin.",
  },
  "uncertain-response-dependency": {
    label: "Belirsiz yanıt bağımlılığı",
    severity: "warn",
    why: "Senaryoda hedeflenen çağrı, ana yanıtın bekleyip beklemediği kesinleşmeyen bir dal (yetim veya taşan dal) içinde yer alıyor.",
    action:
      "Senaryo editöründe «Esnek / Best-Effort» modunu seçerek bağlı kritik yolu yine de simüle edebilirsiniz.",
  },
  orphan: {
    label: "Yetim span (eksik üst span)",
    severity: "warn",
    why: "Trace içindeki span’ların üst span’ı kayıtta yok ve bağlı kritik yolda modelleyecek çağrı bulunamadı.",
    action:
      "Ara proxy/gateway enstrümantasyonunu veya Tempo örnekleme (tail sampling) ayarlarını kontrol edin.",
  },
  "multiple-roots": {
    label: "Birden fazla kök span",
    severity: "error",
    why: "Aynı trace ID içinde birbirine bağlı olmayan birden fazla baskın kök span bulunuyor.",
    action:
      "İstek sınırlarında trace context propagation (W3C traceparent) başlıklarının doğru aktarıldığını doğrulayın.",
  },
  "missing-root": {
    label: "Kök span eksik",
    severity: "error",
    why: "Trace kaydında giriş (root) span’ı bulunamadı.",
    action:
      "Tempo ingestion penceresini genişleterek veya tam trace export alarak yeniden deneyin.",
  },
  "baseline-error": {
    label: "Baseline tutarlılık sapması",
    severity: "error",
    why: "Derlenen DAG süresi, gözlenen kök istek süresinden %1’den fazla saptı.",
    action:
      "İlgili trace’i açıp Ham span’lar görünümünde negatif/çakışan zaman damgalarını inceleyin.",
  },
  "unresolved-async": {
    label: "Çözümlenemeyen asenkron dal",
    severity: "warn",
    why: "Mesaj kuyruğu veya bağlantılı (linked) asenkron dalın ana yanıtı bekleyip beklemediği belirlenemedi.",
    action:
      "Snapshot’ı güncel motorla yeniden oluşturun (ttgs-9 asenkron Kafka/MQ producer’larını otomatik izole eder).",
  },
  "unresolved-join": {
    label: "Çözümlenemeyen paralel birleşme",
    severity: "warn",
    why: "Çakışan dalların paralel bariyer (join) davranışı eski motor sürümünde belirlenemedi.",
    action: "Snapshot’ı güncel motorla yeniden oluşturun.",
  },
  negative: {
    label: "Negatif span süresi",
    severity: "error",
    why: "En az bir span’ın bitiş zamanı başlangıç zamanından önce görünüyor.",
    action: "Servis saat senkronizasyonunu (NTP) ve SDK zamanlayıcı ayarlarını kontrol edin.",
  },
  cycle: {
    label: "Döngüsel span bağlantısı",
    severity: "error",
    why: "Span ebeveyn-çocuk ilişkilerinde döngü (cycle) tespit edildi.",
    action: "Trace enstrümantasyonunda span ID çakışması olup olmadığını kontrol edin.",
  },
  conflict: {
    label: "Çakışan span kaydı",
    severity: "error",
    why: "Aynı span ID farklı özelliklerle birden fazla kez kaydedilmiş.",
    action: "Collector çoğaltma / retry yapılandırmasını kontrol edin.",
  },
  "ambiguous-server": {
    label: "Belirsiz sunucu eşleşmesi",
    severity: "warn",
    why: "Tek bir istemci çağrısı altında birbiriyle çakışan birden fazla sunucu span’ı eşleşti.",
    action: "İlgili istemci kütüphanesinde retry span’larının ayrı child span ürettiğini doğrulayın.",
  },
};

export function describeExclusion(code) {
  return (
    EXCLUSION_CATALOG[code] || {
      label: code,
      severity: "warn",
      why: "Bu trace kaydı nedensellik kuralları nedeniyle simülasyon dışı bırakıldı.",
      action: "Örnek trace’i açarak span zamanlamasını ve üst-alt ilişkilerini inceleyin.",
    }
  );
}

const CAUSAL_META = [
  ["collapsed-internal", "Katlanan internal", "Aynı servis içindeki ara sarmalayıcılar katlandı"],
  ["reattached-orphan", "Yeniden bağlanan yetim", "Üst span’ı eksik ön-plan alt ağaçları yeniden bağlandı"],
  ["aligned-rpc", "Saat hizalanan RPC", "Servisler arası saat kayması hizalandı"],
  ["reconciled-sync", "Senkron zarf kurtarılan", "Küçük zarf taşmaları senkron kurtarıldı"],
  ["async-isolated", "İzole async dal", "Kafka/MQ/arka plan dalları ana yanıttan izole edildi"],
  ["inferred-join", "Çıkarılan paralel join", "Çakışan dallar paralel bariyer olarak modellendi"],
  ["recovered-root", "Kurtarılan kök", "Eksik veya çoklu kök tek baskın köke indirgendi"],
];

export default function TraceHealth({
  title = "Trace uygunluk ve dışlama analizi",
  eligible = 0,
  partial = 0,
  excludedMap = {},
  causalStats = null,
  quality = null,
  compact = false,
}) {
  const excludedEntries = Object.entries(excludedMap || {})
    .filter(([, n]) => n > 0)
    .sort((a, b) => b[1] - a[1]);
  const excludedTotal = excludedEntries.reduce((sum, [, n]) => sum + n, 0);
  const fullEligible = Math.max(0, eligible);
  const total = fullEligible + partial + excludedTotal;

  const pct = (n) => (total > 0 ? Math.round((n * 1000) / total) / 10 : 0);
  const causalItems = CAUSAL_META.filter(([k]) => (causalStats?.[k] ?? 0) > 0);

  return (
    <div className={`health-panel ${compact ? "compact" : ""}`}>
      <div className="health-head">
        <div>
          <h3>{title}</h3>
          <p className="muted">
            {total > 0
              ? `Toplam ${total.toLocaleString("tr-TR")} trace incelendi · %${pct(fullEligible + partial)} simülasyona uygun`
              : "Henüz trace istatistiği yok."}
          </p>
        </div>
        {total > 0 && (
          <div className="health-pills">
            <span className="health-pill ok">
              <i /> Tam uygun: <strong>{fullEligible.toLocaleString("tr-TR")}</strong>
            </span>
            {partial > 0 && (
              <span className="health-pill partial">
                <i /> Kısmi / kurtarılan: <strong>{partial.toLocaleString("tr-TR")}</strong>
              </span>
            )}
            <span className={`health-pill ${excludedTotal > 0 ? "bad" : "neutral"}`}>
              <i /> Dışlanan: <strong>{excludedTotal.toLocaleString("tr-TR")}</strong>
            </span>
          </div>
        )}
      </div>

      {total > 0 && (
        <div className="funnel-bar" role="img" aria-label={`Uygunluk dağılımı: ${fullEligible} tam, ${partial} kısmi, ${excludedTotal} dışlanan`}>
          {fullEligible > 0 && (
            <span className="funnel-ok" style={{ width: `${(fullEligible * 100) / total}%` }} />
          )}
          {partial > 0 && (
            <span className="funnel-partial" style={{ width: `${(partial * 100) / total}%` }} />
          )}
          {excludedTotal > 0 && (
            <span className="funnel-bad" style={{ width: `${(excludedTotal * 100) / total}%` }} />
          )}
        </div>
      )}

      {causalItems.length > 0 && (
        <div className="causal-strip">
          {causalItems.map(([key, label, tip]) => (
            <div key={key} className="causal-chip" title={tip}>
              <span>{label}</span>
              <strong>{causalStats[key].toLocaleString("tr-TR")}</strong>
            </div>
          ))}
        </div>
      )}

      {excludedEntries.length > 0 && (
        <div className="exclusion-list">
          <h4>Neden dışlandı? ({excludedTotal.toLocaleString("tr-TR")} kayıt)</h4>
          <div className="exclusion-grid">
            {excludedEntries.map(([code, count]) => {
              const info = describeExclusion(code);
              return (
                <article key={code} className={`exclusion-card ${info.severity}`}>
                  <div className="exclusion-top">
                    <div>
                      <strong>{info.label}</strong>
                      <code>{code}</code>
                    </div>
                    <span className="exclusion-count">
                      {count.toLocaleString("tr-TR")}
                      {total > 0 && <small> (%{pct(count)})</small>}
                    </span>
                  </div>
                  <p className="exclusion-why">{info.why}</p>
                  <p className="exclusion-action">
                    <strong>Öneri:</strong> {info.action}
                  </p>
                </article>
              );
            })}
          </div>
        </div>
      )}

      {quality && Object.keys(quality).length > 0 && (
        <p className="quality-foot">
          Veri kalitesi sinyalleri:{" "}
          {Object.entries(quality)
            .map(([k, v]) => `${k}: ${v}`)
            .join(" · ")}
        </p>
      )}
    </div>
  );
}
