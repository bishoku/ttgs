# Pilot işletimi

## Kaynak bütçesi ve kayıtlar

İlk gerçek snapshot için beş dakikalık bir UTC aralığında ve düşük hızda başlayın. TEMPO_RATE arama ve getirme toplam sınırı (istek/s), FETCH_WORKERS getirme eşzamanlılığı, COMPILE_WORKERS ve REPLAY_WORKERS bağımsız iş havuzlarıdır. 429 sonrasında istemci Retry-After bekler ve otuz saniye boyunca yeni istekler için hızı yarıya indirir. 401/403 kalıcı hatadır. Kaynak retention, sorgu limiti, tenant yetkisi ve üretim trafik döngüsü için işletim sahibinin ölçümleri gerekir.

Snapshot dizininde candidates.json sabit aday listesini, checkpoint/ terminal durumları, traces/ temizlenmiş span’leri, manifest.json seçim ve checksum’ları, compiled/ DAG’ları, neighbors/ yönlü indeksleri tutar. Run results/ satır başına atomic checkpoint, summary.json toplu sonuçtur. Parquet yayın manifesti analytics/manifest.json içindedir. PostgreSQL ttgs_publications yayımlanan dataset ve senaryoların metadata kaydıdır. Aktif iş durumu job.json üzerinden yönetilir.

Tarayıcıda İptal/Devam kullanın. Servis kesintisi sonrası queued/running işler açılışta devam eder. Kaynak token’ını düzelttikten sonra başarısız işi devam ettirebilirsiniz. Sürüm değiştirilmiş bir motor ile önceki sürümden yarım kalan işleri karıştırmayın. Önce işleri bitirin/iptal edin ve yedek alın. Motor mantığı veya şema değiştiğinde internal/api.Version ve ilgili manifest sürümünü artırın, yeni dataset derleyin.

## Yedekleme ve geri yükleme

```sh
scripts/backup.sh backup-2026-12-01
TTGS_PORT=8081 scripts/restore.sh backup-2026-12-01 ttgs-restore
```

Yedekleme yazıcıyı geçici olarak durdurur, PostgreSQL dump ve snapshot arşivini checksum ile kaydeder ve uygulamayı başlatır. Geri yükleme yeni Compose proje adı ve boş volume ister. Aynı tenant, kaynak URL ve uygulama sürümünü kullanın. Geri yüklenen snapshot üzerinde önceki senaryoyu yeniden çalıştırıp summary.json içindeki Overall, Endpoints, Hits, Excluded ve ManifestHash alanlarını karşılaştırın. Yeni run kimliği, süre ve oluşturulma zamanı farklı olabilir.

```sh
docker compose exec -T app python3 /opt/ttgs/admin.py verify <job-id>
```

Bu kontrol PostgreSQL manifestiyle disk manifestini ve tüm Parquet bölüm hash’lerini karşılaştırır.

## Saklama ve silme

Saklama süresini tenant veri sahibi belirler. Bir snapshot ve ona bağlı run’ları silmek için önce listeyi alın. Sonra yedek alın, uygulamayı durdurun ve aynı komutu --apply ile çalıştırın. Silme geri alınamaz. Aktif job ile paralel çalıştırmayın.

```sh
docker compose run --rm --no-deps --entrypoint python3 app /opt/ttgs/admin.py purge <dataset-id>
docker compose stop app
docker compose run --rm --no-deps --entrypoint python3 app /opt/ttgs/admin.py purge <dataset-id> --apply
docker compose start app
```

## Kubernetes ve geri alma

deploy/kubernetes.yaml tek replikalı worker/API, PVC ve ClusterIP Service içerir. PostgreSQL ve Tempo dış servislerdir. İmajı kurum registry’sine yayımlayıp manifestteki ttgs:pilot referansını onaylı digest ile değiştirin. ttgs-config Secret’ında TEMPO_URL, TEMPO_TENANT, TEMPO_TOKEN ve DATABASE_URL sağlayın. Kimlik doğrulayan ingress veya erişim kontrolü platforma aittir. Paylaşımlı yazma, tek PVC’de birden çok worker deployment’ı ve anonim dış erişim bu profilin kapsamına girmez.

Geri alma için önce yeni işleri durdurun, eski imaj digest’ini ve uyumlu snapshot/metadata yedeğini ayrı volume’larda açın. Smoke kontrolü ve bir referans senaryo geçtikten sonra trafiği taşıyın. Compose down -v tüm yerel metadata ve snapshot volume’larını siler.

