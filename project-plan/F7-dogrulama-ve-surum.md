# F7 · Deneysel doğrulama ve pilot sürüm

**Takvim** · 15–16. haftalar · 24–33 kişi-gün

**Girdi** · F0–F6 çıkış kanıtları, deney ortamı ve dondurulmuş pilot kohortu. **Teslim** · Doğruluk ve kapasite raporu, kurulum paketi, işletim kılavuzu ve pilot kararı.

## Tahmini kontrollü ölçümle sınama

1. F0’daki bir seri DB akışı, bir beklenen paralel dal ve bir etkilenmeyen kontrol endpoint’i için veri, uygulama sürümü, bağlantı havuzu, önbellek durumu ve trafik karışımını sabitle. Kalibrasyon ve değerlendirme pencerelerini ayır. Yalnız baseline trace’leriyle tahmini üret.
2. İzole test ortamında seçilen uygulama–DB veya RPC bağlantısına ayrı koşularda toplam +0, +2, +5 ve +10 ms RTT uygula. İki yönde gecikme veriliyorsa hedef toplamı böl. Gerçek RTT farkını bağlantı seviyesinde ölç ve kaydet. Uygulama koduna sleep eklemek farklı bir müdahaledir.
3. Baseline ve müdahale koşularını zaman blokları içinde dönüşümlü çalıştır. Önerilen alt sınır koşul başına beş bağımsız bloktur. F5 belirsizlik hedefi sağlanana kadar gerekirse blok ekle. Aynı istek karışımı için gözlenen P50/P95 değişimini tahminle karşılaştır. P99’u yeterli örnek varsa değerlendir.
4. Gözlenen artış eksi tahmin hatasını endpoint, RTT ve DB çağrı sayısı grubuna göre incele. DB span başına bir RTT varsayımı bozuluyorsa pilot kararında o grubu ayır. Kaynak doygunluğu, yeni retry veya timeout oluşan koşuyu ayrı raporla.

## Sürüm kapıları

| Alan | Önerilen geçiş koşulu ve kanıt |
|---|---|
| Algoritma | F3/F4 golden suite tam geçer. Sıfır RTT replay’de tüm uygun trace’lerde fark sıfırdır. Gerçek kontrol koşusunun gürültüsü ayrıca ölçülür. |
| Tahmin | Her onaylı pilot endpoint ve RTT için P50/P95 artışındaki mutlak tahmin hatası ≤ max(2 ms, gözlenen mutlak artışın %20’si). Blok güven aralıkları, ölçülen RTT ve örnek sayısı rapordadır. Geniş belirsizlikle kalan sonuç için karar ertelenir. |
| Sıralama | En az beş değerlendirilebilir giriş varsa gözlenen ve tahmin edilen en çok etkilenen beş girişten en az dördü ortaktır. Daha küçük pilotta tüm sıralama ve eşitlikler elle incelenir. |
| Batch kapasitesi | Önerilen referans 8 vCPU, 32 GiB RAM ve yerel SSD. Bir milyon uygun trace, ortalama 50 span/trace üzerinde derlenmiş DAG ile tek senaryo replay + özet ≤30 dk, tepe worker belleği ≤24 GiB. Derleme ve ingestion ayrı zamanlanır. P95 ve en büyük DAG boyutu kaydedilir. |
| Dayanıklılık | Worker’ı bölüm ortasında durdurup yeniden başlat. Sonuç satırları ve sayısal özetler kesintisiz koşumla eşleşir. Yarım run rapor ekranında tamamlanmış görünmez. |
| İzolasyon ve işletim | Tenant sınırı API, depo ve job kayıtlarında test edilir. Token ve SQL değerleri loglara düşmez. Backup’tan manifest ve metadata geri yüklenerek aynı run tekrar üretilir. |
| Kullanıcı kabulü | F6 bütçeleri sağlanır. Platform sahibi kurulum, Tempo yük azaltma, iptal/devam, veri saklama/silme ve sürüm geri alma adımlarını test ortamında uygular. |

**Karar kaydı.** Pilot sahibi hangi endpoint’lerde, hangi RTT aralığında ve hangi trafik yükünde rapora dayanılabileceğini imzalar. Geçemeyen kapılarda gözlenen değer, hedef, veri kaybı, sorumlu ve yeniden test tarihi yazılır. Kurum geneline açılma kararı pilot kapsamı dışındaki kohortlar için ayrıca doğrulama gerektirir.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md)
