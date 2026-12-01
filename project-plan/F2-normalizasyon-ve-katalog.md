# F2 · Normalizasyon ve bağımlılık kataloğu

**Takvim** · 4–5. haftalar · 22–30 kişi-gün

**Girdi** · F1 snapshot’ı ve F0 kimlik sözleşmesi. **Teslim** · Normalleştirilmiş span ve çağrı tabloları, servis/DB kataloğu, kalite ve bağımlılık indeksleri.

## Dönüşüm kuralları

- Her span için tenant, trace/span/parent ID, link, kind, servis, operasyon, UTC başlangıç ve bitiş, durum, namespace, ortam ve varsa DC tut. Süreyi tamsayı nanosaniye sakla, görünümde ms’ye dönüştür. Ham URL yerine route şablonunu kullan.
- Aynı ID ve aynı içerik kopyasını düşür. Çelişkili kopyayı kalite kaydıyla ayır. Servis kimliğinde ortam ve namespace kullan. DB hedefini onaylı mantıksal DB/instance eşlemesiyle çöz. Aynı teknolojiye sahip iki ayrı DB’yi sırf ikisi de Oracle diye birleştirme.
- CLIENT/SERVER eşleşmesinde trace ve parent ilişkisini doğrula. Tek kanonik invocation ID ata. Tek taraflı çağrı bayrağını ve kimlik kaynağını koru. Benzer isim ve yakın zaman tek başına eşleştirme için yeterli değildir.
- DB client span’inde eski ve yeni semantik alanları çöz. İç içe sürücü/ORM span’leri için F0’da doğrulanmış tek seviyeyi say. SQL metni, bind değerleri ve kullanıcı kimliklerini kalıcı analitik tablolardan çıkar.
- Çağıran → hedef yönünde servis/DB kenarı oluştur. Sayı, hata, süre dağılımı ve benzersiz trace sayısını sakla. Bilinmeyen hedefi ayrı gruba koy. DAG derleyicisi için ham ebeveyn ve link kanıtını koru.

## Kabul ve kanıt

- [ ] Referans veride iki yüzü görünen bir RPC tek çağrı, aynı DB’ye yapılan 40 ayrı işlem 40 çağrı, ORM ile sarılmış tek DB işlemi bir çağrı üretir.
- [ ] Katalog testi aynı adlı iki namespace’i ve iki DB instance’ını ayırır. Eski ve yeni attribute kullanan eşdeğer trace aynı mantıksal hedefi verir.
- [ ] Kopya, çelişkili ID, orphan, eksik kök ve bilinmeyen hedef için beklenen sayaçlar fixture ile birebir eşleşir. Kalite tablosundan kaynak trace’e gidilebilir.
- [ ] DuckDB ile tenant ve bölüm bazında detay çağrı sayısı, bilinen ve bilinmeyen hedeflerin toplu kenar sayılarına eşittir. İzole test tenant’ları birbirinin kataloğunu okuyamaz.
- [ ] Aynı manifest ve eşleme sürümünden yeniden üretim aynı sıralanmış mantıksal kayıtları verir. Yasaklı ham alan taramasında sıfır eşleşme bulunur.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F3](F3-execution-dag-ve-kritik-yol.md)
