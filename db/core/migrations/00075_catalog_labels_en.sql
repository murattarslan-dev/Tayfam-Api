-- Katalog etiketlerinde İngilizce (issue #387; ADR-0050, ADR-0025 §2 ve
-- §8, ADR-0042 §5; Tayfam-App ADR-0035).
--
-- Uygulama tr + en çift dillidir. İstemci katalogdaki her `labels`
-- haritasından (dil → metin) etkin dili, yoksa `tr`'yi gösterir. Bu
-- migration kataloğun bütün etiketlerine `en` ekler ve bundan sonra `en`'i
-- zorunlu kılar:
--
--   catalog_interests            labels
--   catalog_event_types          labels; definition içindeki alan, bileşen,
--                                günlük alanı ve seçenek etiketleri
--                                (`labels`, `option_labels.<seçenek>`)
--   catalog_event_type_versions  aynısı, her sürüm satırında
--   catalog_badges               labels
--   catalog_study_tags           labels (düzey, ders, konu ve "Diğer")
--   catalog_score_presets        labels (00045/00070'ten beri `en` vardı;
--                                dokunulmaz)
--
-- Sürümleme (ADR-0050 §2): çeviri bir türün anlamını değiştirmez; yeni tür
-- sürümü açılmaz, güncel satır ve sürüm satırları yerinde güncellenir. Bu,
-- "sürüm satırı değişmez" kuralının (00030, 00067) bilinçli ve tek
-- istisnasıdır: yalnızca `en` anahtarı eklenir, `tr` ve tanımın geri kalanı
-- aynı kalır (testle sabit). Eski sürümle açılmış etkinlikler de İngilizce
-- adıyla görünür.
--
-- Çeviri sözlüğü Türkçe metinden İngilizceye eşlemedir. Aynı Türkçe metnin
-- bağlama göre farklı karşılığı olduğunda tür başına (ve ilgi alanları
-- için) üstüne yazılır: ilgi alanında "Spor" Sports, tırmanış stilinde
-- Sport; koşuda "Tür" Type, balık ve kuşta Species gibi. Sözlükte olmayan
-- bir metin (seed'den sonra panelden eklenmiş kayıt) Türkçe metniyle `en`
-- alır; panelden düzeltilir. Var olan `en` değişmez.
--
-- Doğrulama: `labels` sütunlarına `en` CHECK'i eklenir (ikinci savunma
-- hattı); tanım içindeki etiketleri Go'daki kapalı şema denetler
-- (definition.ParseStrict; panel kaydı ve önizlemesi).
--
-- Katalog bir kez değiştiği için catalog_meta.catalog_version bir artar;
-- istemciler ETag değiştiği için kataloğu yeniden çeker, catalog.changed
-- olayını catalog-publish işi yayınlar (ADR-0042 §5). Olayın yükünde ad
-- yoktur; identity'nin ilgi alanı kopyası yalnızca sürümü günceller.
-- Eşlenik identity migration'ı gerekmez (ADR-0042 §6).
--
-- Up idempotenttir: `en`'i olan etiket değişmez; yeniden çalıştırmak
-- yalnızca katalog sürümünü artırır. Yardımcı fonksiyonlar Up sonunda
-- kaldırılır.
--
-- Veri taşınmaz ve silinmez.
--
-- Geri alma planı: Down CHECK'leri kaldırır ve yazboz ön ayarları dışındaki
-- bütün katalog etiketlerinden `en`'i siler (ön ayarlar `en`'i bu
-- migration'dan önce de taşıyordu); catalog_version yine bir artar.
-- Uygulama kodu da birlikte geri alınmalıdır (yeni kod kayıtta `en` ister).

-- +goose Up

