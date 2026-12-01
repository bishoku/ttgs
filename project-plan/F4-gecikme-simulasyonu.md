# F4 · Deterministik gecikme simülasyonu

**Takvim** · 9–10. haftalar · 24–30 kişi-gün

**Girdi** · F3 uygun DAG’ları, baseline ve yerleşim kataloğu. **Teslim** · Senaryo şeması, kural derleyicisi, batch replay ve trace bazında değişen yol.

## Senaryo sözleşmesi

```yaml
name: musteri-db-tasima
dataset: pilot-v1
model: deterministic
rules:
  - source: {type: service, name: customer-service}
    target: {type: database, name: customer-oracle-db}
    additional-rtt-ms: 5
```

Öncelik sırası yönlü servis→DB veya servis→servis çifti, tek hedef DB veya yönlü servis kuralı, ardından DC topolojisi varsayılanıdır. Servis inbound/outbound/both RPC uçlarını seçer. Both aynı invocation’ı yalnız bir kez seçer. Eşit öncelikte aynı çağrıyı kapsayan kuralları çalıştırmadan reddet. Negatif/sonlu olmayan RTT, yanlış birim ve bilinmeyen katalog kimliğinde alan hatası ver. Katalogda bulunup seçilen trace’lerde hit almayan kurala sıfır eşleşme raporla.

**Yerleşim karşılaştırması.** İki yerleşim haritası ve yönlü bağlantı RTT tablosuyla çağrının eski/yeni yolunu çöz. Ek süre yeni RTT eksi mevcut RTT’dir. V1 yalnız artış veya sıfır değerini kabul eder. Eksik DC bilgisi bulunan ilgili çağrıları bildir ve topoloji senaryosunu çözülene kadar çalıştırma.

## Replay

DAG’ı salt okunur tut. Her eşleşen invocation için toplam ek RTT’yi yalnız bir kez ağırlık katmanına yaz. Pilot varsayımı RPC’de yarı istek, yarı yanıt segmenti, DB’de tek operasyon segmentidir. Her iki RPC segmentinin nedensel konumu F3’te doğrulanır. Topolojik sırada F3 bağıntısını yeniden çalıştır, değişen kritik yolu kaydet. Trace overhead’i simüle süre eksi **yeniden kurulan** baseline’dır. Gözlenen süre ve yeniden kurma hatası ayrıca saklanır.

## Zorunlu sayısal kabul örnekleri

| Fixture | Ek RTT | Beklenen kök artışı |
|---|---:|---:|
| 3 sıralı RPC | 5 ms/çağrı | 15 ms |
| 3 eşit süreli, birlikte beklenen paralel RPC | 5 ms/çağrı | 5 ms |
| Aynı seri yolda iç içe iki RPC | 5 ms/çağrı | 10 ms |
| 40 sıralı DB işlemi | 3 ms/işlem | 120 ms |
| 10 eşit süreli paralel DB işlemi | 3 ms/işlem | 3 ms |
| CLIENT + SERVER, bir RPC | 5 ms | 5 ms |
| 20 ms boşluğu olan dal | 5 ms | 0 ms |
| 10 ms boşluğu olan dal | 30 ms | 20 ms ve yeni kritik yol |
| Eşleşmeyen hedef / sıfır RTT / detached dal | çeşitli | 0 ms |

- [ ] Tablodaki tüm sonuçlar tam eşleşir. 180 ms baseline, kritik yolda 40 DB işlemi ve +3 ms için sıralı sonuç 300 ms, beşerli sekiz eşzamanlı grup için 204 ms’dir. Gruplar arasında bariyer vardır.
- [ ] Genel +3 ms ve özel +5 ms aynı çağrıda +5 ms verir. Eşit öncelik çakışması reddedilir. Kısmi trace dışlama nedenini korur.
- [ ] Aynı dataset üzerinde eşzamanlı iki senaryo, ayrı çalıştırmayla aynı trace sonuçlarını verir. Girdi DAG checksum’ları sabittir. Sıfır değişiklikte tüm uygun trace’lerin süre ve seçilmiş yolları aynıdır.
- [ ] Kural eşleşme sayısı, etkilenen benzersiz çağrı sayısı, uygun/dışlanan trace sayısı ve çalıştırma süresi run özetinde görünür.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F5](F5-etki-analizi.md)
