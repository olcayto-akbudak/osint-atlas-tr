# Değişiklikler

## v6.5-dev (EXE: 15.11.2026, SHA256 23fcce6a…ce29f9)

### 1. Haberleşme yapısı çevresi nüfus — seçince kendiliğinden, iki ölçüyle
- **Kuleye tıklamak yeterli:** OSM haberleşme yapısının (görünen alan katmanı ve tarama sonuçları) açılır penceresi açılınca nüfus kendiliğinden hesaplanır ve pencerenin içinde gösterilir; ayrıca haritaya halkalar ve bölge çizilir, ayrıntı “Kule / nokta çevresi nüfus” aracına yazılır.
- **Yeni uç nokta `/api/tower-population`** (`towerpop.go`), tek istekte iki ölçü:
  1. **Halkalar:** WorldPop `/catchment` ile yer yüzeyinde (jeodezik) ölçülen 0,5 / 1 / 2 / 3 / 5 / 10 km (ve seçilen yarıçap) halkaları: her halkadaki ve kümülatif nüfus. Eskiden yaklaşık derece dönüşümlü 64 köşeli çokgen kullanılıyordu.
  2. **Bu kuleye en yakın bölge:** kulenin, haritada yüklü komşu kulelere (OSM kesin yapılar + OpenCellID siteleri) göre Voronoi hücresi, seçilen yarıçapla kırpılır ve WorldPop `/population` ile sayılır. Aynı kişi yakındaki iki kuleye birden sayılmaz. 50 m içindeki kayıtlar aynı site sayılır; 2R'den uzak kuleler hücreyi etkilemez.
- **Yıl:** içinde bulunulan yılın WorldPop projeksiyonu (2026; eskiden sabit 2025). Kilis merkez 3 km: 2025 → 105.512, 2026 → 105.759.
- **Yarıçap seçenekleri:** 0,5 / 1 / 2 / 3 / 5 / 10 / 15 km.
- Uyarılar: 10 km içinde nüfus yoksa (deniz/veri dışı) yazılır; iki WorldPop isteğinden biri başarısızsa diğerinin sonucu uyarıyla gösterilir.
- **Doğruluk sınırları (arayüzde yazar):** WorldPop 100 m modellenmiş yerleşik (gece) nüfustur; abone/telefon sayısı, anlık kalabalık veya kapsama alanı değildir. En yakın kule bölgesi yalnız yüklü kulelere göredir; kaydı olmayan kuleler, işletmeci ayrımı, anten yönü, yükseklik ve arazi hesaba katılmaz.

### 2. Askerî koordinat (MGRS) girişi
- Koordinat kutusu artık ondalık / DMS / UTM'nin yanında **MGRS** kabul eder: `37SCA 59900-55885`, `37S CA 59900 55885`, `37sca5990055885`; 2–10 rakam (10 km … 1 m hassasiyet). Hassasiyet 1 m'den kabaysa karenin merkezine gidilir ve kare haritada çizilir.
- 100 km kare harfi bölge bandıyla uyuşmazsa, I/O harfi veya tek sayıda rakam varsa giriş reddedilir.
- Çıktılarda MGRS askerî biçimde gösterilir (`37SCA 59900-55885`); yer kartına da MGRS satırı eklendi.
- **Rota başlangıç/ara/varış kutuları** da koordinat ve MGRS kabul eder (yer araması yapılmadan doğrudan kullanılır).
- Doğrulama: UTM dönüşümü bağımsız Krüger serisiyle karşılaştırıldı (fark < 1 mm); dünya genelinde 9 noktada gidiş-dönüş ≤ 1,5 m.

### Testler
- `go test` 76/76 (yeni: Voronoi hücre geometrisi — daire alanı, kesit, kare; uç nokta isteği/yanıtı, yarıçap ekleme, kısmi hata, geçersiz girdi).
- `osintcore.test.js` 23/23 (yeni: MGRS örnek biçim ve çeşitleri, hassasiyet, gidiş-dönüş, geçersiz girişler) · `navcore.test.js` 12/12 · `check_html.py` temiz.

## v6.4-dev (EXE: 15.11.2026, SHA256 e253874a…f3f32d)