## Tekrarlanabilir deneyler

```sh
go build -o /tmp/ttgs-predict ./cmd/pilotpredict
python3 scripts/experiment.py --transport tcp --predictor /tmp/ttgs-predict
go run ./cmd/replaybench -n 1000000 -workers 8
go run ./cmd/topologybench /tmp/ttgs-topology-bench
```

Link deneyi sabit havuzda 40 seri işlem, 10 beklenen paralel işlem ve ayrı kontrol bağlantısı kullanır. Müdahale yalnız relay üzerinde iki yöne bölünür. Her koşulda ayrıca tek çağrı RTT kalibrasyonu yapılır, tahmin F0 fixture’ından alınır. Kalibrasyon ve değerlendirme örnekleri ayrıdır. Rapor P50/P95, mutlak hata ve blok bootstrap aralığı içerir. Gerçek TCP tekrarına uygun host ve uygulama–DB pilotu gerekir.

Replay benchmark aynı derlenmiş 50 span’lik şekli bir milyon farklı örnek kimliğinde oynatır. Disk okuma, gerçek dağılım, Parquet ve PostgreSQL yayımı bu mikrobenchmark süresine girmez. Kurumsal batch kabulünde gerçek saklama yolu, referans CPU/RAM/SSD ve uçtan uca run süresi birlikte ölçülmelidir.

### F6 tarayıcı ölçümünü tekrarlama

Donanım hızlandırmalı Chrome kurulu macOS veya Linux makinede proje kökünden çalıştırın. Referans bellek 16 GB, viewport 1920 × 1080’dir. Ölçüm ayrı bir fixture veri dizini ve geçici Chrome profilleri kullanır. Ana React dosyaları ile görselleştirme bundle’ını sırayla derleyin.

```sh
npm --prefix ui ci && npm --prefix ui run build
npm --prefix ui/visuals ci && npm --prefix ui/visuals run build
bench_dir=$(mktemp -d)
source_dir=$(python3 -c 'import hashlib; print(hashlib.sha256(bytes(1)+b"http://mocktempo:3200").hexdigest())')
go run ./cmd/topologybench "$bench_dir/$source_dir"
TEMPO_URL=http://mocktempo:3200 TEMPO_TENANT='' DATA_DIR="$bench_dir" LISTEN_ADDR=127.0.0.1:18083 go run ./cmd/ttgs
```

Başka bir terminalde Chrome yolunu platforma göre ayarlayın. Ölçüm istemcisini geçici dizine kurun. Yerel koşumda Node.js 26.3 kullanıldı. İkinci Chrome oturumu yalnız index API yükünü ölçer. Yerel sunucuyu deney sonunda Ctrl+C ile kapatın.

```sh
bench_tools=$(mktemp -d)
npm install --prefix "$bench_tools" puppeteer-core@25.19.0
CHROME_BIN='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
NODE_PATH="$bench_tools/node_modules" node scripts/browser-benchmark.mjs \
  http://127.0.0.1:18083 "$bench_tools/browser-result.json"
```

JSON çıktısında açılış süreleri, 100 seçim, komşuluk ve index süreleri, iki görünümün FPS örnekleri ve aşama bazında renderer RSS bulunur. Bellek 200 ms aralıkla örneklenir. Kısa tepeler örnekler arasına düşebilir, paylaşılan GPU sürecinin belleği ayrı kalır. Makine özellikleri, WebGL durumu ve Chrome sürümü de kaydedilir.

Aynı sekmede grafik ve API yükünü birlikte sınamak için komuta son argüman olarak `combined` verin ve farklı bir çıktı dosyası seçin.

Tarayıcı, tamamlanmış dataset için `index?format=compact-v1` kullanır. Yeni dataset dizininde `index-compact-v1.json` bulunur. Eski snapshot için API bu gösterimi istek sırasında `index.json` üzerinden üretir. Varsayılan `/index` nesne dizisini sunmaya devam eder. Benchmark, her API okumasında kompakt yanıtı JSON olarak çözer ve aynı istemci fonksiyonuyla kenar nesnelerini yeniden oluşturur.

Kompakt gösterimde satır sayısı `Edges.Length` alanındadır. `Source`, `Target` ve `Type`, ortak `Strings` sözlüğündeki konumu; `DurationBuckets`, dokuz elemanlı histogramların `Buckets` sözlüğündeki konumunu taşır. Her sayısal sütun satır sırasına göre bir dizidir; tüm değerleri aynı olan sütun tek sayıyla kodlanır.