-- Çeviri sözlüğü: Türkçe metin → İngilizce. Sınav ve ders adları (LGS, YKS,
-- TYT, AYT, YDS) olduğu gibi kalır; "tayfa" çevrilmez.
-- +goose StatementBegin
CREATE FUNCTION catalog_en_dict() RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
  SELECT jsonb_object_agg(tr, en) FROM (VALUES
    ('10 etkinlik', '10 events'),
    ('10. sınıf', 'Grade 10'),
    ('100 etkinlik', '100 events'),
    ('11. sınıf', 'Grade 11'),
    ('12. sınıf', 'Grade 12'),
    ('50 etkinlik', '50 events'),
    ('9. sınıf', 'Grade 9'),
    ('Açık su', 'Open water'),
    ('Açılar', 'Angles'),
    ('Adet', 'Count'),
    ('Adventures', 'Adventures'),
    ('Ağırlık', 'Weight'),
    ('Ahşap', 'Woodwork'),
    ('Akran konu anlatımı', 'Peer teaching'),
    ('Almanca', 'German'),
    ('Analitik geometri', 'Analytic geometry'),
    ('Anlatım bozuklukları', 'Expression errors'),
    ('Antrenman', 'Training'),
    ('Araç buluşması', 'Car meet'),
    ('Arapça', 'Arabic'),
    ('Asit-baz dengesi', 'Acid-base equilibrium'),
    ('Asitler, bazlar ve tuzlar', 'Acids, bases and salts'),
    ('Atatürk dönemi dış politika', 'Foreign policy in Atatürk''s era'),
    ('Atatürk''ün ölümü ve sonrası', 'Atatürk''s death and after'),
    ('Atatürkçülük ve çağdaşlaşan Türkiye', 'Kemalism and modernizing Turkey'),
    ('Atışlar', 'Projectile motion'),
    ('Atom ve periyodik sistem', 'Atoms and the periodic table'),
    ('Atölye', 'Workshop'),
    ('Av günlüğü', 'Catch log'),
    ('Badminton', 'Badminton'),
    ('Bakım atölyesi', 'Maintenance workshop'),
    ('Balıkçılık', 'Fishing'),
    ('Barınak gönüllülüğü', 'Shelter volunteering'),
    ('Basınç', 'Pressure'),
    ('Basınç ve kaldırma kuvveti', 'Pressure and buoyancy'),
    ('Basit harmonik hareket', 'Simple harmonic motion'),
    ('Basit makineler', 'Simple machines'),
    ('Basketbol', 'Basketball'),
    ('Başlangıç', 'Beginner'),
    ('Batı edebiyatı akımları', 'Western literary movements'),
    ('Bilgi yarışması gecesi', 'Quiz night'),
    ('Bir kahraman doğuyor', 'A hero is born'),
    ('Bisiklet', 'Bike'),
    ('Bisiklet turu', 'Bike ride'),
    ('Bitki biyolojisi', 'Plant biology'),
    ('Biyoloji', 'Biology'),
    ('Blitz', 'Blitz'),
    ('Boşaltım', 'Excretion'),
    ('Bouldering', 'Bouldering'),
    ('Boy (cm)', 'Length (cm)'),
    ('Bölge', 'Area'),
    ('Bölme ve bölünebilme', 'Division and divisibility'),
    ('Bölüm paylaştırma', 'Chapter assignments'),
    ('Canlıların ortak özellikleri', 'Common traits of living things'),
    ('Cebirsel ifadeler ve özdeşlikler', 'Algebraic expressions and identities'),
    ('Chores', 'Chores'),
    ('Cisim', 'Object'),
    ('Cloze test', 'Cloze test'),
    ('Coğrafya', 'Geography'),
    ('Cumhuriyet dönemi', 'Republican era'),
    ('Cümle türleri', 'Sentence types'),
    ('Cümlede anlam', 'Sentence meaning'),
    ('Cümlenin öğeleri', 'Sentence elements'),
    ('Çalışma grubu / etüt', 'Study group'),
    ('Çalışma süresi', 'Study time'),
    ('Çarpanlar ve katlar', 'Factors and multiples'),
    ('Çarpanlara ayırma', 'Factoring'),
    ('Çember ve daire', 'Circles and discs'),
    ('Çembersel hareket', 'Circular motion'),
    ('Çevre ve gönüllülük', 'Environment and volunteering'),
    ('Çince', 'Chinese'),
    ('Çokgenler ve dörtgenler', 'Polygons and quadrilaterals'),
    ('Çöp toplama', 'Litter pick-up'),
    ('Çözülen soru', 'Questions solved'),
    ('Çözünürlük dengesi', 'Solubility equilibrium'),
    ('Dağ', 'Mountain'),
    ('Dal', 'Sport'),
    ('Dalga mekaniği', 'Wave mechanics'),
    ('Dalgalar', 'Waves'),
    ('Dalış', 'Diving'),
    ('Dalış kayıtları', 'Dive log'),
    ('Dalış noktası', 'Dive site'),
    ('Demokratikleşme çabaları', 'Democratization efforts'),
    ('Deneme sınavı', 'Mock exam'),
    ('Derece', 'Ranking'),
    ('Derinlik', 'Depth'),
    ('Ders ve konu', 'Subject and topic'),
    ('Dersler', 'Subjects'),
    ('Destek ve hareket', 'Support and movement'),
    ('Dialogue', 'Dialogue'),
    ('Diğer', 'Other'),
    ('Dil pratiği', 'Language exchange'),
    ('Diller', 'Languages'),
    ('Din Kültürü', 'Religious Culture'),
    ('Din Kültürü ve Ahlak Bilgisi', 'Religious Culture and Ethics'),
    ('Din ve hayat', 'Religion and life'),
    ('Disiplin', 'Discipline'),
    ('Divan edebiyatı', 'Divan literature'),
    ('Diziler', 'Sequences'),
    ('DNA ve genetik kod', 'DNA and the genetic code'),
    ('Doğa', 'Nature'),
    ('Doğa ve kimya', 'Nature and chemistry'),
    ('Doğa yürüyüşü', 'Hiking'),
    ('Doğrusal denklemler', 'Linear equations'),
    ('Dolaşım', 'Circulation'),
    ('Dönüşüm geometrisi', 'Transformation geometry'),
    ('Duyu organları', 'Sense organs'),
    ('EBOB-EKOK', 'GCD and LCM'),
    ('Edebî sanatlar', 'Literary devices'),
    ('Eğitim', 'Education'),
    ('Ekipman', 'Equipment'),
    ('Ekosistem ekolojisi', 'Ecosystem ecology'),
    ('Elektrik ve manyetizma', 'Electricity and magnetism'),
    ('Elektrik yükleri ve elektrik enerjisi', 'Electric charges and electrical energy'),
    ('Elektrokimya', 'Electrochemistry'),
    ('Elektrostatik', 'Electrostatics'),
    ('En güzel araç', 'Best car'),
    ('En iyi durak', 'Best stop'),
    ('En iyi kare', 'Best shot'),
    ('Endokrin sistem', 'Endocrine system'),
    ('Enerji', 'Energy'),
    ('Enerji dönüşümleri ve çevre bilimi', 'Energy conversions and environmental science'),
    ('Espor turnuvası', 'Esports tournament'),
    ('Eş dalıcılar', 'Dive buddies'),
    ('Eşitsizlikler', 'Inequalities'),
    ('Eşlik ve benzerlik', 'Congruence and similarity'),
    ('Felsefe', 'Philosophy'),
    ('Felsefe grubu (Mantık, Psikoloji, Sosyoloji)', 'Philosophy group (Logic, Psychology, Sociology)'),
    ('Fen Bilimleri', 'Science'),
    ('Festival', 'Festival'),
    ('Fidan', 'Saplings'),
    ('Fidan dikimi', 'Tree planting'),
    ('Fiilimsiler', 'Verbals'),
    ('Fizik', 'Physics'),
    ('Fizik bilimine giriş', 'Introduction to physics'),
    ('Flash', 'Flash'),
    ('Fonksiyonlar', 'Functions'),
    ('Fotoğraf yürüyüşü', 'Photo walk'),
    ('Fotosentez ve solunum', 'Photosynthesis and respiration'),
    ('Fransızca', 'French'),
    ('Friendship', 'Friendship'),
    ('Fuar / müze gezisi', 'Auto show / museum trip'),
    ('Futbol', 'Football'),
    ('Futbol / halısaha', 'Football / five-a-side'),
    ('Gastronomi turu', 'Food tour'),
    ('Gazlar', 'Gases'),
    ('Gece', 'Nights'),
    ('Geleneksel', 'Trad'),
    ('Genden proteine', 'From gene to protein'),
    ('Genel', 'General'),
    ('Geometri', 'Geometry'),
    ('Geometrik cisimler', 'Geometric solids'),
    ('Gereken seviye', 'Required level'),
    ('Getirilecek kitaplar', 'Books to bring'),
    ('Gezi ve kültür', 'Travel and culture'),
    ('Gol', 'Goals'),
    ('Gökyüzü gözlemi', 'Stargazing'),
    ('Görevler', 'Tasks'),
    ('Gösteri adı', 'Show name'),
    ('Gözlemler', 'Sightings'),
    ('Gözlenen cisimler', 'Observed objects'),
    ('Grammar', 'Grammar'),
    ('Günübirlik gezi', 'Day trip'),
    ('Hackathon', 'Hackathon'),
    ('Halk edebiyatı', 'Folk literature'),
    ('Hareket ve kuvvet', 'Motion and force'),
    ('Hareketler', 'Exercises'),
    ('Havuz', 'Pool'),
    ('Hayvanlar', 'Animals'),
    ('Hentbol', 'Handball'),
    ('Hücre', 'Cells'),
    ('Hücre bölünmeleri', 'Cell division'),
    ('Hz. Muhammed''in örnekliği', 'The Prophet Muhammad as an example'),
    ('In the kitchen', 'In the kitchen'),
    ('Isı ve sıcaklık', 'Heat and temperature'),
    ('İhtiyaç listesi', 'Needs list'),
    ('İkinci dereceden denklemler', 'Quadratic equations'),
    ('İleri', 'Advanced'),
    ('İlk etkinlik', 'First event'),
    ('İnanç ve maneviyat', 'Faith and spirituality'),
    ('İngilizce', 'English'),
    ('İntegral', 'Integrals'),
    ('İrtifa kazancı', 'Elevation gain'),
    ('İspanyolca', 'Spanish'),
    ('İş, güç, enerji', 'Work, power, energy'),
    ('İtalyanca', 'Italian'),
    ('İtme ve momentum', 'Impulse and momentum'),
    ('Japonca', 'Japanese'),
    ('Kader inancı', 'Belief in destiny'),
    ('Kadro (takım başı oyuncu)', 'Squad (players per team)'),
    ('Kalıtım', 'Heredity'),
    ('Kamp', 'Camping'),
    ('Kamp alanı', 'Campsite'),
    ('Kan bağışı', 'Blood drive'),
    ('Kano / kürek', 'Canoeing / rowing'),
    ('Kareköklü ifadeler', 'Square roots'),
    ('Karışık', 'Mixed'),
    ('Karışımlar', 'Mixtures'),
    ('Karmaşık sayılar', 'Complex numbers'),
    ('Katı cisimler', 'Solids'),
    ('Kaya tırmanışı', 'Rock climbing'),
    ('Kim ne getiriyor', 'Who brings what'),
    ('Kimya', 'Chemistry'),
    ('Kimya bilimi', 'The science of chemistry'),
    ('Kimya her yerde', 'Chemistry everywhere'),
    ('Kimyanın temel kanunları', 'Basic laws of chemistry'),
    ('Kimyasal denge', 'Chemical equilibrium'),
    ('Kimyasal türler arası etkileşimler', 'Interactions between chemical species'),
    ('Kitap', 'Book'),
    ('Kitap buluşması', 'Book club'),
    ('Kitap takası', 'Book swap'),
    ('Klasik', 'Classical'),
    ('Koli', 'Boxes'),
    ('Komünite ve popülasyon ekolojisi', 'Community and population ecology'),
    ('Konser / tiyatro çıkışı', 'Concert / theatre outing'),
    ('Konu', 'Topic'),
    ('Konu planı', 'Topic plan'),
    ('Konvoy', 'Convoy'),
    ('Korece', 'Korean'),
    ('Koro', 'Choir'),
    ('Koşu', 'Running'),
    ('Köpek yürüyüşü', 'Dog walk'),
    ('Kur''an-ı Kerim ve özellikleri', 'The Quran and its features'),
    ('Kuş gözlemi', 'Birdwatching'),
    ('Kuvvet ve hareket', 'Force and motion'),
    ('Kümeler', 'Sets'),
    ('Langırt', 'Foosball'),
    ('LGS (8. sınıf)', 'LGS (8th grade)'),
    ('Limit ve süreklilik', 'Limits and continuity'),
    ('Lise (okul dersleri)', 'High school (school subjects)'),
    ('Liste', 'List'),
    ('Logaritma', 'Logarithms'),
    ('Madde ve endüstri', 'Matter and industry'),
    ('Madde ve özellikleri', 'Matter and its properties'),
    ('Maddenin halleri', 'States of matter'),
    ('Malzeme listesi', 'Gear list'),
    ('Malzemeler', 'Ingredients'),
    ('Mama', 'Pet food'),
    ('Masa oyunu gecesi', 'Board game night'),
    ('Masa tenisi', 'Table tennis'),
    ('Masalar', 'Tables'),
    ('Matematik', 'Mathematics'),
    ('Mekân', 'Venue'),
    ('Mesafe', 'Distance'),
    ('Metin türleri', 'Text types'),
    ('Mevsimler ve iklim', 'Seasons and climate'),
    ('Millî bir destan', 'A national epic'),
    ('Millî edebiyat', 'National literature'),
    ('Millî uyanış', 'National awakening'),
    ('Mobil', 'Mobile'),
    ('Modern atom teorisi', 'Modern atomic theory'),
    ('Modern fizik', 'Modern physics'),
    ('Motosiklet turu', 'Motorcycle tour'),
    ('Mutfak atölyesi', 'Cooking class'),
    ('Mürettebat', 'Crew'),
    ('Müze / sergi', 'Museum / exhibition'),
    ('Müzik provası', 'Music rehearsal'),
    ('Natural forces', 'Natural forces'),
    ('Net', 'Net score'),
    ('Noktalama', 'Punctuation'),
    ('Not', 'Note'),
    ('Notlar', 'Notes'),
    ('Nöbet listesi', 'Watch rota'),
    ('Okuma maratonu', 'Reading marathon'),
    ('Okunan bölüm', 'Chapter read'),
    ('Okunanlar', 'Reading log'),
    ('Olasılık', 'Probability'),
    ('On the phone', 'On the phone'),
    ('Onsight', 'Onsight'),
    ('Optik', 'Optics'),
    ('Oran-orantı', 'Ratio and proportion'),
    ('Organik kimya', 'Organic chemistry'),
    ('Orta', 'Intermediate'),
    ('Ortak okuma', 'Group reading'),
    ('Ortak yemek', 'Potluck'),
    ('Otomobil ve motor', 'Cars and motorcycles'),
    ('Oyun', 'Game'),
    ('Oyun (diğer)', 'Games (other)'),
    ('Oyun adı', 'Game name'),
    ('Öğrenme', 'Learning'),
    ('Ören yeri gezisi', 'Heritage site visit'),
    ('Örgü', 'Knitting'),
    ('Padel', 'Padel'),
    ('Parabol', 'Parabolas'),
    ('Paragraf', 'Paragraph'),
    ('Paragraph completion', 'Paragraph completion'),
    ('Parça ve malzeme', 'Parts and supplies'),
    ('Park koşusu', 'Parkrun'),
    ('PC', 'PC'),
    ('Permütasyon, kombinasyon, olasılık', 'Permutations, combinations, probability'),
    ('Planlanan irtifa', 'Planned elevation'),
    ('Planlanan mesafe', 'Planned distance'),
    ('Platform', 'Platform'),
    ('PlayStation', 'PlayStation'),
    ('Polinomlar', 'Polynomials'),
    ('Poşet', 'Bags'),
    ('Problemler', 'Word problems'),
    ('Proje oylaması', 'Project vote'),
    ('Raket sporları', 'Racket sports'),
    ('Rapid', 'Rapid'),
    ('Rasyonel sayılar', 'Rational numbers'),
    ('Reading', 'Reading'),
    ('Redpoint', 'Redpoint'),
    ('Repertuvar', 'Repertoire'),
    ('Resim', 'Painting'),
    ('Rota adı', 'Route name'),
    ('Rusça', 'Russian'),
    ('Saha adı', 'Venue name'),
    ('Sanat ve el işi', 'Arts and crafts'),
    ('Satranç', 'Chess'),
    ('Sayfa', 'Pages'),
    ('Sayı basamakları', 'Digits and place value'),
    ('Science', 'Science'),
    ('Sentence completion', 'Sentence completion'),
    ('Seramik', 'Ceramics'),
    ('Servet-i Fünun', 'Servet-i Fünun'),
    ('Ses bilgisi', 'Phonetics'),
    ('Seviye', 'Level'),
    ('Sınav / ders', 'Exam / subject'),
    ('Sınıflandırma', 'Classification'),
    ('Sıradaki kitap', 'Next book'),
    ('Sıvı çözeltiler', 'Liquid solutions'),
    ('Sindirim', 'Digestion'),
    ('Sinir sistemi', 'Nervous system'),
    ('Sohbet / ders halkası', 'Study circle'),
    ('Sokak hayvanı besleme', 'Stray animal feeding'),
    ('Solunum', 'Respiration'),
    ('Soru çözüm oturumu', 'Problem-solving session'),
    ('Söyleşi / seminer', 'Talk / seminar'),
    ('Söz sanatları', 'Figures of speech'),
    ('Sözcük türleri', 'Parts of speech'),
    ('Sözcükte anlam', 'Word meaning'),
    ('Spor', 'Sport'),
    ('Spor (diğer)', 'Sports (other)'),
    ('Squash', 'Squash'),
    ('Stil', 'Style'),
    ('Su', 'Water'),
    ('Su var', 'Water available'),
    ('Süre', 'Duration'),
    ('Switch', 'Switch'),
    ('Şampiyon', 'Champion'),
    ('Şehir', 'City'),
    ('Şehir turu', 'City tour'),
    ('Şiir bilgisi', 'Poetry'),
    ('T.C. İnkılap Tarihi ve Atatürkçülük', 'History of the Turkish Revolution and Kemalism'),
    ('Takı', 'Jewellery'),
    ('Takım sporu', 'Team sports'),
    ('Tanzimat', 'Tanzimat'),
    ('Tarih', 'History'),
    ('Teen life', 'Teen life'),
    ('Temel bileşenler', 'Basic components'),
    ('Temel kavramlar', 'Basic concepts'),
    ('Tempo', 'Time control'),
    ('Tenis', 'Tennis'),
    ('Tepkime hızları', 'Reaction rates'),
    ('Tepkimelerde enerji', 'Energy in reactions'),
    ('The Internet', 'The Internet'),
    ('Tırmanılan rotalar', 'Routes climbed'),
    ('Toplu ziyaret', 'Group visit'),
    ('Tork ve denge', 'Torque and equilibrium'),
    ('Tourism', 'Tourism'),
    ('Translation', 'Translation'),
    ('Trigonometri', 'Trigonometry'),
    ('Tuvalet var', 'Toilet available'),
    ('Tür', 'Species'),
    ('Türev', 'Derivatives'),
    ('Türk Dili ve Edebiyatı', 'Turkish Language and Literature'),
    ('Türkçe', 'Turkish'),
    ('Uzman', 'Expert'),
    ('Üçgenler', 'Triangles'),
    ('Ünite', 'Units'),
    ('Üreme ve gelişme', 'Reproduction and development'),
    ('Üslü ifadeler', 'Exponents'),
    ('Üslü ve köklü sayılar', 'Exponents and roots'),
    ('Vektörler', 'Vectors'),
    ('Veri analizi', 'Data analysis'),
    ('Veri ve istatistik', 'Data and statistics'),
    ('Video oyunu', 'Video games'),
    ('Vocabulary', 'Vocabulary'),
    ('Voleybol', 'Volleyball'),
    ('Xbox', 'Xbox'),
    ('Yardım toplama', 'Aid drive'),
    ('Yarış', 'Race'),
    ('Yazar', 'Author'),
    ('Yazı atölyesi', 'Writing workshop'),
    ('Yazım kuralları', 'Spelling rules'),
    ('YDS / İngilizce', 'YDS / English'),
    ('Yelken', 'Sailing'),
    ('Yemek', 'Food'),
    ('Yer', 'Location'),
    ('YKS — AYT', 'YKS — AYT'),
    ('YKS — TYT', 'YKS — TYT'),
    ('Yoga', 'Yoga'),
    ('Yol', 'Road'),
    ('Yüzme', 'Swimming'),
    ('Zekât ve sadaka', 'Zakat and charity'),
    ('Zirve adı', 'Summit name'),
    ('Zirve irtifası', 'Summit elevation'),
    ('Zirve kaydı', 'Summit log'),
    ('Zirve tırmanışı', 'Summit climb'),
    ('Ziyaret', 'Visit'),
    ('Zorluk', 'Difficulty')
  ) AS d (tr, en)
