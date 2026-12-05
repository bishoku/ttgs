# TTGS · Trace tabanlı gecikme simülasyonu

TTGS, Tempo’dan belirli bir UTC aralığındaki trace’leri alır ve aynı snapshot üzerinde servis, DB veya yönlü bağlantı başına ek RTT senaryolarını karşılaştırır. Sonuçlar giriş işlemi, iç servis, veritabanı ve tek isteğin kritik yoluna kadar izlenebilir.

## Docker Compose ile başlatma

Proje kökünde çalıştırın. İlk build, imajlar ve npm/Python bağımlılıkları için registry erişimi gerektirir.

```sh
docker compose up
```

Tarayıcıdan **http://localhost:8080** adresini açın. Compose uygulamayı, PostgreSQL 16’yı ve 10 servisli deterministik mock Tempo API’sini başlatır. Go API, React arayüzünü aynı porttan sunar. Worker’lar aynı süreçte çalışır. DuckDB her yayın sırasında Zstandard sıkıştırmalı Parquet tablolarını üretir, satır sayılarını doğrular ve PostgreSQL yayın kaydını yazar. İş tamamlandıktan sonra rapor görünür. Volume'lar container yeniden oluşturulduğunda korunur.

1. **Veri seti** ekranında bağlantıyı denetleyin. Mock kaynak için UTC **2025-12-01 00:00:00 → 00:02:00**, TraceQL **{}** ile snapshot oluşturun. Mock her saniyede bir kök üretir. İlk 12 saniye tüm golden örnekleri bir kez kapsar. Sınırdaki ek aday kök başlangıcına göre kapsam dışına alınır.
2. **Topoloji** ekranında snapshot, küme ve düğüm seçin. Kenar oku çağırandan hedefe yönelir. Bağlı giriş düğmeleri örnek trace’i açar.
3. **Simülasyon** ekranında hedef **db/test/shop//orders-main** için **3 ms** girin. Tamamlanan senaryoyu sonuç listesinden seçin. Seri DB endpoint’inin P95’i **180 → 300 ms**, bariyerli endpoint’inki **180 → 204 ms**, kontrol endpoint’inki **180 → 180 ms** olur. Sonuç satırından **En çok yavaşlayan isteği aç** düğmesiyle örnek isteğe geçin. **Kritik çağrıları göster** ile seçilen yoldaki çağrıları ve katkılarını inceleyin.
4. Çalışan Compose yığınında hızlı kabul kontrolü için şu komutu çalıştırın. Yeni bir snapshot ve run oluşturur.

```sh
python3 scripts/smoke.py
```

## Kendi Tempo kaynağınız

`.env.example` dosyasını `.env` olarak kopyalayın. `TEMPO_URL` container içinden ulaşılabilen query-frontend veya monolithic Tempo taban adresidir. Mac’te ana makinede çalışan Tempo için örnek adres `http://host.docker.internal:3200`.

```dotenv
TEMPO_URL=https://tempo.example.org
TEMPO_TENANT=my-tenant
TEMPO_TOKEN=
TEMPO_TLS_INSECURE=false
TEMPO_RATE=50
FETCH_WORKERS=16
COMPILE_WORKERS=4
REPLAY_WORKERS=4
```

`TEMPO_TLS_INSECURE=true` yalnızca TTGS’nin Tempo bağlantısında sertifika zinciri ve sunucu adı doğrulamasını kapatır. Varsayılan `false` değeridir. Ayarı yalnızca kontrollü test bağlantılarında kullanın. Kubernetes dağıtımında değişkeni `ttgs-config` üzerinden verebilirsiniz.


`docker compose up -d` ile değişen yapılandırmayı uygulayın. Kod değiştiğinde `docker compose up --build` kullanın. Kaynağın retention süresi içinden bir UTC aralığı seçin. Tenant ve bearer token yalnız backend'den gönderilir. Tenant başlığı gerekmiyorsa alanı boş bırakın. Özel CA için PEM dosyasını app container’ına mount ederek `SSL_CERT_FILE` ayarlayın. Tarayıcıya ve loglara token yazılmaz.

