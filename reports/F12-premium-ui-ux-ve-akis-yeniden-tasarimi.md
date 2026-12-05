# Faz 12 — Premium UI/UX Tasarım Sistemi ve Uçtan Uca Analiz Akışı Yeniden Tasarımı

## Amaç

TTGS web arayüzünü gözlemlenebilirlik ve gecikme mühendisliği standardında, kullanıcıyı baştan sona yönlendiren, trace uygunluk/dışlama nedenlerini şeffaf biçimde açıklayan ve bağımlılık haritası, kritik yol ile yürütme akışını (Execution DAG) tek bakışta okunabilir kılan bir tasarım sistemine taşımak.

## Uygulanan Tasarım ve UX Değişiklikleri

1. **Katmanlı Premium Tasarım Sistemi (`ui/src/style.css`, `ui/index.html`)**
   - Modern Web Guidance uyumlu `@layer tokens, base, layout, components, utilities;` CSS katman mimarisi kuruldu.
   - Koyu arduvaz (`#0b1622`) üst çubuk, yüksek kontrastlı kart yüzeyleri, `tabular-nums` sayısal hizalama, tutarlı servis (`#0d9488`) / veritabanı (`#d97706`) / kritik yol (`#dc2626`, `#ea580c`) / sağlıklı (`#059669`) renk dili ve yumuşak derinlik gölgeleri eklendi.
2. **Yönlendirmeli 4 Adımlı Akış Çubuğu ve Uygulama Kabuğu (`ui/src/main.jsx`)**
   - Özel SVG marka amblemi, aktif motor rozeti (`ttgs-9`) ve tenant rozeti eklendi.
   - Üst çubuk altına **Analiz Akışı (Workflow Rail)** eklendi: `1. Veri seti` → `2. Bağımlılık haritası` → `3. Simülasyon` → `4. Birlikte taşıma` adımları canlı tamamlanma/sayı rozetleri ve bağlamsal sonraki adım CTA’sı ile gösterilir.
   - Eski motorla derlenmiş snapshot aktifse tek tıkla güncel motorla yeniden oluşturma banner’ı (`.upgrade-banner`) sunulur.
   - `scripts/browser-benchmark.mjs` seçicileri (`nav button` metinleri, `label` metinleri, `canvas.sigma-mouse`, kenar sayacı `<p>`) korundu.
3. **Trace Uygunluk Hunisi ve Dışlama Açıklayıcı (`ui/src/TraceHealth.jsx`, `ui/src/DatasetPanel.jsx`, `ui/src/SimulationView.jsx`)**
   - Hem **Veri seti** hem **Simülasyon** ekranlarında ortak `TraceHealth` bileşeni entegre edildi.
   - Orantılı **Uygunluk Hunisi** (`Tam uygun`, `Kısmi / kurtarılan`, `Dışlanan`), nedensellik kurtarma çipleri (`Katlanan internal`, `Yeniden bağlanan yetim`, `Saat hizalanan RPC`, `İzole async dal` vb.) ve **Neden dışlandı?** kartları (her dışlama kodu için Türkçe açıklama + aksiyon önerisi) eklendi.
4. **Bağımlılık Haritası ve Grafikler (`ui/visuals/visualizations.js`, `ui/src/Topology.jsx`)**
   - Sigma WebGL bağımlılık haritasında düğüm boyutları trafik derecesine göre orantılandı (`5..10`), RTT etkili kenarlar ve düğümler mercan kırmızı (`#e11d48`) ile vurgulandı, harita üzerine yüzen HUD lejantı (`.topo-hud`) eklendi.
   - ECharts dağılım grafiklerinde koyu slate tooltip, yuvarlatılmış çubuk köşeleri ve kesikli ızgara çizgileri uygulandı.
5. **3 Sekmeli Trace & Kritik Yol İnceleme Stüdyosu (`ui/src/Trace.jsx`, `ui/src/Visuals.jsx`)**
   - Sabit koyu başlıklı (`trace-sticky-head`) modal stüdyo ve 3 sekme:
     - **Yürütme Akışı & Kritik Yol**: Kritik yol süre kırılımı çubuğu + tıklanabilir **Kritik Yol Özeti Şeridi (`.crit-strip`)** + gölgeli, sol durum şeritli yeni **Execution DAG (`DagPlot`)** + adım tablosu.
     - **Servis & DB Waterfall**: Varsayılan temiz `Servis & DB` ağacı, `Ham span’lar` geçişi, `Kritik` / `Hizalı` / `Async` / `Model dışı` rozetleri ve span ilişki paneli.
     - **Tanılama & Dışlama**: `describeExclusion` ile dışlama nedenleri, saat sınırı uyarıları, asenkron izolasyonlar ve kurtarılan yetim/zarf/saat kayıtları.

## Doğrulama Koşulları ve Sonuçlar

- **Ana React build (`cd ui && npm run build`)**: Temiz geçti (`dist/assets/index-Dktgr0ya.js`, `322.82 kB`; `index--PyRakWh.css`, `30.06 kB`).
- **Görselleştirme bundle (`cd ui/visuals && npm run build`)**: Ayrı doğrulandı, temiz geçti (`../dist/visualizations.js`, `671.9 kb`).
- **Go statik analiz ve testler (`go vet ./...`, `go test -count=1 ./internal/engine/... ./cmd/... ./internal/tempo/...`)**: Tüm paketler geçti.
- **Frontend test dosyası kuralı**: `ui/` altında `*.test.*` / `*.spec.*` dosyası yok.
- **Container / Tarayıcı / Gerçek pilot notu**: Bu fazda yalnızca web frontend ve görselleştirme bundle’ı yenilendi; canlı container ve gerçek Tempo pilot tarayıcı testi bu ortamda koşulmadı.
