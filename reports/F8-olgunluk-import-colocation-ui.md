# F8 · TTGS Olgunlaştırma, Toplu Trace Import, Birlikte Taşıma Optimizasyonu ve UI/UX Raporu

**Tarih:** 2026-12-05  
**Motor Sürümü:** `ttgs-6`

## 1. Yapılan Mimari ve Motor İyileştirmeleri

### A. OpenTelemetry Semantik Genişletmesi ve `ttgs-6` Nedensellik Motoru
- **OTLP Skaler Değer ve Attribute Desteği ([wire.go](file:///Users/barishoku/devel/ttgs/internal/model/wire.go), [snapshot.go](file:///Users/barishoku/devel/ttgs/internal/tempo/snapshot.go), [normalize.go](file:///Users/barishoku/devel/ttgs/internal/engine/normalize.go)):**
  - `Value.UnmarshalJSON` artık `stringValue` yanında `boolValue`, `intValue` ve `doubleValue` değerlerini kanonik string olarak okur.
  - Güvenli whitelist'e `k8s.namespace.name`, `k8s.cluster.name`, `cloud.region`, `url.template`, `rpc.service`, `rpc.system`, `net.peer.name`, `net.sock.peer.addr`, `messaging.system`, `messaging.operation`, `messaging.operation.type`, `messaging.destination.name`, `messaging.destination.template` eklendi. SQL ifadeleri, bind değerleri, URL query string'leri ve kimlik bilgileri korunarak temizlenmeye devam eder.
- **Standart OTel Trace Kurtarma Kuralları ([dag.go](file:///Users/barishoku/devel/ttgs/internal/engine/dag.go)):**
  - **Paralel Fork-Join Çıkarımı (`InferredJoins`):** `ttgs.join=all` attribute'u olmadan tamamlanmış örtüşen alt span'ler paralel fork-join olarak modellenir (`TestStaggeredSpawnAndEvidence`).
  - **Genelleştirilmiş Saat Kayması Hizalaması (`AlignedServers`):** Eşleşmiş RPC'lerde veya servis sınırını geçen `SERVER` span'lerinde `len(candidates) == 1` ve `len(s.Links) == 0` kısıtları kaldırıldı; sunucu süresi istemciden küçük flush taşması kadar (`max(10 ms, %20)`) uzun olduğunda çocuk çağrılar sığıyorsa yerel boşluk kırpılarak hizalanır (`TestRPCAlignmentRequiresContainedDurationAndUniqueChild`, `TestTTGS6AsyncConsumerAndSkewedFlushRecovery`).
  - **Async ve Yanıt Sonrası Dal İzolasyonu (`AsyncBranches`, `AsyncCalls`, `AsyncHits`):** `CONSUMER` dalları, ayrık tüketici kökleri ve ebeveyn yanıt döndükten sonra kapanan arka plan dalları `UncertainCalls` yerine `AsyncCalls` olarak ayrılır. Böylece aynı DB'yi veya servisi paylaşan bir `CONSUMER` dalı, ana ön-plan HTTP isteğinin simülasyonunu dışlamaz; ön-plan `Hits` ve izole `AsyncHits` ayrı raporlanır. İstenirse `Scenario.StrictAsync: true` ile katı dışlama seçilebilir.
  - **Etkin Kök Kurtarma (`RecoveredRoot`):** `Parent == ""` kök span'inin kayıp olduğu trace'lerde tekil üst aday kök olarak kurtarılır (`TestOTelAttributeFallbacksAndRecoveredRoot`).
  - **Geriye Dönük Uyumluluk:** `CompileRevision(r, 2..5)` yolları ve önceki `fixture.Cases` (`0..11`) golden sonuçları korundu.

### B. Toplu Trace İçe Aktarma (Bulk Import)
- **Streaming ve 64-Shard Birleştirici ([import.go](file:///Users/barishoku/devel/ttgs/internal/tempo/import.go), [import.go](file:///Users/barishoku/devel/ttgs/internal/api/import.go)):**
  - Mevcut Tempo `/api/search` ve `/api/v2/traces/{id}` akışı korunarak `POST /api/datasets/import` (streaming `multipart/form-data` ve ham gövde), `GET /api/imports` ve `POST /api/datasets/import-local` (`IMPORT_DIR`) eklendi.
  - OTLP JSON/NDJSON, Tempo JSON/NDJSON, Jaeger JSON (`{"data":[...]}`) ve sıkıştırılmış `.gz`, `.tar`, `.tar.gz`, `.tgz`, `.zip` arşivleri desteklenir.
  - OTel Collector `fileexporter` çıktılarındaki parçalı `resourceSpans` satırları `SanitizeSpan` temizliğinden geçirilerek `traceId` ilk baytına göre 64 disk shard'ına dağıtılır ve birleştirilir.

### C. DC Yerleşim ve Birlikte Taşıma (Co-Location) Optimizasyonu
- **Kısmi DC Yerleşimi ve Negatif RTT Deltası ([scenario.go](file:///Users/barishoku/devel/ttgs/internal/engine/scenario.go), [dag.go](file:///Users/barishoku/devel/ttgs/internal/engine/dag.go)):**
  - `Scenario.Network.DefaultDC` ile katalogdaki binlerce düğümün tamamını yazmadan yalnızca taşınan servis/DB'leri `After` haritasında belirtmek mümkün hale getirildi.
  - `b < a` (birlikte taşıma veya geri taşıma sonucu RTT azalması) desteklendi; `Replay` düğüm ve span bitiş sınırlarını negatif olmayan sürelerle korur (`TestNetworkNegativeDeltaAndPartialPlacement`).
- **Birlikte Taşıma Danışmanı ([placement.go](file:///Users/barishoku/devel/ttgs/internal/engine/placement.go), [colocation.go](file:///Users/barishoku/devel/ttgs/internal/api/colocation.go)):**
  - `POST /api/jobs/{id}/colocation` uç noktası; seçilen ana hedef(ler) DC2'ye taşındığında en yüksek 40 bağlı adayı ve çiftli zincirleri (`A -> B -> DB`) gerçek `DAG.Replay` üzerinde değerlendirerek adım adım overhead eğrisi ve tek tıkla çalıştırılabilir `Scenario` üretir.
  - `Service` yönlü kurallarda (`scenario.go`) yalnızca `rpc` yerine hem `rpc` hem giden `db` çağrıları (`outbound` / `both`) kapsama alındı (`TestServiceRuleIncludesOutboundDBAndPrecedence`).
  - Yapay `"unknown"` düğümlerinin birlikte taşıma önerilerine girmesi engellendi; her adım için en çok etkilenen uç (`WorstEndpoint`, `WorstEndpointP95`) ve sabit tutulan kısıtların karşı-olgusal darboğaz etkisi (`Blockers`) eklendi (`TestRecommendColocationOrdersServiceAndUnknownExclusion`).
  - `MaxTraces` üst sınırı `250.000` trace'e çıkarıldı.

### D. UI / UX Yenilemesi
- **Sekmeler ve Aktif Snapshot Çubuğu ([main.jsx](file:///Users/barishoku/devel/ttgs/ui/src/main.jsx), [style.css](file:///Users/barishoku/devel/ttgs/ui/src/style.css)):** 4 sekme (`Veri seti`, `Topoloji`, `Simülasyon`, `Birlikte taşıma`), `EventSource` canlı SSE ilerleme takibi, aktif snapshot özet çubuğu.
- **Veri Seti Ekranı ([DatasetPanel.jsx](file:///Users/barishoku/devel/ttgs/ui/src/DatasetPanel.jsx)):** Tempo ve Toplu Dosya İçe Aktar sekmeleri, sürükle-bırak yükleme progress çubuğu, `IMPORT_DIR` listesi, nedensellik kazanım kartları (`aligned-rpc`, `inferred-join`, `async-isolated`, `recovered-root`).
- **Topoloji ve Simülasyon ([Topology.jsx](file:///Users/barishoku/devel/ttgs/ui/src/Topology.jsx), [SimulationView.jsx](file:///Users/barishoku/devel/ttgs/ui/src/SimulationView.jsx), [ScenarioEditor.jsx](file:///Users/barishoku/devel/ttgs/ui/src/ScenarioEditor.jsx), [SortableTable.jsx](file:///Users/barishoku/devel/ttgs/ui/src/SortableTable.jsx), [stats.go](file:///Users/barishoku/devel/ttgs/internal/engine/stats.go)):**
  - `engine.Stats` üzerine grup bazlı `BaselineMean`, `SimulatedMean` ve `Slowed` alanları eklendi.
  - Simülasyon ekranı yeniden tasarlandı: yönetici KPI kartları (Ortalama, P95, Yavaşlayan Oranı, En Kritik Giriş, Eşleşme), ikili grafik panosu (`EndpointImpactChart` yatay yığılmış çubuk + `Ortalama/P50/P90/P95` dağılımı), 4 ayrı tablo yerine boyut sekmeli tek analiz paneli (`Endpointler`, `Giriş Servisleri`, `İç Servisler`, `Veritabanları`, `Ağ Kenarları`, `A/B Karşılaştırması`), şiddet rozetleri (`Kritik`, `Orta`, `Düşük`, `İyileşti`, `Etkisiz`), orantılı P95 görsel etki çubukları, `Yalnız etkilenenler` ve `Gelişmiş istatistikler` anahtarları.
  - Topoloji ekranına servis/DB/kenar/çağrı özet şeridi, hızlı odak rozetleri, senaryo etkili WebGL kenar/düğüm renklendirmesi (`impacts`), gelen/giden özet kartları ve yön filtresi (`Tümü` / `← Gelen` / `→ Giden`) eklendi (`scripts/browser-benchmark.mjs` seçicileri korunarak).
- **Birlikte Taşıma, Kural Editörü ve Trace İnceleme ([NodeTag.jsx](file:///Users/barishoku/devel/ttgs/ui/src/NodeTag.jsx), [ColocationAdvisor.jsx](file:///Users/barishoku/devel/ttgs/ui/src/ColocationAdvisor.jsx), [ScenarioEditor.jsx](file:///Users/barishoku/devel/ttgs/ui/src/ScenarioEditor.jsx), [Trace.jsx](file:///Users/barishoku/devel/ttgs/ui/src/Trace.jsx), [dagModel.js](file:///Users/barishoku/devel/ttgs/ui/src/dagModel.js), [Visuals.jsx](file:///Users/barishoku/devel/ttgs/ui/src/Visuals.jsx), [visualizations.js](file:///Users/barishoku/devel/ttgs/ui/visuals/visualizations.js)):** Ortak `DB` (silindir ikonlu kehribar rozet/chip) ve `SRV` (altıgen servis ikonlu petrol mavisi rozet/chip) göstergeleri tüm sekmelerde (Birlikte taşıma adım çipleri/tabloları/darboğaz uyarısı, Simülasyon senaryo şeridi/sekmeleri/Ağ kenarları, Senaryo editörü, Topoloji komşuluk & odak alanları ve Trace DAG/Waterfall satırları) uygulandı; 2 bölmeli hedef kurulumu + çıkarılabilir hedef rozetleri, ana hedef yalnız mikroservis olduğunda DB birlikte taşıma kilidini akıllı varsayılanla açma, darboğaz kilidi açma uyarısı, sıfır kazançta nötr durum kartı, Adım #0 vs Önerilen Paket + en kötü uç P95 kartı, `ColocationChart` adım eğrisi (genel + en kötü uç ΔP95) ve coupling denge çubuğu; kural editöründe mikroservis hedefi için giden DB/RPC uyarısı ve `Servis Taşıma` dönüştürücüsü; `showModal()` + `closedby="any"` (+ Safari pointer fallback); mantıksal Execution DAG akış kartları, kritik yol süre kırılımı çubuğu ve hiyerarşik Waterfall üzerinde saat kayması (`Erken`/`Geç`/`Taşma` rozetleri + `Ham Kayıtlı Saatler` / `Hizalanmış Model Saatleri` geçişi).

### E. Gerçekçi Çok Servisli ve Çok Veritabanlı Mock Trace Veri Seti (24 Senaryo)
- `internal/fixture/fixture.go` ve `testdata/pilot-traces.ndjson.gz` ilk 12 pilot şekli (`serial-db`..`missing`) korunarak 10 servis / 8 veritabanlı gerçekçi e-ticaret mimarisine göre 24 senaryoya yeniden kurgulandı (`orders/checkout`, `payments/capture`, `orders/batch-confirm`, `orders/fraud-review`, `catalog/product-detail`, `cart/price-and-stock`, `orders/submit-async`, `payments/refund`, `orders/reprice`, `shipping/dispatch`, `orders/partner-webhook`, `identity/session-verify`).
- **Mimari kurallar:** `test/shop/gateway` yalnızca kendi `gateway-db` veritabanına erişir ve iş veritabanlarına doğrudan bağlanmaz; `orders-main` yalnız `orders`, `identity-db` yalnız `identity`, `shipping-db` yalnız `shipping`, `audit-db` yalnız `audit`, `catalog-cache` yalnız `catalog` tarafından kullanılır. Paylaşımlı `inventory-db` (`catalog` + `stock`) ve `ledger-db` (`payment` + `ledger` + `risk`) alanları yanında `audit` servisi çoklu çağırana hizmet verir; servis→servis ve servis→DB ilişkilerinde istek başına `n >= 2` çağrılar yer alır (`TestMockTopologyRealismAndSharedDBColocation`).

---

## 2. Doğrulama Sonuçları ve Sayısal Golden Gözlemler

### Çalıştırılan Komutlar ve Koşullar
- Ortam: Yerel macOS çalışma alanı (`/Users/barishoku/devel/ttgs`), Go test runner (HTTP handler + bellek/geçici dizin transport ile; canlı container/tarayıcı/kurumsal Tempo veya PostgreSQL/DuckDB yayını bu adımda çalıştırılmadı).
- `go test -race -count=1 ./...`: **GEÇTİ**
  - `ttgs/cmd/ttgs`: `1.246s`
  - `ttgs/internal/api`: `37.876s`
  - `ttgs/internal/engine`: `1.738s`
  - `ttgs/internal/tempo`: `2.232s`
- `go vet ./...`: **GEÇTİ**
- `(cd ui && npm run build)`: **GEÇTİ** (`vite v7.3.6`, 35 modül, `331ms`; çıktı: `dist/index.html`, `dist/assets/index-D2VlQUus.css`, `dist/assets/index-COWC3yQp.js`)
- `(cd ui/visuals && npm run build)`: **GEÇTİ** (`esbuild`, `122ms`; çıktı: `../dist/visualizations.js` `671.3kb`, `../dist/assets/elk.bundled-MMSBKPOA.js` `1.4mb`, `../dist/assets/chunk-LO2VGA6C.js` `861b`)
- `go test ./internal/engine ./cmd/ttgs && go vet ./...`: **GEÇTİ** (`0.716s` / `1.740s`; tam `-race -count=1 ./...` motor ve mock değişiklikleri sonrası geçti)
- `python3 -m py_compile deploy/export.py deploy/admin.py scripts/smoke.py scripts/check_mock_paths.py scripts/seed_tempo.py`: **GEÇTİ**
- `docker compose config -q`: **GEÇTİ**
- `go run ./scripts/quality.go`: **GEÇTİ** (24 endpointte `negative=0`, `unknownDB=0`)

### Gözlenen Sayısal Sonuçlar (HTTP Handler & Engine Birim Testleri)
| Kontrol | Koşul | Gözlenen Sonuç |
|---|---|---|
| Pilot Tempo uyumluluğu (`TestPilotWorkflow`) | İlk 12 mock trace, `orders-main` +3 ms | 11 uygun, 1 orphan; P95 artışı: `/serial-db` `120 ms`, `/barriers` `24 ms`, `/parallel-db` `3 ms`, `/control` `0 ms` |
| Toplu Import eşdeğerliği (`TestBulkImportMatchesPilotWorkflow`) | 24 şekilli `testdata/pilot-traces.ndjson.gz` multipart upload, `orders-main` +3 ms | 24 trace alındı, 23 uygun, 1 orphan; `/serial-db` `120 ms`, `/barriers` `24 ms`, `/parallel-db` `3 ms`, `/orders/checkout` `9 ms`, `/orders/batch-confirm` `6 ms`, `/orders/submit-async` `9 ms`, `/orders/partner-webhook` `9 ms`, `/control` `0 ms` |
| Kritik yol değişimi (`TestGoldenRTT` / `cart/price-and-stock`) | `ttgs.join` olmadan 3 paralel dal; `inventory-db` +3 ms vs +5 ms | +3 ms'de `0 ms` (15 ms slack tükendi); +5 ms'de `+10 ms` (kritik yol `stock`'a geçti) |
| Parçalı OTel Collector & SQL temizliği (`TestImportFragmentedOTelNDJSONAndSQLRedaction`) | Aynı `traceId` farklı satırlarda + `db.statement`/`http.url` | 2 batch tek trace'de birleşti; hassas ifadeler sıfır sızıntı ile temizlendi |
| Birlikte Taşıma Danışmanı (`TestColocationAPIAndFullRunExecution`) | `orders-main` DC2'ye, +3 ms RTT, `PinEntries=true`, `PinOtherDBs=true` | Adım 0 (yalnız DB): `P95Change = 120 ms`; Önerilen adım (`orders-main` + `test/shop/orders`): `P95Change = 3 ms` (>%80 kazanç); tam `POST /api/runs` doğrulaması `P95Change = 3 ms` |
| Servis→DB kural, `orders` ve Paylaşımlı DB Birlikte Taşıma (`TestServiceRuleIncludesOutboundDBAndPrecedence`, `TestRecommendColocationOrdersServiceAndUnknownExclusion`, `TestMockTopologyRealismAndSharedDBColocation`) | 24 gerçekçi mock trace, `orders` `Service(both)` +3 ms, `orders` / `inventory-db` / `ledger-db` DC2 yerleşimleri | `Service(both)` `+123 ms` (`gateway->orders` +3 ms + 40x `orders->orders-main` +120 ms); `orders` DC2 (`PinOtherDBs=false`) ile `orders-main` önerilip genel P95 `+12 ms`, en kötü uç `/orders/checkout` `+18 ms` (`-%71,74` azalma); `PinOtherDBs=true` ile `"unknown"` hariç tutulup `RecommendedStep=0` ve `orders-main` kilidi `-%71,74` darboğazıyla raporlanır; `inventory-db` -> `stock` (`-%21,43`), `ledger-db` -> `ledger + payment` (`-%33,33`) birlikte önerilir |
| Negatif RTT delta (`TestNetworkNegativeDeltaAndPartialPlacement`) | `orders` geri `dc1`'e taşınır (-3 ms) | `180 ms -> 57 ms` |
| Async Consumer + Flush Taşması (`TestTTGS6AsyncConsumerAndSkewedFlushRecovery`) | `orders` sunucu +4 ms flush, `PRODUCER -> CONSUMER` aynı `orders-main` DB | Ön-plan `120 ms -> 126 ms` (`Hits=2`, `AsyncHits=1`); `StrictAsync=true` ile `uncertain-response-dependency` |

---

## 3. Açık Kapılar ve Sonraki Adımlar
- Canlı kurumsal Tempo / OTLP Collector veri seti üzerinde `docker compose up --build` ile PostgreSQL/DuckDB Parquet yayını (`deploy/export.py`) ve `scripts/smoke.py` uçtan uca container doğrulaması yapılmalıdır.
- Chrome üzerinde `scripts/browser-benchmark.mjs` ile 2.000 düğümlü Topoloji benchmark'ının ve yeni UI sekmelerinin tarayıcı doğrulaması yapılmalıdır.
- Çok büyük (100K+ trace) kurumsal arşivlerde tekil `.json.gz` dosya I/O'su yerine segmentli paketleme sonraki fazda ele alınabilir.