Keşif `GET /api/search` ile yapılır. Tam trace `GET /api/v2/traces/{id}` üzerinden JSON olarak alınır. Kaynak değişince tenant ve URL için ayrı veri dizini kullanılır. Mock yalnız boş filtreyi ve `{}` sorgusunu destekler; gerçek kaynakta TraceQL Tempo tarafından değerlendirilir.

## Analiz sözleşmesi

- Zaman UTC, aralık yarı açık, motor birimi tamsayı ns, rapor ms. Yalnız gözlenen çağrı başına **bir toplam ek RTT** uygulanır. Seri bağımlılıklar toplanır, birleşmelerde en geç biten dal belirleyicidir. Fiziksel Oracle fetch/execute sayısı, yeni retry ve kuyruk etkisi kapsam dışındadır.
- RPC için CLIENT ve SERVER parent bağıyla eşleşir. Servis kimliği ortam/namespace/isime (`deployment.environment*` / `k8s.cluster.name`, `service.namespace` / `k8s.namespace.name`, `service.name`), DB kimliği bunlara ek olarak adres (`server.address` / `net.peer.name`) ve DB adına (`db.namespace` / `db.name`) bağlıdır.
- Motor sürümü `ttgs-6`, standart OpenTelemetry verilerinde ek özel attribute gerektirmeden çalışacak biçimde tasarlanmıştır:
  - Örtüşen tamamlanmış alt span’ler varsayılan olarak paralel fork-join (`InferredJoins`) kabul edilir (`ttgs.join=all` opsiyoneldir).
  - Eşleşmiş RPC’lerde ve servis sınırını geçen `SERVER` span’lerinde saat kayması (birden çok kardeş span, `Links` veya küçük post-response flush taşması dahil) ana süre içinde hizalanır (`AlignedServers`).
  - `CONSUMER` dalları, ayrık tüketici kökleri ve ebeveyn yanıt döndükten sonra kapanan dallar `AsyncBranches` / `AsyncCalls` olarak ana yanıttan izole edilir; varsayılan olarak ön-plan simülasyonunu bloke etmez (`Scenario.StrictAsync: true` ile eski katı dışlama açılabilir).
  - Tekil üst/gateway span’i eksik olan trace’lerde etkin kök kurtarılır (`RecoveredRoot`).
- P95 değişimi = Q95(senaryo) − Q95(baseline). İstek artışının P95’i = Q95(senaryo − baseline). Genel dağılım tüm uygun trace’lerle hesaplanır. İç servis süreleri birbirine eklenemez.
- Dataset API’sinde `PerStratum` ile servis/endpoint/UTC saat/DB çağrı sayısı grubuna kota uygulanabilir (`MaxTraces` üst sınırı `250.000`’dir). Varsayılan tam sayımdır. Kota sonrasında N/n ağırlığı yalnız getirilen kohortu temsil eder. `StableWindows` son iki pencere eklemesi ve bootstrap güven aralığına ilişkin sayısal bir göstergedir. Trafik döngüsünü ve tail sampling etkisini ayrıca değerlendirin.
- Kimlik bilgileri deployment seviyesindedir. Tek deployment tek tenant ve tek yazıcı içindir. Varsayılan dış erişim localhost’a bağlıdır. Paylaşımlı kurulum için kimlik doğrulayan ters proxy ve tenant başına ayrı servis/PVC/DB erişimi kullanın.

## Toplu Trace İçe Aktarma (Bulk Import)

Tempo endpoint’i yanında, dışarıdan toplanan trace arşivleri doğrudan HTTP stream veya sunucu dizini (`IMPORT_DIR`) üzerinden içe aktarılabilir.

