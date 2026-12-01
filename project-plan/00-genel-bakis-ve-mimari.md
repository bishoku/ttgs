# Trace tabanlı gecikme simülasyonu | Genel bakış ve mimari

**Karar sorusu.** Uygulama ile veritabanı farklı veri merkezlerine taşınır ve aralarındaki gidiş-dönüş süresi 3 ms artarsa, hangi giriş işlemlerinin P95’i ne kadar değişir? Örneğin yanıtın beklediği 40 sıralı DB işlemi için beklenen artış 120 ms’dir. Aynı işlemler beşer paralel sekiz grup halinde bekleniyorsa artış 24 ms olur. Ürün, bu farkı her istek için kaydedilmiş yürütme ilişkilerinden hesaplar.

## Teslimat ve okuma sırası

Üç deneyimli geliştirici için 16 haftalık plan. İşler faz içinde paralel yürütülür. Faz çıkışındaki kanıt onaylandığında sonraki faz başlar. Kişi-gün (KG) aralıkları bütçe tahminidir.

| Faz ve çalışma dosyası | Hafta | KG | Çıkış kararı |
|---|---|---:|---|
| [F0 · Araştırma ve trace hazırlığı](F0-arastirma-ve-hazirlik.md) | 1 | 8–12 | Pilot uçlar ve veri yeterlilik kararı |
| [F1 · Tempo’dan veri alımı](F1-tempo-ingestion.md) | 2–3 | 23–30 | Yeniden başlatılabilir snapshot |
| [F2 · Normalizasyon ve katalog](F2-normalizasyon-ve-katalog.md) | 4–5 | 22–30 | Sürümlü çağrı ve kimlik tabloları |
| [F3 · Execution DAG ve kritik yol](F3-execution-dag-ve-kritik-yol.md) | 6–8 | 36–45 | Süresi doğrulanmış istek modelleri |
| [F4 · Gecikme simülasyonu](F4-gecikme-simulasyonu.md) | 9–10 | 24–30 | Deterministik senaryo motoru |
| [F5 · Etki analizi](F5-etki-analizi.md) | 11–12 | 24–30 | Ağırlıklı dağılımlar ve sıralama |
| [F6 · Topoloji ve görselleştirme](F6-topoloji-ve-gorsellestirme.md) | 13–14 | 24–30 | Ölçülmüş gezinti performansı |
| [F7 · Doğrulama ve sürüm](F7-dogrulama-ve-surum.md) | 15–16 | 24–33 | Pilot kararı ve işletim paketi |

**Kapasite düzeltmesi.** Aralıkların toplamı 185–240 KG’dir. Üç kişi × 16 hafta × 5 gün = 240 KG brüt kapasite. F7 üst sınırı iki haftalık 30 KG kapasitesini 3 KG aşar. Üst tahmin gerçekleşirse F7 için ek bir kişi 3 gün destek verir veya takvim en az bir iş günü uzar. İzin, destek nöbeti ve dış ekip beklemeleri ayrıca planlanır.

## Ürün sınırı ve varsayımlar

- Girdi, tenant’a ait belirli bir zaman aralığı ve isteğe bağlı TraceQL filtresidir. Aynı değişmez veri kümesi üzerinde birden çok servis, DB veya yönlü bağlantı için alternatif senaryolar karşılaştırılır.
- V1 girdisi gözlenen çağrı başına **ek toplam RTT**’dir. Bir DB client işlemi bir kez ücretlenir. Oracle execute/fetch sayısı, fiziksel round-trip, havuz doygunluğu, yeni retry/timeout, kuyruk, trafik değişimi ve yeniden yönlendirme modellenmez. Gözlenen retry’lar ayrı çağrı girişimleri olarak korunur.
- Olasılıksal ağ modeli, otomatik yerleşim optimizasyonu ve sürekli OTLP alımı sonraki ürün kararlarıdır. V1 dağılımı farklı gerçek isteklerin deterministik tekrar oynatılmasından oluşur.
- Kaynak konuşmadan mimari, kapsam, F0 işleri, test örnekleri, örneklem aralıkları ve tarayıcı bütçeleri korunmuştur. Erişilebilir plan F0 kabul listesinde kesilir. F0 listesinin devamı, F1–F7 iş dağılımı ve ayrıntılı geçiş eşikleri bu teslimatta tamamlanmıştır. Eşikler ölçülmüş sonuç değildir. Pilot sahibi F0’da hedefleri ve ölçüm ortamını sürümleyerek onaylar.