### Uydu verisi — yedek kaynak, doğruluk ve yeni gruplar
- **Canlı ölçüm (15.11.2026):** CelesTrak bu IP'ye yeniden HTTP 200 veriyor; v6.3'teki 403 geçiciydi. Asıl sorun engel sırasındaki yedeğin darlığıydı: SatNOGS'ta Sentinel/Landsat **yok**, GPS 2, Starlink 6 uydu vardı.
- **İkinci yedek kaynak: TLE API** (`tle.ivanstanojevic.me`, CelesTrak verisinin aynası). CelesTrak engelliyken ve diskte ≤14 günlük veri yokken SatNOGS + TLE API **birlikte** kullanılır, 6 saat diskte tutulur (`tle-_tleapi-<grup>.json`).
  - CelesTrak duraklatılmışken canlı sonuç: istasyonlar 10, meteoroloji 51, GPS 21, Starlink 257, yer gözlem 46 (Sentinel-1/2/3/5P/6, Landsat 7/8/9 dahil), Türk uyduları 12.
- **Atmosfere girmiş kayıtlar atılır:** yedek kaynaklar dönmüş araçların son TLE'sini de tutuyor (ölçüldü: “CREW DRAGON 6” epoch'u 1168 gün önce, 28 eski Starlink). Yedekte epoch'u **30 günden eski** kayıtlar çıkarılır, kaç kayıt çıkarıldığı uydu kartında yazar.
- **Tekilleştirme:** aynı uydu iki kaynakta varsa NORAD numarasına göre tek kayıt kalır, en yeni epoch seçilir. Enkaz (DEB), roket gövdesi (R/B), AKM, PLAT kayıtları atılır (SatNOGS'taki çift “ISS (ZARYA)” sorunu giderildi).
- **Hata düzeltmesi:** CelesTrak “son indirmeden beri güncellenmedi” derse diskteki veri artık **güncel** sayılır, kontrol zamanı diske yazılır. Eskiden bu yanıt hata sayılıp gereksiz yere yedeğe/“eski veri” uyarısına düşülüyordu.
- **Yeni harita grupları:** “Yer gözlem (Sentinel, Landsat…)” ve **“Türk uyduları”** (Türksat, Göktürk, İMECE, RASAT, BİLSAT; CelesTrak `NAME=` sorgularıyla, alt dize eşleşmesi süzülür: ör. ELARASAT atılır). Canlı: CelesTrak'tan 16 kayıt.
- **Yer gözlem grubu:** CelesTrak `resource` grubunda Sentinel-1C/1D yok (ölçüldü); grup artık `NAME=SENTINEL-1` sorgusunu da içerir (2 saatte 1 ek istek).
- **Görüntüleme uydusu geçiş tahmini:** Sentinel-1D, **Göktürk-1A, Göktürk-2, İMECE** eklendi. Türk uyduları çevik (yönlendirilebilir) olduğundan sabit şerit yerine ±30° eğik bakış varsayımıyla erişim koridoru kullanılır (≈390 km) ve sonuçta böyle yazılır. TLE önbelleği yedek/eski veride 30 dk, normalde 2 saat sonra yenilenir (eskiden sayfa kapanana kadar hiç yenilenmiyordu).
- `/api/diag` → `tle`: kontrol zamanı ve yedek önbellekleri de gösterilir.

### Testler
- `go test` 73/73 (yeni: birleşik yedek + tekilleştirme + eski epoch süzgeci, yedek disk önbelleği, “güncellenmedi” yanıtı, Türk uyduları ad sorguları ve ELARASAT süzgeci, epoch ayrıştırma). Testler sabit tarihe bağlı değildir.
- `navcore.test.js` 12/12 · `osintcore.test.js` 22/22 · `check_html.py` temiz.
- Test EXE'siyle canlı: 7 grubun tümü CelesTrak duraklatılmışken yedekten 200; CelesTrak açıkken yer gözlem 167, Türk uyduları 16; arayüzde yeni gruplar ve Göktürk-2 geçiş tahmini (Kilis) çalıştı.
- `Sentinel-1C/1D`'nin yeni ad sorgusuyla gruba girmesi birim testinde ve tek CelesTrak isteğiyle doğrulandı; aynı grubu 2 saat içinde yeniden indirmemek için uygulama içinden tekrar çekilmedi.

## v6.3-dev (EXE: 14.11.2026, SHA256 3f259cfb…c9e6fe)

### 1. Uydu ve yörünge analizi düzeltildi
- **Neden (canlı ölçüm):** CelesTrak bu bilgisayarın IP'sine tüm gruplar için HTTP 403 döndürüyor (hiç indirilmemiş gruplar dahil). CelesTrak aynı veriyi 2 saatten sık indiren istemcileri engelleyebilir; v6.2'ye kadar TLE yalnız bellekte tutuluyor, EXE her açılışta yeniden indiriyordu.
- TLE her grup için diske yazılıyor (`tle-<grup>.json`); 2 saatten önce CelesTrak'a tekrar gidilmiyor (yeniden başlatmada da).
- 403/429 alınırsa 12 saat CelesTrak'a hiç gidilmiyor (`celestrak-block.json`); engel aşılmaya çalışılmıyor.
- Bu sürede sırasıyla: diskteki eski TLE (≤14 gün, yaşı gösterilir) → SatNOGS DB (Space-Track kaynaklı, **kısmi**: ör. istasyonlar 4, meteoroloji 40 uydu; Sentinel yok). Kaynak, yaş ve uyarı uydu kartında yazıyor.
- Uydu isteği istemci zaman aşımı 60 sn (yedeğe geçiş süresi için).
- OurAirports CSV (~12 MB) artık diske yazılıyor (7 gün), her açılışta indirilmiyor; okuma sınırı 40 MB (eski 12 MB sınırı dosyayı kesebiliyordu).

### 2. Haberleşme yapısı taraması (alan / şehir)
- **🗼 Haberleşme yapısı taraması** bölümü: haritada iki köşeye tıklayarak alan seçme (≤1,5°) veya şehir/ilçe adıyla **gerçek idari sınır içi** tarama (Overpass `area`), sınır çizgisi (Nominatim lookup) haritada.
- Özet: tür, işletmeci, hizmet; OpenCellID verisi varsa aynı sınır içindeki hücre ve tahmini LTE site sayısı (sınır içi nokta–çokgen süzgeci). CSV indirme, AI özet.
- Canlı: Kilis il sınırı içinde **27** yapı (kutu taramasında 28 — biri il dışında); 119 km²'lik seçili alanda 3 yapı.

### 3. Kararlılık
- **Tek örnek:** EXE ikinci kez açılırsa çalışan örnek tarayıcıda açılır, ikinci sunucu başlatılmaz (canlı doğrulandı).
- **Günlük dosyası** `atlas.log` (2 MB'ta döner; anahtar/URL yazılmaz).
- **Bellek önbelleği temizliği:** 10 dakikada bir; 48 saatten eski kayıtlar ve 250 MB üstü en eskiler atılır.
- **Panik koruması:** bir istekte hata olursa yalnız o istek 500 döner, sunucu çalışmaya devam eder.
- **🩺 Sistem durumu** paneli (`/api/diag`): sürüm, çalışma süresi, bellek, önbellekler, TLE kaynakları, CelesTrak duraklatması, son uyarılar, arayüz hataları.
- Arayüz: sekme görünmezken periyodik sorgular durur, geri dönünce yenilenir; beklenmeyen hatalar kısa bildirimle gösterilip kaydedilir.
- HTTP sunucu: boşta bağlantı zaman aşımı ve başlık boyutu sınırı.

## v6.2-dev (EXE: 14.11.2026, SHA256 87f5a5ce…e8ac77e)

### Baz istasyonları
- **OSM haberleşme yapıları düzeltildi.** Eski sorgu yalnız harita merkezinin 10 km çevresine, yalnız noktalara ve dar bir etiket setine bakıyordu (Kilis'te 1 kayıt). Artık:
  - Görünen alanın tamamı (≤1,5°×1,5°) sorgulanıyor; nokta, alan ve ilişki (nwr) birlikte alınıyor.
  - Dizinlenmiş tam etiketler: `man_made=mast`, `tower:type=communication`, `communications_tower`, `antenna`, `communication:mobile_phone`, `telecom`.
  - Haberleşme dışı kuleler (gözetleme, minare, aydınlatma, gözlem vb.) sunucuda çıkarılıyor; türü belirsiz direkler ayrı işaretleniyor.
  - Yoğun yerlerde ızgara gruplama; açılır pencerede işletmeci, yükseklik, hizmet (mobil/TV/radyo/mikrodalga), son düzenleme tarihi, çevre nüfusu ve vakaya ekleme.
  - Canlı ölçüm (Kilis ili): **28 haberleşme yapısı** (15 direk, 6 kule, 6 anten, 1 türü belirsiz; 33 sn, overpass-api.de).
- **OpenCellID (yeni):**
  - Şifreli anahtar; Türkiye (MCC 286) dosyasını tek tıkla indirme veya siteden indirilen `286.csv.gz` / `.csv` dosyasını içe aktarma.
  - Yerel ikili dizin (`opencellid-cells.bin`); görünen alan sorgusu, operatör (Turkcell/Vodafone/Türk Telekom) ve teknoloji (2G/3G/4G/5G) filtreleri.
  - **LTE tahmini site** modu (eNodeB = Cell ID ÷ 256), 3000+ kayıtta gruplama, “ölçüm yayılımı” çemberi.
  - Haritada zorunlu “© OpenCelliD CC BY-SA 4.0” kaynak gösterimi.
  - Canlı doğrulama: `getInBox` alan API'si artık yok (404), alan sorgusu bu yüzden yerelde; indirme uç noktası çalışıyor (geçersiz anahtara `INVALID_TOKEN`); CSV sütunları resmî belgeyle doğrulandı; ülke dosyaları son 18 ayın hücrelerini içerir.
  - **Gerçek OpenCellID verisiyle denenmedi** (anahtar yok); arayüz sentetik 400 hücrelik dosyayla denendi.
- Overpass: ağır sorgular için deneme başına özel süre (`overpassQueryT`); kule sorgusunda 3 × 60 sn ≈ 190 sn, tarayıcı sınırı 200 sn.
- Yerel AI: OpenCellID alan istatistiği için “🧠 AI özet”.

## v6.1-dev (hazırlanıyor)

### Düzeltme — OSM kule sorgusu “signal is aborted without reason”
- Neden: tarayıcı 17 sn'de isteği gerekçesiz kesiyordu; Overpass o gün 3 sunucuda ~112 sn sürüp zaman aşımına düşüyordu (ölçüldü).
- Kule sorgusu artık 130 sn bekler, aynı anda tek sorgu gönderir, ilerleme mesajı gösterir. Tüm `jsonFetch` zaman aşımları Türkçe gerekçeyle ve sunucunun JSON hata türüyle raporlanır.

### Canlı trafik (TomTom; anahtar yalnız yerel sunucuda)
- Sorun: canlı trafik yalnız düğmeyle birkaç örnek noktada sorgulanıyordu; anahtar ve TomTom akış servisi çalışıyordu (Kilis merkez, HTTP 200, 21 km/sa).
- **Canlı akış katmanı** (`/api/traffic-tile/{z}/{x}/{y}.png` vekili, 2 dk önbellek, 2 dk'da bir yenileme, yakınlaştırma 6+).
- **Rotadaki olaylar** (`/api/traffic-incidents`, TomTom Incident Details v5, Türkçe): rota ≤60 km parçalara bölünür, rotaya ≤150 m olaylar km'siyle listelenir ve haritada renkli çizilir (kapanış/kaza/sıkışıklık/yol çalışması).
- **Canlı trafikli varış süresi** (`/api/traffic-eta`, TomTom Routing traffic=true); OSRM mesafesiyle karşılaştırılır, %10'dan fazla farkta uyarır.
- **Navigasyonda** 5 dk'da bir kalan rotadaki olaylar ve canlı trafikli kalan süre yenilenir; ileride ilk olay mesafesiyle gösterilir.
- Canlı doğrulama (kullanıcının anahtarıyla): karo HTTP 200; Gaziantep çevresi 28 olay; Gaziantep→Kilis rotasında 7 olay (6 kapanış); TomTom ETA 57 dk (trafiksiz 54 dk).

### Yerel yapay zekâ yaygınlaştırıldı
- Yeni yer adlı sorular: hava (“Kilis'te hava durumu”), nüfus (“Gaziantep nüfusu 5 km”), uydu görüntüsü tarihi, trafik, yangın (FIRMS), afet (GDACS), yakın depremler (AFAD, 100 km). Yanıt API kanıtından üretilir.
- Her katmanda **🧠 AI özet** düğmesi: deprem, GDELT, GDACS, FIRMS, OSM değişiklikleri, GPS göstergesi, rota hız/kamera, TomTom kesitleri, rota olayları, vaka dosyası (`/api/ai-summarize`).
- Model Ollama açıksa açılışta kendiliğinden bulunur; örnek sorular listesi eklendi.
- Doğrulama güçlendirildi: Türkçe binlik ayırıcı (1.188.603), ı/i katlaması (Kandilli “TUNCELI”), sözcük bazında İngilizce reddi (“Kilis'in” yanlış alarm vermez); reddedilen özet gerekçesiyle bir kez daha denenir.
- Sınırlama: küçük model (qwen2.5:3b) sayıyı doğru alıp anlamı karıştırabilir (ör. yoğunluğu nüfus diye yazmak); bu, sayı/il adı denetimiyle yakalanamaz. Doğrulanmış API yanıtı her zaman özetin üstünde gösterilir.

### Düzeltme — “Konumumu başlangıç yap” hata veriyordu (kullanıcı bildirimi, v6.1-dev EXE)
- Neden: düğme yalnız önceden gelmiş bir konumu kullanıyordu; konum izleme yalnız yüksek doğruluk (GPS) istiyor ve zaman aşımında düşük doğruluğa geçmiyordu. GPS'siz dizüstü bilgisayarlarda ilk konum hiç gelmeyebiliyordu.
- Artık düğme konumu kendisi ister: önce hızlı Wi‑Fi/ağ konumu, olmazsa GPS; sonra izlemeyi de başlatır.
- Konum izleme GPS'ten konum alamazsa otomatik olarak Wi‑Fi/ağ konumuna geçer.
- Hata mesajları nedeni söyler; Windows'ta “Masaüstü uygulamalarının konumunuza erişmesine izin ver” ayarı belirtilir.
- Yeni “Başlangıcı haritadan seç” düğmesi (konum hiç alınamazsa).
- Doğrulama: tarayıcıda Windows konum davranışı taklit edilerek 5 durum (ağ konumu hemen / ağ zaman aşımı + GPS / Windows konum yok / izleme GPS→ağ geçişi / izin reddi) ve haritadan seçim denendi. Gerçek cihaz konumuyla denenmedi.

### OSINT araçları (yeni “🔎 OSINT araçları” ve “📁 Vaka dosyası” kartları)
1. **GPS karıştırma göstergesi:** ADS-B NACp<8 / NIC<7 / “GPS kaybı” bildiren uçakların hücre oranı (son 30 dk, 0,25–1° ızgara; <3 uçaklı hücre gösterilmez).
2. **Acil durum kodları** 7500/7600/7700 ve `emergency` alanı anında listelenir; **askerî işaretli uçaklar** (adsb.lol `/v2/mil`, merkezin 300 nm çevresi).
3. **Türkiye depremleri: AFAD + Kandilli** (`/api/eq-tr`). AFAD saatleri UTC (Kandilli ile aynı deprem karşılaştırılarak doğrulandı), Kandilli Windows-1254 ve TSİ çözülür; büyüklük önceliği Mw>ML>MD. AI deprem soruları artık önce AFAD'a gider.
4. **NASA FIRMS aktif yangın** (`/api/firms`): MAP_KEY genel DPAPI anahtar deposunda (`/api/keys`); VIIRS S-NPP/NOAA-20/NOAA-21/MODIS, 1–5 gün.
5. **Esri Wayback:** 198 tarihli sürüm, tek gösterim veya kaydırıcılı yan yana karşılaştırma; noktadaki **gerçek çekim tarihi, sağlayıcı, çözünürlük** (Esri metadata).
6. **Güneş/gölge:** güneş azimutu/yüksekliği, gölge yönü ve boyu; fotoğrafta ölçülen gölge yönü (+isteğe bağlı oran) ile uyumlu saatleri bulma.
7. **EXIF okuyucu:** JPEG GPS/tarih/kamera; dosya tarayıcıda okunur, istenirse kanıt olarak vakaya eklenir.
8. **Görüş alanı:** Mapterhorn DEM (z12) ile 720 ışınlı görüş hattı, dünya eğriliği + kırılma düzeltmesi; çıplak arazi.
9. **Ölçüm:** mesafe, alan (km²/ha), menzil halkaları; **koordinat dönüştürücü** ondalık/DMS (K/G/D/B ve N/S/E/W)/UTM/MGRS.
10. **Görüntüleme uydusu geçişi:** Sentinel-1/2, Landsat 8/9 için CelesTrak TLE + SGP4; şerit içi geçiş, gündüz/gece.
11. **GDELT 2.0 olay haritası** (GEO API kapalı olduğundan 15 dakikalık olay dosyaları; CAMEO kategorileri Türkçe, konum hassasiyeti uyarısı).
12. **GDACS afet uyarıları** (ReliefWeb kayıtsız uygulamayı 406 ile engellediği için yerine).
13. **ACLED CSV içe aktarma** (hesapla indirilen dışa aktarım; otomatik bağlantı yok, lisans uyarısı).
14. **OSM son değişiklikler:** yakın alanda yeni/değişen bina, yol, arazi kullanımı, tesis (Overpass `newer`; kullanıcı adları gösterilmez).
15. **Vaka dosyası:** vakalar, not/yer/bağlantı/kanıt; her kayıtta zaman damgası ve SHA256; kanıt türü içerikten doğrulanır (JPEG/PNG/WebP/GIF/PDF/TXT ≤12 MB), sandbox ile sunulur; Wayback Machine kontrol ve **onaylı** arşivletme; GeoJSON/KML dışa–içe aktarma; Türkçe HTML rapor; açılır pencerelerden “📁 Vakaya ekle”.
16. **Kule/nokta çevresi nüfus:** OSM kule açılır penceresinde ve araç kartında 1/3/5/10 km daire için WorldPop tahmini (bağlı abone/telefon sayısı DEĞİLDİR).

Güvenlik: Wayback metadata adresi yalnız `metadata.maptiles.arcgis.com`; arşive yalnız herkese açık http/https bağlantı (yerel/özel ağ reddedilir); kanıt dosyasında yol geçişi engeli.
- **Düzeltme — OSM harita karoları “403 Access blocked”:** v6.0-dev'de eklenen `Referrer-Policy: no-referrer` başlığı, tarayıcının OSM karo sunucusuna Referer göndermesini engelliyordu; OSM karo kullanım politikası Referer'sız istekleri engeller. Başlık `strict-origin-when-cross-origin` yapıldı (yalnız `http://127.0.0.1:port/` kökeni gider, yol/sorgu gitmez). Regresyon testi: `TestReferrerPolicyKeepsOSMTilesWorking`. Uygulama içi tarayıcıda karoların yeniden yüklendiği doğrulandı.
- Not: Tarayıcı engel görsellerini önbelleğe almış olabilir; düzeltilmiş sürümde hâlâ görülürse sayfada **Ctrl+F5** yap.

# v5.9 → v6.0-dev (14.11.2026)

## v6.0-dev ek: Overpass kalıcı önbellek ve sunucu ayarları
- **Kalıcı önbellek** (`overpass_store.go`): `%AppData%\OSINT-Atlas-TR\overpass-cache\`. Her kayıt alınma zamanı ve sunucuyla saklanır; uygulama yeniden açılınca kullanılır. Bozuk kayıt silinir; 150 MB / 4000 kayıt sınırı, 90 günden eski kayıtlar temizlenir.
- **Eski veri yalnız son çare:** süresi dolmuş kayıt yalnız TÜM sunucular başarısız olursa döner; arayüzde “ESKİ önbellek”, gerçek alınma tarihi ve hata türüyle gösterilir.
- **Sunucu ayarları** (`/api/overpass-settings`, “⚙ OSM sorgu sunucusu” kartı): en çok 5 kullanıcı sunucusu (önce bunlar denenir), genel sunucuları aç/kapat, güzergâh önbellek süresi 1–90 gün (varsayılan 7), “Sunucuları test et” (yanıt süresi + hata türü), “Önbelleği temizle”.
- **SSRF sınırı:** yalnız `https`; `http` yalnız 127.0.0.1/localhost (yerel Overpass kurulumu); kullanıcı adı/şifre, sorgu dizesi ve özel ağ (LAN) IP'leri reddedilir.
- **Güzergâh sorgusu:** “Başarısız parçaları yeniden dene” düğmesi (başarılı parçalar korunur); sonuçta yeni / önbellek / eski parça sayısı ve en eski verinin tarihi.
- `ATLAS_DATA_DIR` ortam değişkeni: taşınabilir/test veri klasörü. Tüm Go testleri kullanıcının gerçek `%AppData%` klasörüne dokunmaz (`TestMain`).
- Düzeltme: kayıt yokken `roads`/`fixedCameras` artık `null` yerine `[]`.

## Navigasyon
- **Yer arama** sunucuda sınıflandırılıyor: ✔ doğrulanmış merkez (OSM yer noktası / admin_centre), ≈ olası merkez (yerleşim sınırı), ⚠ merkez değil (il/ilçe geometrik ortası). İdari sonuçlar artık listeden düşmüyor. Yalnız idari alan dönerse OSM `admin_centre` üyesi Overpass ile aranıyor. “Yalnız Türkiye'de ara” seçeneği.
- Seçilen sonucun türü, uyarısı ve OSM bağlantısı listenin altında gösteriliyor.
- **Rota doğrulama:** her nokta için yol ağına eşleme mesafesi; >2 km ise “yanlış merkez/idari alan olabilir” uyarısı; geometri uçları seçilen noktalarla karşılaştırılıyor.
- **Ara durak** (1 adet arayüzde, API 3'e kadar), **rota tercihi** (süre/mesafe sıralaması), **favoriler** (yerel kayıtlı yerler).
- **Navigasyon motoru** (`web/navcore.js`): rota çizgisine izdüşüm, rota boyunca kalan km/süre, yaklaşan + ardından gelen manevra, OSRM manevra türlerinin tamamı için Türkçe metin, rota dışı tespiti için 3 ardışık ölçüm + doğruluk eşiği, ±250 m'den kaba konumda tespit bastırma, 30 sn yeniden hesaplama aralığı, internet yokken yeniden hesaplamama.
- **Konum:** izin durumu, doğruluk sınıfı (GPS/iyi/kaba/çok kaba), ham konum ve “rotaya eşlenmiş konum” ayrı işaretler; konum geçmişi tutulmaz.
- **Bağlantı durumu** kartı ve başlık göstergesi (yerel sunucu / çevrimdışı).

## Güzergâh güvenliği (OSM)
- Rota Douglas–Peucker (12 m) ile sadeleştirilip ≤40 nokta / ≤12 km parçalara bölünüyor; ardışık noktalar ≤2,5 km (sunucu 3 km üstünü reddediyor) — yalnız gerçek yol geometrisi sorgulanıyor.
- Parça parça ilerleme, iptal düğmesi, parça başına hata türü (zaman aşımı / 429 / sunucu / bağlantı / geçersiz / iptal / istemci zaman aşımı), kapsanan km ve “veri alınamadı ≠ kayıt yok” uyarısı.
- Hız sınırı: `maxspeed`, ileri/geri, tür, `check_date`, son düzenleme tarihi; haritada levha işareti. Kayıt yoksa sınır uydurulmaz.
- Sabit kamera (EDS) ve `type=enforcement` + `enforcement=average_speed` ilişkilerinden ortalama hız koridoru; kayıtlı yön etiketi ile seyir yönü karşılaştırması (etiket anlamı belirsiz olabileceği için kesin iddia yok).

## Overpass istemcisi (`overpass.go`)
- 3 sunucu failover, 429/504/zaman aşımında üstel geri çekilme, süreç geneli en fazla 2 eşzamanlı sorgu + 1 sn aralık, sorgu bazlı önbellek, başarısızlıkta eski önbelleği “eski önbellek” etiketiyle döndürme, `remark` içindeki zaman aşımını yakalama, JSON hata gövdesi `{error, kind, tried}`.

## TomTom
- Örnek sayısı rota uzunluğuna göre 3–12; her kesitte km, OSRM yol adı, ölçülen/serbest hız, güven değeri, **alınma saati**, kapanış bildirimi.
- TomTom geometrisi yalnız rotaya ≤60 m ve örnek noktaya ≤1,5 km olan kısımlarıyla çiziliyor (abartılı segment yok).
- `/api/traffic` artık istemciden anahtar kabul etmiyor; 403/429 ayrı açıklanıyor; hata metni URL/anahtar içermiyor.

## Yapay zekâ
- `/api/ai-ask`: rota/mesafe → Nominatim + OSRM; deprem → USGS; yanıt kanıttan deterministik üretiliyor. Model (Ollama) yalnız JSON şemalı özet yazabiliyor; özetteki her sayı ve il adı kanıtta yoksa özet reddediliyor. Kaynak yoksa açıkça söyleniyor. Diğer sorular “KAYNAKSIZ” etiketiyle modele gidiyor.

## Güvenlik ve temizlik
- `security.go`: Host başlığı (DNS rebinding), yabancı Origin / `Sec-Fetch-Site: cross-site`, JSON olmayan POST reddi; `nosniff`, `no-referrer`.
- `http.Server` ile `ReadHeaderTimeout`; `ATLAS_NO_BROWSER=1` ile tarayıcı açmadan başlatma (test için).
- Kaldırıldı: `radarMeta`, `ooni`, `cables` (Go), `cableData` (JS), OONI/kablo kaynak metinleri.