- **Desteklenen biçimler:** OTLP JSON / NDJSON (`.ndjson`, `.jsonl`, `.json`), Tempo `/api/v2/traces` JSON/NDJSON, Jaeger JSON (`{"data":[...]}`) ve sıkıştırılmış `.gz`, `.tar`, `.tar.gz`, `.tgz`, `.zip` arşivleri.
- **Parçalı trace birleştirme:** OTel Collector `fileexporter` çıktılarında farklı mikroservislere dağılmış aynı `traceId` satırları, 64 disk shard’ı üzerinden birleştirilir ve aynı SQL/PII temizliğinden (`SanitizeSpan`) geçirilir.
- **Sınırlar:** Varsayılan maksimum yükleme boyutu `2 GiB` (`MAX_IMPORT_MB` ile ayarlanabilir). `start` / `end` boş bırakılırsa zaman aralığı trace’lerden otomatik çıkarılır.

```sh
curl -F "files=@testdata/pilot-traces.ndjson.gz" -F "label=Pilot Import" http://localhost:8080/api/datasets/import
```

## API örnekleri

```sh
curl localhost:8080/api/connection
curl -H 'Content-Type: application/json' -d '{"Start":1764547200,"End":1764547212,"Query":"{}","Limit":1000}' localhost:8080/api/datasets
curl localhost:8080/api/jobs
```

`POST /api/runs` gövdesi aşağıdaki biçimdedir. Snapshot kimliğini ve kimlikleri kendi kataloğunuzdan seçin.

```json
{
  "Dataset": "<snapshot-id>",
  "Scenario": {
    "Name": "Orders DB taşıma",
    "Rules": [
      {"Target":"db/test/shop//orders-main","AdditionalRTTMS":3},
      {"Source":"test/shop/orders","Target":"db/test/shop//orders-main","AdditionalRTTMS":5}
    ]
  }
}
```

Servis kuralı için `{"Service":"test/shop/orders","Direction":"both","AdditionalRTTMS":2}` kullanın. Yön seçenekleri inbound/outbound/both. Çift kuralı hedef kuralını geçersiz kılar. Eşit öncelikte çakışma reddedilir. DC senaryosunda `Scenario.Network.DefaultDC` tanımlanarak yalnızca taşınan servis/DB’ler `After` haritasına yazılabilir; `RTT` yönlü matristir ve negatif delta (birlikte taşıma sonucu RTT azalması) desteklenir.

```sh
curl -H 'Content-Type: application/json' \
  -d '{"Anchors":["db/test/shop//orders-main"],"AdditionalRTTMS":3,"MaxAdditions":5,"PinEntries":true,"PinOtherDBs":true}' \
  http://localhost:8080/api/jobs/<dataset-id>/colocation
```

| Yol | İçerik |
|---|---|
| POST /api/datasets/import | Streaming multipart veya ham OTLP/Tempo/Jaeger (.json/.ndjson/.gz/.tar.gz/.zip) içe aktarım |
| GET /api/imports | `IMPORT_DIR` altındaki içe aktarılabilir yerel dosyalar |
| POST /api/datasets/import-local | `IMPORT_DIR` dosyalarından snapshot oluşturma |
| POST /api/jobs/{dataset}/colocation | DC taşımasında minimum overhead için birlikte taşınacak servis önerisi |
| GET /api/jobs/{id}/events | SSE ilerleme |
| POST /api/jobs/{id}/cancel veya /resume | İptal veya checkpoint’ten devam |
| GET /api/jobs/{dataset}/index veya /manifest | Katalog, katmanlar, dışlamalar veya snapshot üyeliği |
| GET /api/jobs/{dataset}/index?format=compact-v1 | Aynı indeksin sütun biçimi. Kenarların sırası ve tüm alanları korunur. |
| GET /api/jobs/{dataset}/neighbors?service=… | En çok 100 yönlü kenar ve gizlenen sayı |
| GET /api/jobs/{run}/report | Ağırlıklı dağılımlar, sıralama, kural eşleşmeleri, DB etkisi |
| GET /api/jobs/{dataset-veya-run}/trace/{trace-id} | Span, DAG, kritik yol, çağıran bağlamı, kural ve slack |
| GET /api/compare?a=…&b=… | Aynı snapshot, motor ve kohortla A/B |
| GET /metrics veya /health | Prometheus metrikleri veya canlılık |