## Mimari ve veri akışı

```text
Tempo → zaman penceresi/TraceQL → trace ID → tam trace → normalizasyon
                                                       ├─ çağrı kataloğu → toplu topoloji
                                                       └─ trace DAG → baseline/kritik yol
Senaryo + yerleşim → ağırlık değişiklikleri + trace DAG → replay → trace sonuçları
Trace sonuçları + örneklem ağırlıkları → dağılımlar → etki raporu → örnek trace
```

**Üç model.** Toplu servis/DB grafiği döngü içerebilir ve gezinme içindir. Bir trace’in Execution DAG’ı, o istekteki başlangıç, yerel iş, çağrı, bekleme ve birleşme ilişkilerini tutar. Kritik yol bu DAG’ın yanıt düğümünde biter. Calling context tree aynı operasyonun farklı çağıranlar altındaki katkısını ayırır. CRISP baseline ve atıf için karşılaştırma kaynağıdır. LatenSeer’in karşıolgusal yaklaşımı senaryo tasarımına yön verir. Ürünün deterministik motoru bu çalışmanın dağılımsal modelini yeniden üretme iddiası taşımaz. [CRISP](https://www.usenix.org/conference/atc22/presentation/zhang-zhizhou) · [LatenSeer](https://www.cs.cmu.edu/~juncheny/publication/socc23-latenseer.pdf)

| Bileşen | Sorumluluk ve arayüz |
|---|---|
| Go modüler uygulama, net/http + Chi | Bağlantı testi, dataset oluşturma, senaryo doğrulama, run başlatma, sonuç sorgulama. Uzun işler job ID döndürür, SSE ilerleme bildirir. |
| Bağımsız Go worker havuzları | Tempo keşfi/getirme, DAG derleme ve simülasyon için ayrı eşzamanlılık bütçeleri. Kalıcı checkpoint ve idempotent bölüm çıktısı. |
| PostgreSQL | DataSource, Dataset, IngestionJob, servis kataloğu, kullanıcı/tenant, Scenario, SimulationRun, durum ve özet rapor. |
| S3 uyumlu depo veya yerel dosya sistemi | Sıkıştırılmış Parquet bölümleri. DuckDB seçili kolonları, endpoint’leri ve bölümleri okuyarak toplulaştırır. |
| React, Vite, Tailwind, Redux Toolkit + RTK Query | Dataset, senaryo ve rapor ekranları. Sigma.js/Graphology topoloji, ForceAtlas2 worker yerleşimi, ELK.js trace DAG, ECharts dağılım grafikleri. |
| Dağıtım ve izleme | Geliştirmede Docker Compose, hedef ortamda Kubernetes profili. Prometheus iş hızı, dışlama, hata, bellek ve Tempo yükünü izler. |

**Veri sözleşmesi.** Dataset manifesti zaman sınırı, tenant, filtre, örnekleme, bölüm listesi, checksum ve şema sürümünü içerir. Dataset altında traces, spans, execution-nodes, execution-edges, critical-paths, dependency-graph ve indexes bölümleri bulunur. Run kimliğine göre trace-results, service-results, endpoint-results ve summary ayrı yayımlanır. Her run dataset manifestine, senaryo hash’ine, topoloji ve motor sürümüne bağlıdır. Yeni derleme ayrı sürüm oluşturur. Bir analizin yeniden çalışması Tempo’ya yük bindirmez.

**Kabul zinciri.** Veri sahibi F0–F2’de görünürlük ve örneklem sınırlarını, analiz sahibi F3–F5’te nedensellik ve dağılım hesaplarını, ürün ve platform sahipleri F6–F7’de gezinti, doğruluk ve işletimi imzalar. Bir kapı geçilemezse eksik kohort, etkilenen metrik ve yeniden test koşulu rapora yazılır. Pilot sonuçları yalnız doğrulanan endpoint, RTT aralığı ve yük rejimi için kullanılır.
