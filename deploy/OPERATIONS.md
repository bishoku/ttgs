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
