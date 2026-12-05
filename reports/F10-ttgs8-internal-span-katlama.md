# Faz 10 — `ttgs-8` Akıllı `INTERNAL` Span Katlama (Smart Re-parenting)

## Amaç

Kurumsal Java/Spring/Hibernate trace’lerinde aynı servis içindeki onlarca ara `INTERNAL` sarmalayıcı span (`DispatcherServlet`, `SecurityFilter`, `@Transactional`, `Session.saveOrUpdate`, `Criteria.list`, JSON serileştirme vb.) hem bozuk/erken kapanan zaman damgalarıyla `clock-boundary` / `overrunning-async` dışlamalarına yol açıyor hem de kritik yol DAG’ını gereksiz yere karmaşıklaştırıyordu.

`ttgs-8` ile ham `Record.Spans` değiştirilmeden (waterfall görünümü ve eski snapshot uyumluluğu korunarak), DAG derleyicisinde (`CompileRevision(r, 8)`) aynı servis içindeki ara `INTERNAL` span’lar akıllı biçimde katlanıp altındaki harici `CLIENT` (RPC/DB) çağrıları doğrudan üst span’a bağlanır.

## Uygulanan Değişiklikler

1. **Akıllı `INTERNAL` Span Katlama (`internal/engine/dag.go`)**
   - `DAG.CollapsedInternal` alanı eklendi (`json:",omitempty"`).
   - `Compile(r)` varsayılanı `CompileRevision(r, 8)` olarak güncellendi.
   - `collapseInternalSpans(rootID)` iki fazlı algoritma ile çalışır:
     - **Faz 1 (Güvenlik kuralları değerlendirmesi)**: Aynı servis içindeki `INTERNAL`, `UNSPECIFIED`/`""` veya redundant `Wrapper` (`jdbc.pool` vb.) span’lar şu **4 koruma istisnası** dışında katlanmak üzere işaretlenir:
       1. **Kök span (`id == rootID`)**: Korunur.
       2. **Servisler arası sınır (`parent.Service != s.Service`) veya yetim span**: Uzak servis kimliği ve saat farkı hizalaması (`AlignedServers`) için korunur.
       3. **Gerçek `@Async` / taşan veya açık işaretli span (`Detached`, `Join != ""`, `c.calls[id]`, veya `s.End > svcRoot.End + rootTol`)**: Arka plan görevinin altındaki `CLIENT` çağrılarının yanlışlıkla ön plana çekilmemesi için korunur.
       4. **Çoklu sıralı çağrı içeren paralel dal (`overlapsForegroundExternalSibling && hasSequentialForegroundCalls`)**: `CompletableFuture.allOf(taskA(db1 -> db2), taskB(rpc1))` gibi paralel dallarda `db1 -> db2` sıralılığını kaybetmemek için korunur.
     - **Faz 2 (Yeniden bağlama ve silme)**: Katlanmayan her span, en yakın katlanmayan atasına (`origParent` zinciriyle, aynı servis değişmezi korunarak) yeniden bağlanır; katlanan `INTERNAL` span’lar derleyici çalışma kopyasından silinir ve `c.rebuildChildren()` çağrılır.
2. **Motor Sürümü ve Telemetri (`internal/api/jobs.go`)**
   - `Version = "ttgs-8"` olarak güncellendi; `refreshResponseModel` içinde `"ttgs-7"` dalı korunarak önceki yayınlı koşuların determinizmi sağlandı.
   - `Index.CausalStats["collapsed-internal"]` sayacı eklendi.
   - Eski snapshot’lar `Yeniden oluştur` veya yeni bir simülasyon başlatılarak ham `traces/*.json.gz` üzerinden anında `ttgs-8` ile derlenebilir.
3. **Sayısal Golden Testler (`internal/engine/dag_test.go`)**
   - `TestTTGS7EnterpriseSpringHibernateKafkaRecovery`: `CompileRevision(r, 7)` uyumluluğu ve `ttgs-8` altında 2 Hibernate sarmalayıcının katlanarak `306 ms -> 315 ms (+9 ms)` üretmesi doğrulandı.
   - `TestTTGS8SmartInternalSpanCollapse`:
     - `deep_chain_cross_service_and_overrunning_async`: 5 katmanlı Spring/Hibernate zinciri + leaf `Jackson.writeValue` + uzak servis `Criteria.list` (7 `INTERNAL` span) katlandı; uzak `CustomerController` (Kural 2) saat hizalandı; `AsyncAuditTask` `[150, 260]` (Kural 3) `overrunning-async` olarak korunarak içindeki `dbAsync` `[155, 185]` ön plana alınmadı (`200 ms -> 206 ms`, `hits=2`, `asyncHits=1`).
     - `parallel_fork_with_sequential_calls_preserved`: `CompletableFuture.taskA` (`db1 -> db2`) paralel `POST /reserve` ile çakıştığında Kural 4 ile korundu, içindeki tek çağrılı `OrderRepo.load` katlandı ve `+3 ms` DB artışı seri `db1 + db2` üzerinden tam `+6 ms` (`100 ms -> 106 ms`) verdi.
4. **Arayüz Telemetrisi ve Servis & DB Çağrı Ağacı (`ui/src/Trace.jsx`, `ui/src/DatasetPanel.jsx`)**
   - Trace detay başlığına `Katlanan internal (N)` rozeti eklendi.
   - Aktif snapshot özet kartlarına `Katlanan internal` metriği eklendi.
   - Trace Waterfall görünümüne varsayılan olarak açık **`Servis & DB (N)`** modu eklendi (ara `INTERNAL` / `UNSPECIFIED` / `Wrapper` / `PRODUCER` span’larını gizleyip altındaki harici çağrıları üst servise bağlar; eşleşmiş RPC `CLIENT` + uzak `SERVER`/giriş span’ını tek servis düğümünde birleştirir). Tek tıkla **`Ham span’lar (M)`** moduna geçilebilir.

## Doğrulama Koşulları ve Sonuçlar

- **Go birim ve entegrasyon testleri (`go test -race -count=1 ./...`)**: Tüm paketler geçti (HTTP handler, motor, depolama, Tempo ingest/rebuild/delete ve silme/yeniden derleme dahil).
- **Statik analiz (`go vet ./...`)**: Temiz geçti.
- **Ana React build (`cd ui && npm run build`)**: Temiz geçti (`dist/assets/index-CZpEDXHI.js`, `304.08 kB`).
- **Görselleştirme bundle (`cd ui/visuals && npm run build`)**: Ayrı doğrulandı, temiz geçti (`../dist/visualizations.js`, `671.3 kb`).
- **Frontend test dosyası kuralı**: `ui/` altında `*.test.*` / `*.spec.*` dosyası yok.
- **Container / Tarayıcı / Gerçek pilot notu**: Bu fazda yalnızca Go derleyici, API versiyonlama ve UI telemetri katmanı değişti; container compose ve gerçek Tempo pilotu koşulmadı. Mevcut kurumsal Tempo snapshot’larında doğrulama için UI üzerinden **Yeniden oluştur** veya yeni simülasyon çalıştırılması yeterlidir.

## Açık Kapılar

- Gerçek kurumsal Tempo trace’lerinde `ttgs-8` ile katlama sonrası hâlâ dışlanan veya belirsiz kalan uç örnekler görülürse, ilgili trace JSON’u üzerinden ek golden test eklenip değerlendirilebilir.
