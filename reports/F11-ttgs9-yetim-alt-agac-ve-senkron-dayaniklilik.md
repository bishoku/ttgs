# Faz 11 — `ttgs-9` Yetim Alt Ağaç Yeniden Bağlama ve Kurumsal Senkron Dayanıklılık

## Sorun Özeti

Gerçek kurumsal mikroservis/OpenShift trace’lerinde `+0 ms` (etkisiz simülasyon) sonucuna yol açan 4 somut motor darboğazı tespit edildi:

1. **Yetim (orphan) alt ağaçlar**: Arada enstrümante edilmemiş proxy/gateway veya düşmüş span olduğunda `/portfolio/assets`, `/v1/rating/approved-rating` gibi uzak `SERVER` span’ları `OmittedBranches` içine `"orphan"` olarak atılıyor ve altındaki tüm DB/RPC çağrıları simülasyondan düşüyordu (`+0 ms`).
2. **Eşleşmeyen `CLIENT → uzak INTERNAL` çağrıları**: Uzak servis giriş span’ı `SERVER` yerine `INTERNAL` olduğunda `normalize.go` bunu `CLIENT` ile eşlemiyor, hedef servis kimliği IP veya `unknown` kalıyor ve saat kırpma/hizalama dalına giremeden `clock-boundary` ile dışlanıyordu.
3. **Yanıt flush sonrası kapanan `Filter`/`Session` sarmalayıcıları**: `root.End` sonrası 6–15 ms içinde kapanan üst `INTERNAL` zarflar `overrunning-async` olarak ayrılıp tüm ön-plan DB/RPC çağrılarını `+0 ms`’e düşürüyordu.
4. **Aynı servis içindeki `CLIENT` çağrılarında dar (`2 ms`) zaman toleransı**: 3–15 ms saat/zamanlayıcı sapması olan senkron `POST` / `db.operation` çağrıları `clock-boundary` veya `overrunning-async` ile model dışı kalıyordu.

## Uygulanan Değişiklikler

1. **Çapraz-Servis `CLIENT` Eşleştirme (`internal/engine/normalize.go`)**
   - `SERVER` çocuğu olmayan harici `CLIENT` span’ları, farklı serviste tek bir ön-plan çocuğa (`INTERNAL` controller vb.) sahipse `Paired = true`, `Server = ch.ID`, `Target = ch.Service` olarak eşleştirilir.
2. **Yetim Alt Ağaç Yeniden Bağlama ve Dayanıklılık (`internal/engine/dag.go`)**
   - `DAG.ReattachedOrphans map[string]string` (`json:",omitempty"`) eklendi; `Compile(r)` varsayılanı `CompileRevision(r, 9)` oldu.
   - `reattachOrphans(rootID, detachedSet)`:
     - **Öncelik 1**: Yetim span’ı farklı servisteki eşleşmemiş bir RPC `CLIENT` çağrısıyla (servis adı veya zaman kapsama eşleşmesiyle) eşleştirir, `c.calls` kaydını günceller ve çift ücretlemeyi önler.
     - **Öncelik 2**: Eşleşen `CLIENT` yoksa ama yetim span ön-plan `SERVER` ise ve `[Start, End]` aralığı kök isteğin penceresi içine düşüyorsa, en dar kapsayan bağlı ön-plan span’a (veya köke) yeniden bağlar.
     - Yeniden bağlanan yetimler `OmittedBranches` / `UncertainCalls` listesine eklenmez.
   - `collapseInternalSpans`: Kök başında başlayıp yanıt sonrası `max(15ms, svcDur/10)` içinde kapanan `postFlush` sarmalayıcı `INTERNAL` span’ları (ör. Spring `Filter`) ile aynı servis içindeki iç içe `SERVER` sarmalayıcıları katlanır; Kural 4 (paralel dal koruma) artık kardeşini tamamen kapsayan dış zarfları veya bozuk/taşan zamanlı `INTERNAL` span’ları korumaz.
   - Trace Waterfall görünümünde `d.Bounds` dışında kalan ancak `Async` olmayan satırlar için **`Model dışı`** rozeti eklendi.
   - `c.span`: `revision >= 9` için çapraz-servis `windowFit` kırpma toleransı `max(20ms, xDur/4)`, aynı-servis `CLIENT` çağrıları için saat/kırpma toleransı `max(15ms, xDur/10)` olarak genişletildi.
3. **Motor Sürümü ve Telemetri (`internal/api/jobs.go`, `ui/src/Trace.jsx`, `ui/src/DatasetPanel.jsx`)**
   - `Version = "ttgs-9"`, `refreshResponseModel` içine `"ttgs-8"` uyumluluğu ve `CausalStats["reattached-orphan"]` eklendi.
   - Trace başlığına `Yeniden bağlanan yetim (N)` rozeti ve aktif snapshot özetine `Yeniden bağlanan yetim` kartı eklendi.
4. **Sayısal Golden Test (`internal/engine/dag_test.go`)**
   - `TestTTGS9OrphanReattachmentAndEnterpriseResilience`:
     - Eşleşen `CLIENT` (`POST → 10.32.44.30`) altındaki yetim `/v1/rating/approved-rating` + `rating-db` (`+4 ms` → `300 ms -> 304 ms`, `hits=1`).
     - Eşleşen `CLIENT` olmayan yetim `/portfolio/assets` + `portfolio-db` (`+5 ms` → `300 ms -> 305 ms`, `hits=1`).
     - `+10 ms` flush-sonrası kapanan `SpringSecurityFilter` katlaması ve `+5 ms` sapmalı `POST → besprod` (`+6 ms` → `300 ms -> 306 ms`, `hits=1`).

## Doğrulama Koşulları ve Sonuçlar

- **Go birim ve entegrasyon testleri (`go test -race -count=1 ./...`)**: Tüm paketler doğrulandı.
- **Statik analiz (`go vet ./...`)**: Temiz geçti.
- **Ana React build (`cd ui && npm run build`)**: Ayrı doğrulandı, temiz geçti.
- **Görselleştirme bundle (`cd ui/visuals && npm run build`)**: Ayrı doğrulandı, temiz geçti.
- **Frontend test dosyası kuralı**: `ui/` altında `*.test.*` / `*.spec.*` dosyası yok.
- **Container / Tarayıcı / Gerçek pilot notu**: Container ve gerçek OpenShift/Tempo pilotu bu ortamda koşulmadı; mevcut snapshot’larda **Yeniden oluştur** (veya yeni simülasyon) ile `ttgs-9` doğrudan denenebilir.

## Açık Kapılar

- Gerçek Tempo trace’lerinde `ttgs-9` sonrası hâlâ dışlanan bir dal kalırsa, o dalın `Trace.jsx` detayındaki `Kind`, `Start/End` ve `Parent` bilgileri (hassas veri olmadan) üzerinden ek kural/golden test değerlendirilebilir.