$$;
-- +goose StatementEnd

-- Aynı Türkçe metnin bağlama göre farklı karşılığı: ilgi alanları ve tür
-- anahtarı başına sözlüğün üstüne yazılır.
-- +goose StatementBegin
CREATE FUNCTION catalog_en_overrides() RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
  SELECT '{
    "interests":    {"Spor": "Sports", "Kitap": "Books", "Oyun": "Games"},
    "running":      {"Tür": "Type", "Süre": "Time"},
    "climbing":     {"Derece": "Grade"},
    "art_workshop": {"Dal": "Craft", "Malzeme listesi": "Materials list"}
  }'::jsonb
$$;
-- +goose StatementEnd

-- Tek bir etiket haritası: `en` yoksa sözlükten, sözlükte yoksa Türkçe
-- metinden eklenir.
-- +goose StatementBegin
CREATE FUNCTION catalog_label_en(l jsonb, dict jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
  IF NOT COALESCE(jsonb_typeof(l) = 'object' AND jsonb_typeof(l -> 'tr') = 'string', false) THEN
    RETURN l;
  ELSIF l ? 'en' THEN
    RETURN l;
  END IF;
  RETURN l || jsonb_build_object('en', COALESCE(dict ->> (l ->> 'tr'), l ->> 'tr'));
END
$$;
-- +goose StatementEnd

-- Tür tanımı: her `labels` ve `option_labels.<seçenek>` haritası, iç içe
-- (bileşen parametresindeki günlük alanları dahil).
-- +goose StatementBegin
CREATE FUNCTION catalog_definition_en(j jsonb, dict jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
  IF jsonb_typeof(j) = 'array' THEN
    RETURN (SELECT COALESCE(jsonb_agg(catalog_definition_en(v, dict) ORDER BY i), '[]'::jsonb)
            FROM jsonb_array_elements(j) WITH ORDINALITY AS a (v, i));
  ELSIF jsonb_typeof(j) = 'object' THEN
    RETURN (SELECT COALESCE(jsonb_object_agg(k, CASE
               WHEN k = 'labels' THEN catalog_label_en(v, dict)
               WHEN k = 'option_labels' AND jsonb_typeof(v) = 'object' THEN
                 (SELECT COALESCE(jsonb_object_agg(o, catalog_label_en(ol, dict)), '{}'::jsonb) FROM jsonb_each(v) AS x (o, ol))
               ELSE catalog_definition_en(v, dict) END), '{}'::jsonb)
            FROM jsonb_each(j) AS e (k, v));
  END IF;
  RETURN j;
END
$$;
-- +goose StatementEnd

UPDATE catalog_interests
SET labels = catalog_label_en(labels, catalog_en_dict() || (catalog_en_overrides() -> 'interests'))
WHERE NOT labels ? 'en';

UPDATE catalog_event_types
SET labels = catalog_label_en(labels, catalog_en_dict() || COALESCE(catalog_en_overrides() -> key, '{}'::jsonb)),
    definition = catalog_definition_en(definition, catalog_en_dict() || COALESCE(catalog_en_overrides() -> key, '{}'::jsonb));

UPDATE catalog_event_type_versions
SET labels = catalog_label_en(labels, catalog_en_dict() || COALESCE(catalog_en_overrides() -> type_key, '{}'::jsonb)),
    definition = catalog_definition_en(definition, catalog_en_dict() || COALESCE(catalog_en_overrides() -> type_key, '{}'::jsonb));

UPDATE catalog_badges SET labels = catalog_label_en(labels, catalog_en_dict()) WHERE NOT labels ? 'en';
UPDATE catalog_study_tags SET labels = catalog_label_en(labels, catalog_en_dict()) WHERE NOT labels ? 'en';
UPDATE catalog_score_presets SET labels = catalog_label_en(labels, catalog_en_dict()) WHERE NOT labels ? 'en';

-- `en` artık zorunlu (Go'daki denetimin ikinci savunma hattı). Önce
-- kaldırılır: Up yeniden çalışabilir.
ALTER TABLE catalog_interests DROP CONSTRAINT IF EXISTS catalog_interests_labels_en, ADD CONSTRAINT catalog_interests_labels_en CHECK (
  COALESCE(jsonb_typeof(labels -> 'en') = 'string' AND labels ->> 'en' <> '', false));
ALTER TABLE catalog_event_types DROP CONSTRAINT IF EXISTS catalog_event_types_labels_en, ADD CONSTRAINT catalog_event_types_labels_en CHECK (
  COALESCE(jsonb_typeof(labels -> 'en') = 'string' AND labels ->> 'en' <> '', false));
ALTER TABLE catalog_event_type_versions DROP CONSTRAINT IF EXISTS catalog_event_type_versions_labels_en, ADD CONSTRAINT catalog_event_type_versions_labels_en CHECK (
  COALESCE(jsonb_typeof(labels -> 'en') = 'string' AND labels ->> 'en' <> '', false));
ALTER TABLE catalog_badges DROP CONSTRAINT IF EXISTS catalog_badges_labels_en, ADD CONSTRAINT catalog_badges_labels_en CHECK (
  COALESCE(jsonb_typeof(labels -> 'en') = 'string' AND labels ->> 'en' <> '', false));
ALTER TABLE catalog_study_tags DROP CONSTRAINT IF EXISTS catalog_study_tags_labels_en, ADD CONSTRAINT catalog_study_tags_labels_en CHECK (
  COALESCE(jsonb_typeof(labels -> 'en') = 'string' AND labels ->> 'en' <> '', false));
ALTER TABLE catalog_score_presets DROP CONSTRAINT IF EXISTS catalog_score_presets_labels_en, ADD CONSTRAINT catalog_score_presets_labels_en CHECK (
  COALESCE(jsonb_typeof(labels -> 'en') = 'string' AND labels ->> 'en' <> '', false));

UPDATE catalog_meta SET catalog_version = catalog_version + 1;

DROP FUNCTION catalog_definition_en(jsonb, jsonb);
DROP FUNCTION catalog_label_en(jsonb, jsonb);
DROP FUNCTION catalog_en_overrides();
DROP FUNCTION catalog_en_dict();

-- +goose Down

ALTER TABLE catalog_score_presets DROP CONSTRAINT catalog_score_presets_labels_en;
ALTER TABLE catalog_study_tags DROP CONSTRAINT catalog_study_tags_labels_en;
ALTER TABLE catalog_badges DROP CONSTRAINT catalog_badges_labels_en;
ALTER TABLE catalog_event_type_versions DROP CONSTRAINT catalog_event_type_versions_labels_en;
ALTER TABLE catalog_event_types DROP CONSTRAINT catalog_event_types_labels_en;
ALTER TABLE catalog_interests DROP CONSTRAINT catalog_interests_labels_en;

-- +goose StatementBegin
CREATE FUNCTION catalog_definition_drop_en(j jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
  IF jsonb_typeof(j) = 'array' THEN
    RETURN (SELECT COALESCE(jsonb_agg(catalog_definition_drop_en(v) ORDER BY i), '[]'::jsonb)
            FROM jsonb_array_elements(j) WITH ORDINALITY AS a (v, i));
  ELSIF jsonb_typeof(j) = 'object' THEN
    RETURN (SELECT COALESCE(jsonb_object_agg(k, CASE
               WHEN k = 'labels' AND jsonb_typeof(v) = 'object' THEN v - 'en'
               WHEN k = 'option_labels' AND jsonb_typeof(v) = 'object' THEN
                 (SELECT COALESCE(jsonb_object_agg(o, CASE WHEN jsonb_typeof(ol) = 'object' THEN ol - 'en' ELSE ol END), '{}'::jsonb)
                  FROM jsonb_each(v) AS x (o, ol))
               ELSE catalog_definition_drop_en(v) END), '{}'::jsonb)
            FROM jsonb_each(j) AS e (k, v));
  END IF;
  RETURN j;
END
$$;
-- +goose StatementEnd

UPDATE catalog_interests SET labels = labels - 'en';
UPDATE catalog_event_types SET labels = labels - 'en', definition = catalog_definition_drop_en(definition);
UPDATE catalog_event_type_versions SET labels = labels - 'en', definition = catalog_definition_drop_en(definition);
UPDATE catalog_badges SET labels = labels - 'en';
UPDATE catalog_study_tags SET labels = labels - 'en';

UPDATE catalog_meta SET catalog_version = catalog_version + 1;

DROP FUNCTION catalog_definition_drop_en(jsonb);