### Bir trace’te RTT etkisini okuma

`GET /api/jobs/{run}/trace/{trace-id}` uygun trace için `pathImpact` döndürür. Tüm süreler nanosaniyedir. `MatchedRTTNS` kuralların eşleştiği çağrılara eklenen RTT toplamıdır. `PathAddedNS` bunun seçilmiş senaryo yolundaki kısmıdır. `PathHeadroomNS`, o yolun müdahaleden önce en uzun yoldan ne kadar kısa olduğunu verir. Kök süre artışı tam olarak `PathAddedNS - PathHeadroomNS` kadardır.

`Contributions` seçilen yolun ek süresini invocation ve kural bazında gösterir. Aynı RPC’nin istek ve yanıt payları birlikte sayılır. `PathChanged` kararlı seçimle izlenen yolun değiştiğini, `ScenarioHasTies` ise birden fazla yolun aynı yanıt süresini verdiğini belirtir. Örneğin 10 ms kısa kalan dala +10 ms uygulanırsa iki yol eşitlenir ve kök süre sabit kalır. +30 ms uygulanırsa dal öne geçer ve kök gecikmesi 20 ms artar.

## Geliştirme ve doğrulama

```sh
go test -race ./...
go vet ./...
(cd ui && npm ci && npm run build)
(cd ui/visuals && npm ci && npm run build)
docker compose config -q
```

Compose her iki web bundle’ını oluşturur. Yerel geliştirmede `go run ./cmd/mocktempo` ve ayrı bir terminalde `TEMPO_URL=http://localhost:3200 go run ./cmd/ttgs` çalıştırabilirsiniz. Go-only çalıştırmada katalog ve run dosyaları yereldir; PostgreSQL/Parquet yayın aşaması Compose yapılandırmasında aktiftir.

Mock kaynağın 24 farklı Tempo yanıtı (ilk 12 temel pilot şekil + 12 saat kayması, işaretsiz paralel ve async senaryosu) [testdata/pilot-traces.ndjson.gz](testdata/pilot-traces.ndjson.gz) içindedir. Üretici `go run ./cmd/fixtures`, 10.000 trace kalite taraması `go run ./scripts/quality.go`. Faz kanıtları [reports](reports) altında. İşletim, kapasite ve pilot sınırları için [işletim kılavuzu](deploy/OPERATIONS.md) ve [sürüm raporu](reports/F7.md).

## Gerçek Grafana Tempo ile yerel laboratuvar

Aynı 12 golden trace’i gerçek Tempo’nun OTLP/HTTP alıcısına yükleyen bir Compose profili de vardır. Fixture başlangıç zamanı güncellenir, ayrı bir trace kimliği üretilir ve seed işi 12 kimliğin aranabilir olmasını bekler.

```sh
docker compose -f compose.yaml -f deploy/compose.tempo.yaml up --build
```

Seed logundaki `python3 scripts/smoke.py --start ...` komutu tam olarak bu kohortu seçer. Bu profil şirket Tempo’suna veri göndermez. Seed hedefi yerel Compose servisidir.

## Faz commit’lerini mevcut çalışma kopyasına alma

Bu teslimdeki sekiz faz commit’i ttgs-phases.bundle içinde, ilk proje commit’inin devamıdır. Geçmişi incelemek için `git bundle verify ttgs-phases.bundle`, ayrı bir çalışma dizini için `git clone ./ttgs-phases.bundle ../ttgs-pilot` kullanın. Mevcut proje dizininde Git yazma izni varsa `scripts/import-phases.sh` çalışma dosyalarının teslim edilen ağaçla aynı olduğunu geçici indekste doğrular ve mevcut dalı fast-forward eder. Önceden stage edilmiş değişiklik veya farklılaşmış geçmiş varsa durur.
