# TTGS çalışma standardı

- Geliştirme önceliği ek RTT’nin uçtan uca gecikmeye etkisi, kritik yolun hangi çağrılardan geçtiği ve senaryoda nasıl değiştiğidir. Ekran performansı için mevcut düzey yeterli kabul edilir.
- Birim nanosaniye, aralık UTC [başlangıç, bitiş). API sunumu ayrıca ms kullanabilir.
- Mock Tempo ve motor için aynı deterministik fixture kullanılır. Yeni nedensellik kuralları için sayısal golden örnek eklenir.
- Faz tamamlanırken Go testlerini, ilgili kabul kontrollerini ve varsa frontend build'i çalıştır. Sonucu ve açık kapıları reports altında kaydet, sonra commit oluştur.
- SQL, bind değerleri ve kaynak token'ları analitik veriye veya loglara yazılmaz. Tenant deployment tarafından sabitlenir.
- Web frontend için bu aşamada test dosyası eklenmez.
- Kaynak URL ve tenant değiştirilince yeni veri alanı kullan. Tamamlanmayan job sonuçları yayınlanmaz. Parquet manifestini ve metadata kaydını job bitmeden doğrula.
- Yayın kontrolünde ana React build ile görselleştirme bundle’ını ayrı ayrı doğrula. Ölçüm raporunda HTTP handler, container, tarayıcı ve gerçek pilot sonuçlarının koşullarını yaz.
