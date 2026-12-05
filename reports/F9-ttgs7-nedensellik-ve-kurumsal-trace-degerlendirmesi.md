# F9 · `ttgs-7` Nedensellik Motoru, Kurumsal Trace Kurtarma ve Simülasyon Değerlendirmesi

**Tarih:** 2026-12-05  
**Motor Sürümü:** `ttgs-7`

## 1. Gerçek Kurumsal Trace Görüntüsünden Gelen Kök Neden Tespiti (`/mrt/login.json`)

Önceki `ttgs-5` / `ttgs-6` sürümlerinde gerçek Spring Boot + Hibernate + JDBC + Kafka/RabbitMQ trace'lerinde aynı istek içinde **senkron ORM/HTTP/DB çağrılarının** (`Session.saveOrUpdate`, `Criteria.list`, `CustomerController`, `POST`, `db.operation`) **`publish CustomerHistoryProd` / `publish arch-uplift-reqresp-log` mesajlarıyla birlikte** *"Üst isteğin bu asenkron dalı bekleyip beklemediği belirsiz"* (`OmittedBranches`) listesine düşmesinin 5 kök nedeni saptandı:

1. **Aynı Servis İçi Zarf Darlığı (`dag.go`):** Ebeveyn `INTERNAL`/ORM zarfından (`Session.saveOrUpdate`, `Criteria.list`) 2 ms'den biraz fazla taşan veya `sDur > xDur` olan alt `db.operation`/`POST` span'leri, üst servis kökü (`306,6 ms`) içinde tamamen bitmiş olmalarına rağmen körü körüne `overrunning-async` / `clock-boundary` dalına atılıyordu.
2. **Broker `PRODUCER` Span'lerinin Anlamsal İzolasyon Eksikliği:** `messaging.system` veya `publish ` / `send ` önekli `SPAN_KIND_PRODUCER` span'leri `async-producer` olarak ayrılmadığı için ön-plan paralellik hesabına veya belirsiz dallara karışıyordu.
3. **Servisler Arası `INTERNAL` Saat Kayması:** Uzak mikroservis girişi (`CustomerController`) `SERVER` yerine `@WithSpan`/`INTERNAL` olarak üretildiğinde saat kayması hizalamasından yararlanamıyordu.
4. **Otomatik İstemci Sarmalayıcı Tekilleştirme Eksikliği:** `ttgs.db.level=wrapper` etiketi olmayan iç içe ORM/Havuz (`HikariCP`/`Datasource-Proxy`) + JDBC `CLIENT` çiftleri aynı DB çağrısını 2x RTT ile çarpma riski taşıyordu.
5. **Çoklu Kök / Retry ve Eski Artifact Sürüm Önbelleği:** Küçük bir ikincil `PRODUCER` kökü tüm trace'i `multiple-roots` olarak dışlayabiliyor, ardışık retry `SERVER` span'leri `ambiguous-server` üretebiliyor ve eski snapshot artifact'ları `Engine` sürümü tutulmadığı için yeni derleyiciye yükseltilemiyordu.

---

## 2. `ttgs-7` Mimarisi ile Yapılan Geliştirmeler

- **OTLP Semconv Genişletmesi ve Akıllı Normalizasyon ([snapshot.go](file:///Users/barishoku/devel/ttgs/internal/tempo/snapshot.go), [normalize.go](file:///Users/barishoku/devel/ttgs/internal/engine/normalize.go)):**
  - Whitelist'e `http.request.method`, `http.method`, `messaging.destination`, `messaging.destination_kind`, `db.operation.name`, `db.operation` eklendi; SQL ifadeleri, bind değerleri ve query string'ler temizlenmeye devam eder.
  - `Span.Messaging` alanı çıkarıldı; salt HTTP fiili (`POST`, `GET`) taşıyan `CLIENT` span'leri `peer.service` ile `POST → customer` biçiminde okunaklı hale getirildi.
  - Aynı servis içindeki iç içe `CLIENT` sarmalayıcıları otomatik olarak `Wrapper=true` (`Quality["deduped-wrapper"]`) işaretlenir.
  - Tekil baskın `SERVER` veya `>= %75` kapsama sahip kök varlığında yan küçük kökler `DetachedRoots`'a ayrılır; aynı servisteki iç içe `SERVER` span'leri dış span ile, ardışık örtüşmeyen retry denemeleri ise her deneme ayrı `Call` olacak biçimde eşleştirilir.
- **`ttgs-7` Nedensellik Derleyicisi ([dag.go](file:///Users/barishoku/devel/ttgs/internal/engine/dag.go)):**
  - **Alttan-Üste Senkron Zarf Uzlaştırması (`reconcileSyncSubtree`, `ReconciledSpans`):** Aynı servis kökü içinde kalan ORM/AOP/JDBC/HTTP alt span'leri için `1..5 ms` kök sınırı toleransı ve iç `INTERNAL` zarflar için genişleme desteği eklenerek gerçek senkron DB/RPC çağrıları kurtarılır.
  - **Anlamsal `async-producer` İzolasyonu (`isAsyncProducer`):** `PRODUCER` + `messaging`/`publish`/`send` olup altında senkron `rpc` taşımayan dallar otomatik `AsyncBranches["..."] = "async-producer"` olarak ayrılır.
  - **Genelleştirilmiş Pencere Sığdırma (`windowFit`) ve `INTERNAL` Saat Hizalama:** Uzak servis `INTERNAL` giriş span'leri de saat hizalamasına dahil edildi.
- **Çoklu Ağ Turu ve Esnek Analiz Politikası ([scenario.go](file:///Users/barishoku/devel/ttgs/internal/engine/scenario.go), [rule_json.go](file:///Users/barishoku/devel/ttgs/internal/engine/rule_json.go), [jobs.go](file:///Users/barishoku/devel/ttgs/internal/api/jobs.go)):**
  - `Rule.RTTMultiplier` (`(0, 100]`): Büyük fetch / cursor roundtrip'leri için sorgu başı ağ turu çarpanı eklendi.
  - `Scenario.BestEffort` ve `Outcome.UncertainHits`: Belirsiz/orphan yan dallara sahip kısmi trace'lerde dahi ana bağlı kritik yol tahmini çalıştırılabilir.
  - `jobs.Version = "ttgs-7"` ve `Artifact.Engine` alanı ile mevcut snapshot'lar yeni çalıştırmalarda ve birlikte taşıma analizinde otomatik `ttgs-7`'ye yükselir.
- **Arayüz Güncellemeleri ([Trace.jsx](file:///Users/barishoku/devel/ttgs/ui/src/Trace.jsx), [ScenarioEditor.jsx](file:///Users/barishoku/devel/ttgs/ui/src/ScenarioEditor.jsx), [DatasetPanel.jsx](file:///Users/barishoku/devel/ttgs/ui/src/DatasetPanel.jsx), [SimulationView.jsx](file:///Users/barishoku/devel/ttgs/ui/src/SimulationView.jsx), [main.jsx](file:///Users/barishoku/devel/ttgs/ui/src/main.jsx), [style.css](file:///Users/barishoku/devel/ttgs/ui/src/style.css)):**
  - Trace modalında 10+ tekil satır yerine gruplanmış açılır/kapanır **"Ön-plan yanıtından izole edilen asenkron dallar"** (`async-producer` dahil) ve **"Senkron kurtarma ve saat hizalama"** panelleri ile `Senkron kurtarılan` rozeti eklendi.
  - Senaryo editörüne `RTT çarpanı` girişi ve 3 kademeli **Nedensellik politikası** (`Standart` / `Esnek Best-Effort` / `Katı`) eklendi; Veri seti özetine `Senkron zarf kurtarılan` kartı eklendi.
- **Snapshot Yeniden Oluşturma, Ayrık İş Geçmişi ve Kayıt Silme ([http.go](file:///Users/barishoku/devel/ttgs/internal/api/http.go), [jobs.go](file:///Users/barishoku/devel/ttgs/internal/api/jobs.go), [admin.py](file:///Users/barishoku/devel/ttgs/deploy/admin.py), [DatasetPanel.jsx](file:///Users/barishoku/devel/ttgs/ui/src/DatasetPanel.jsx)):**
  - `POST /api/jobs/{id}/rebuild`: Kayıtlı `traces/*.json.gz` ve `manifest.json` üzerinden Tempo'ya gitmeden mevcut motor (`ttgs-7`) ile yeni snapshot üretir (hardlink + fallback kopya).
  - `DELETE /api/jobs/{id}`: Simülasyon kayıtlarını tekil, snapshot'ları ise bağlı simülasyonlarla birlikte (`deploy/admin.py` ile opsiyonel PostgreSQL temizliği dahil) güvenle siler.
  - **İş geçmişi** bölümü `Snapshotlar`, `Simülasyonlar` ve `Tümü` sekmelerine ayrıldı; `Simülasyonlar` sekmesine snapshot filtresi, `Snapshotlar` sekmesine motor sürüm rozeti (`Eski` uyarısı + `Yeniden oluştur`) ve tüm kayıtlara `Sil` düğmesi eklendi.

---

## 3. Doğrulama Sonuçları (`ttgs-7`)

- **Ortam ve Koşul:** Yerel macOS çalışma alanı (`/Users/barishoku/devel/ttgs`), Go test runner (HTTP handler + bellek/geçici dizin transport; canlı container/tarayıcı çalıştırılmadı).
- `go test -race -count=1 ./...`: **GEÇTİ**
  - `ttgs/cmd/ttgs`: `1.785s`
  - `ttgs/internal/api`: `39.255s`
  - `ttgs/internal/engine`: `1.504s`
  - `ttgs/internal/tempo`: `2.755s`
- `go vet ./...`: **GEÇTİ**
- `(cd ui && npm run build)`: **GEÇTİ** (`vite v7.3.6`, 35 modül, `388ms`)
- `(cd ui/visuals && npm run build)`: **GEÇTİ** (`esbuild`, `131ms`, `../dist/visualizations.js` `671.3kb`)
- `python3 -m py_compile deploy/export.py deploy/admin.py scripts/smoke.py scripts/check_mock_paths.py scripts/seed_tempo.py`: **GEÇTİ**
- `docker compose config -q`: **GEÇTİ**
- `find ui -name '*.test.*' -o -name '*.spec.*'`: Boş (test dosyası eklenmedi).
- **Yeni Golden Testler:**
  - `TestEnterpriseNormalizationDedupeMultiRootAndRetries`: Otomatik JDBC sarmalayıcı tekilleştirme (`deduped-wrapper=1`), v1.17 `messaging.destination`, `POST → customer` isimlendirme, ikincil `PRODUCER` kök ayıklama ve ardışık 2 retry `SERVER` çağrısı doğrulandı.
  - `TestTTGS7EnterpriseSpringHibernateKafkaRecovery`: `/mrt/login.json` örüntüsünde (`Session.saveOrUpdate`, `Criteria.list`, `CustomerController`, `deduped-wrapper` JDBC ve 3 Kafka `publish` span'i) `OmittedBranches=0`, `UncertainCalls=0`, 3 fiziksel `internet.world` DB sorgusu üzerinde `+3 ms` ile `306 ms -> 315 ms` (`+9 ms`) ve `RTTMultiplier=2` ile `+18 ms` doğrulandı.
  - `TestRTTMultiplierAndBestEffortUncertain`: `BestEffort=true` iken kısmi orphan dal dışındaki bağlı DB sorgusunda `+6 ms` simülasyonu ve `UncertainHits` kaydı doğrulandı.
  - `TestDatasetRebuildAndJobDeletion`: Eski `ttgs-5` etiketli snapshot'ın kayıtlı trace'lerden `ttgs-7` ile yeniden oluşturulması, tekil simülasyon silme, snapshot + bağlı simülasyon kaskad silme sonrası yeniden oluşturulan snapshot'ın sağlam kalması doğrulandı.

---

## 4. Açık Kapılar ve Simülasyon Kısıtları

- Canlı kurumsal veri seti (`retailmobile/retail-mobile` benzeri gerçek OTel/Tempo yığını) üzerinde `docker compose up --build` ile container + tarayıcı + PostgreSQL/DuckDB yayını (`deploy/export.py`, `scripts/smoke.py`) ve `scripts/browser-benchmark.mjs` doğrulaması yapılmalıdır.
- **Bağlantı Havuzu ve Eşzamanlılık Kuyruklanması (Little Yasası):** RTT arttıkça aynı JDBC bağlantı havuzu veya HTTP thread havuzundaki işgal süresi (`occupancy`) uzar ve yüksek yükte kuyruk gecikmesi doğrusal olmayan biçimde artabilir; bu etki mevcut kritik-yol deterministik replay modelinin dışındadır ve sonraki fazda M/M/c veya havuz doygunluğu uyarısı olarak modellenebilir.
- **Fiziksel Paket / TNS Fetch Tur Sayısı:** OTel JDBC span'i tek bir büyük sonuç kümesindeki gizli `fetch` roundtrip'lerini göstermeyebilir; kullanıcı bilinen sohbetçi sorgular için yeni `RTTMultiplier` alanıyla kalibrasyon yapabilir.
