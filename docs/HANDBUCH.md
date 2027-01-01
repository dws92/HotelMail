# HotelMail – Handbuch

Ausführliche Beschreibung aller Funktionen, der Installation und der Sicherheit.
Kurzüberblick: [README](../README.md).

Schlanker, webbasierter E-Mail-Client (IMAP) für Hotellerie und Gastronomie –
mit einer Volltextsuche, die auch bei sehr großen Postfächern (13 GB +) in
Millisekunden antwortet.

**Stand: Phase 1 + Team-Funktionen.** KI-Antworten folgen (siehe [Fahrplan](#fahrplan)).

## Was es heute kann

- Klassische IMAP-Ordnerstruktur, 1:1 wie auf dem Server (auch Plesk-typisches `INBOX.Ordner`)
- Lesen, Antworten, Allen antworten, Weiterleiten, Verschieben, Löschen (Papierkorb), Markieren
- **Mail-Menü** (rechte Maustaste auf eine Mail in der Liste, auf dem Handy lange drücken): Antworten,
  Allen antworten, Weiterleiten (bei Entwürfen: Bearbeiten), als gelesen/ungelesen, Fähnchen, **Priorität**
  (Dringend/Hoch – erscheint dann unter „Wichtig“ –, Normal, Niedrig), **Zuweisen an** einen Mitarbeiter,
  als erledigt markieren, interne Notiz, Verschieben nach, Spam/Kein Spam, Regel erstellen, weitere Mails
  dieses Absenders suchen, Löschen. Die gerade geöffnete Mail bleibt dabei offen.
- **Ordner-Menü** (rechte Maustaste auf einen Ordner, auf dem Handy lange drücken): **Alle als gelesen
  markieren** (auch auf dem Mailserver), **Neuer Ordner**, **Neuer Unterordner**, **Umbenennen**, **Löschen**.
  Dasselbe unter Einstellungen → **Ordner**. Ordner werden direkt auf dem Mailserver angelegt und erscheinen
  damit auch in Outlook und auf dem Handy. Gelöscht werden nur leere Ordner ohne Unterordner; Posteingang und
  Systemordner (Gesendet, Entwürfe, Papierkorb, Spam) lassen sich weder umbenennen noch löschen. Ordner in
  Firmenpostfächern verwalten Administratoren, eigene Postfächer ihr Besitzer; „Alle als gelesen“ darf jeder.
- **Menü im Nachrichtenfeld** (rechte Maustaste beim Schreiben): mit markiertem Text **Fett**, **Kursiv**,
  **Unterstrichen**, Durchgestrichen, weitere Formatierung (hoch-/tiefgestellt, Schriftgröße, Farben, Listen),
  **Link setzen/bearbeiten/entfernen** und Formatierung entfernen; außerdem Ausschneiden, Kopieren, Einfügen als
  reiner Text, **Vorlage einfügen** (nach Kategorien) und **Signatur** wählen. Rechtsklick **auf die Signatur**
  (ohne Markierung) schlägt die anderen Signaturen vor (z. B. Rezeption statt Bankett) oder entfernt sie –
  der Text der Signatur bleibt dabei normal bearbeitbar; die gewählte Signatur
  wird beim Senden eingesetzt und bleibt im Entwurf erhalten, der Absender ändert sich dadurch nicht.
- Außerhalb dieser Menüs ist die rechte Maustaste abgeschaltet. Eingabefelder behalten das normale Menü des
  Browsers; **Umschalt + rechte Maustaste** öffnet es überall (z. B. für die Rechtschreibkorrektur).
- **Antwortadresse (Reply-To)**: Gibt eine Mail eine eigene Antwortadresse an (z. B. Anfragen über
  Buchungsportale oder Kontaktformulare der Webseite), geht „Antworten“ – wie in Outlook und Thunderbird –
  an diese Adresse. Die Anzeige zeigt sie als „Antwort an“, das Antwortfenster weist darauf hin und bietet
  „Stattdessen an den Absender“. Liegt die Antwortadresse bei einer anderen Domain als der Absender, ist der
  Hinweis gelb: Betrüger lassen Antworten so gern an eine eigene Adresse (z. B. bei Gmail) umleiten.
- **Mail-Archiv**: jede Mail wird vollständig (mit Anhängen) auf den HotelMail-Server geladen und dort
  unveränderbar aufbewahrt – auch wenn sie im Postfach gelöscht wird. Suche, Export als ZIP, Prüfung
  (siehe [Mail-Archiv und Papierkorb](#mail-archiv-und-papierkorb))
- **Formatierte Mails schreiben** (HTML-Editor wie in Outlook/Thunderbird): Absatzformat
  (Standard, Überschrift 1–3, Festbreite), Schriftart, Schriftgröße (pt), fett, kursiv, unterstrichen,
  durchgestrichen, hoch-/tiefgestellt, Schriftfarbe, Textmarker, links/zentriert/rechts/Blocksatz,
  Aufzählung, Nummerierung, Einzug, Zitat, Links (Strg+K), Bilder (Datei, Einfügen, Ziehen –
  große Fotos werden automatisch auf 1600 px verkleinert), Tabellen (Zeilen/Spalten einfügen und
  löschen, Tab springt zur nächsten Zelle), Trennlinie, Formatierung entfernen, Rückgängig/Wiederholen.
  Aus Word oder Webseiten eingefügter Text behält seine Formatierung, wird aber bereinigt.
  **Weiterleiten** übernimmt die Original-Mail mit ihrer Formatierung und eingebetteten Bildern
  (bereinigt wie beim Senden). Externe Bilder kommen nur mit, wenn sie in der Anzeige gerade geladen
  sind bzw. der Absender als sicher gilt – sonst würde schon das Weiterleiten Tracking-Pixel abrufen;
  1×1-Pixel werden immer entfernt. Gestaltung über `<style>`-Blöcke (z. B. bei Newslettern) geht dabei
  verloren, Inline-Formatierung und Tabellen bleiben. Anhänge der Original-Mail werden (noch) nicht
  mitgeschickt. Siehe „Formatierte Mails und Outlook“.
- Mehrere **Absender mit HTML-Signatur** und **Signatur-Editor** (fett, Schrift, Farbe, Links, Logo,
  Trennlinie, HTML-Quelltext). Platzhalter `{{name}}`, `{{position}}`, `{{telefon}}`, `{{email}}`
  und `{{profilbild}}` werden mit dem Profil des sendenden Mitarbeiters gefüllt („Mein Profil“). Bilder in der Signatur
  werden als echte Inline-Anhänge verschickt – so erscheinen sie auch in Outlook und Gmail.
- **HTML-Anzeige wie in Outlook**: externe Bilder blockiert, „Bilder laden“, „Absender immer
  vertrauen“ bzw. „@firma.de immer vertrauen“ (Liste **sicherer Absender**), Umschalten auf Nur-Text
- **Browser-Benachrichtigungen** bei neuen Mails (Einstellungen → Mein Profil → Benachrichtigungen,
  je Browser): Der Browser meldet neue, ungelesene Mails im Posteingang mit Absender und Betreff – auf
  Wunsch nur „Neue E-Mail in …“ (für Bildschirme, die Gäste sehen), ohne Ton und nur für ausgewählte
  Postfächer. Ein Klick öffnet die Mail. Gemeldet wird nur, solange HotelMail in einem Tab oder Fenster
  offen ist (auch im Hintergrund oder minimiert) und gerade nicht im Vordergrund steht. Mails mit Spam-
  oder Phishing-Verdacht und eigene Mails werden nicht gemeldet. Es wird nichts an Push-Dienste von
  Google, Apple oder Mozilla geschickt. **Voraussetzung:** Aufruf über `https://` (z. B. über den Nginx
  Proxy Manager) – bei `http://<IP>:Port` erlauben Browser keine Benachrichtigungen. Auf dem iPhone
  (ab iOS 16.4) HotelMail zuerst über „Teilen → Zum Home-Bildschirm“ hinzufügen und von dort öffnen.
- **Profilbilder**: Unter „Mein Profil“ lädt jeder Mitarbeiter ein Foto hoch (JPEG, PNG, GIF). HotelMail
  schneidet es quadratisch zu, verkleinert es auf 256×256 und speichert es neu als JPEG – ohne
  Metadaten wie Kamera- oder GPS-Angaben. Das Bild erscheint oben rechts; in einer Signatur setzt der
  Platzhalter `{{profilbild}}` (im Signatur-Editor unter „Platzhalter …“) es rund und 72 Pixel groß ein.
  Ohne Profilbild bleibt die Stelle leer.
- **Vorlagen** – **global** („Alle Mitarbeiter“) oder **persönlich** („Nur für mich“, Auswahl „Verfügbar
  für“). Persönliche Vorlagen sieht und verwendet nur der Ersteller, auch Administratoren nicht. Globale
  Vorlagen kann jeder Mitarbeiter anlegen; ändern/löschen nur der Ersteller und Administratoren. Bestehende
  Vorlagen aus älteren Versionen sind global. Nach Kategorien sortiert. Automatisch gefüllt: `{{gast}}`, `{{gast_vorname}}`, `{{gast_email}}`,
  `{{name}}`, `{{position}}`, `{{telefon}}`, `{{datum}}`, `{{betreff}}`. Alle anderen Platzhalter
  (z. B. `{{anreise}}`, `{{preis}}`) werden beim Einfügen in einem kleinen Formular abgefragt.
  „Als Vorlage speichern“ direkt aus dem Antwortfenster (übernimmt nur den eigenen Text, nicht das
  Zitat oder die weitergeleitete Mail). Vorlagen werden im selben **HTML-Editor** gestaltet wie Mails
  (Schrift, Farben, Listen, Tabellen, Bilder …); Platzhalter fügt man über „Platzhalter …“ in der
  Werkzeugleiste ein. Eingesetzte Werte werden als reiner Text eingefügt (kein HTML aus Eingaben).
- **Interne Team-Kommunikation** pro Mail („Interne Notizen“, nie für den Gast sichtbar):
  Chat mit `@name`-Erwähnung (mit Vorschlagsliste), **Zuständigkeit** setzen, **Erledigt**-Status,
  Ansicht **„Für mich“** (mir zugewiesen + Erwähnungen), Hinweise in der Liste (Zuständig, Anzahl Notizen),
  **Kollisionswarnung** „Max antwortet gerade auf diese Mail“. Notizen hängen an der Message-ID
  und bleiben beim Verschieben der Mail erhalten.
- **Priorität** pro Mail: Dringend, Hoch, Normal, Niedrig – für das ganze Team sichtbar, als Markierung
  in der Liste. Ansicht **„Wichtig“** (dringend + hoch, noch nicht erledigt), Suche mit `prio:dringend`.
  Hat der Absender die Mail selbst als wichtig gekennzeichnet (X-Priority/Importance), erscheint ein
  Hinweis mit „Priorität ‚Hoch‘ setzen“. Die Priorität hängt an der Message-ID und bleibt beim
  Verschieben erhalten.
- **Gesprächsverlauf** unter jeder Mail: alle Mails derselben Unterhaltung – auch wenn die früheren
  längst in „Archiv/2024“, „Gesendet“ oder einem anderen Postfach liegen – mit Ordner, Datum und
  Vorschau; ein Klick öffnet die jeweilige Mail. Die **internen Notizen** zu früheren Mails des
  Verlaufs werden bei den Notizen mit angezeigt („zu ‚Betreff‘ vom …“).
- **KI-Assistent** (optional, lokal mit Ollama oder bei einem Cloud-Anbieter wie OpenAI, Anthropic,
  Google, Mistral, xAI, Azure): ordnet neue Mails ein (Anfrage, Änderung, Storno, Geschäftspartner,
  Rechnung, Werbung …) und schreibt zu Anfragen einen **Antwortvorschlag** aus den **Hotel-Infos** und der
  eigenen **Webseite**. Der Vorschlag steht über der Mail; „Als Antwort übernehmen“ öffnet das
  Antwortfenster – gesendet wird nie automatisch. Siehe „KI-Assistent: Antwortvorschläge“.
- **Keine KI-Vorschläge für bestimmte Absender**: unter Einstellungen → KI-Assistent → „Keine
  KI-Vorschläge für diese Absender“ (eine Adresse oder Domain je Zeile; „@firma.de“ gilt für die ganze
  Domain samt Unterdomains). Jeder Mitarbeiter kann im KI-Feld einer Mail über „Für diesen Absender nie …“
  die Adresse oder die ganze Domain ergänzen und dort auch „Wieder erlauben“. Bei allgemeinen
  Mail-Anbietern (gmail.com, web.de …) lässt sich nur die einzelne Adresse sperren. Von Hand
  („Einmalig Vorschlag erstellen“) geht es weiterhin.
- **Sortieren** jeder Liste (oben über der Liste) nach **Eingangsdatum**, **Priorität** (mit Zwischen-
  überschriften Dringend/Hoch/Normal/Niedrig), **Absender** oder **Empfänger** – jeweils umkehrbar
  (neueste/älteste zuerst, A–Z/Z–A). Die Wahl wird pro Ordner gemerkt (z. B. „Gesendet“ nach Empfänger),
  die Suche hat eine eigene. Eingangsdatum = Zeitpunkt, zu dem die Mail beim Server ankam (nicht das
  vom Absender eingetragene Datum); weicht beides stark ab, zeigt die Mail zusätzlich „Eingang“.
  Auch bei 100.000 Mails in einem Ordner dauert eine Seite nur Millisekunden.
- **Regeln (Auto-Sortierer)** wie in Outlook: „Wenn Absender / Betreff / Empfänger enthält … dann verschieben
  nach Ordner X (und als gelesen markieren)“, bis zu 5 Bedingungen pro Regel. Direkt an einer Mail mit
  „Regel …“ anlegen (Absender ist vorausgefüllt, Vorschau zeigt, welche Mails passen) oder unter
  Einstellungen → Regeln. Greift beim Abruf auf neu eintreffende Mails im Posteingang; auf Wunsch sofort
  auch auf die vorhandenen. Erste passende Regel gewinnt, Reihenfolge änderbar, Trefferzähler, Protokoll.
- **Spam- und Phishing-Einschätzung** für jede Mail mit Begründung, z. B. „Der Name nennt Booking.com,
  die Mail kommt aber von booking-guest-verify.com“. Geprüft werden u. a. Absendername gegen Adresse,
  nachgemachte Domains (b00king.com, booking.com-verify.ru), Antwortadresse, SPF/DKIM/DMARC-Ergebnis
  des Mailservers, Urteil des Spamfilters (SpamAssassin/Plesk), Links, deren Text eine andere Adresse
  zeigt als ihr Ziel, gefährliche Anhänge und typische Formulierungen. Erkannt wird auch die
  **Beschwerde-Masche** gegen Hotels: ein angeblicher Gast meldet Diebstahl, Kakerlaken o. Ä., droht
  mit Polizei oder Anwalt und verlinkt ein „Video“ oder „Foto“ (oft auf Dateiablagen wie Google Drive,
  Dropbox, pages.dev) – oder behauptet einen Anhang, den es nicht gibt. Die Links werden schon beim
  Abruf geprüft, die Warnung steht also in der Liste, ohne dass man die Mail öffnen muss. In der Liste
  erscheint „Phishing?“, „Verdächtig“ oder „Spam?“. Bei starkem Verdacht wird die Mail als Text ohne anklickbare
  Links angezeigt, Bilder bleiben blockiert – auch bei „sicheren Absendern“.
- **Automatische Antworten** je Postfach für Urlaub, Feierabend oder Wochenende – nach Zeitraum (Datum
  und Uhrzeit) und/oder Wochentagen mit Uhrzeit. Newsletter, automatische Mails, Spam und Phishing werden
  nie beantwortet, jeder Absender nur einmal in einigen Tagen (siehe „Automatische Antworten“).
- **Sichere Absender: nie mehr Spam.** Wird ein Lieferant oder Stammgast fälschlich als Spam markiert:
  im Spam-Hinweis der Mail **„Kein Spam – Absender ist sicher …“** (oder Rechtsklick auf die Mail →
  „Absender als sicher markieren“) und „Nur diese Adresse“ oder „Ganze Domain“ wählen. Danach zeigen
  vorhandene und neue Mails dieses Absenders kein „Spam?“ mehr, Bilder werden geladen, und eine Mail im
  Spam-Ordner kommt zurück in den Posteingang. Die Liste steht unter Einstellungen → Sichere Absender.
  Ganze Freemail-Domains (Gmail, GMX, Web.de …) lassen sich nicht eintragen, nur einzelne Adressen.
  Die **Phishing-Warnung bleibt** auch bei sicheren Absendern aktiv, weil sich ein Absender fälschen
  lässt. Hinweis: Verschiebt der Spamfilter des Mailservers (z. B. Plesk) Mails selbst in den
  Spam-Ordner, muss der Absender zusätzlich dort auf die Positivliste (Plesk: E-Mail → Spamfilter →
  Positivliste).
- **Anmeldung über Authelia** (OpenID Connect) mit zweitem Faktor – für den sicheren Zugriff über das
  Internet. Einrichtung in den Einstellungen, Passwort-Anmeldung danach abschaltbar (siehe unten).
- **Bekannte Absender (Phishing-Schutz)** unter Einstellungen → Verwaltung: Zu den 24 eingebauten Marken
  (Booking.com, Expedia, PayPal, Sparkasse …) eigene Einträge hinzufügen – Channel-Manager, Hotelsoftware,
  Bank, Lieferanten – mit ihren echten Domains. Steht der Name im Absender, die Mail kommt aber von einer
  anderen Domain, wird gewarnt. Mit Probefeld zum Ausprobieren. Nur Administratoren können die Liste ändern.
- **Schnellaktionen beim Überfahren** einer Mail in der Liste: roter Knopf = in den Papierkorb,
  oranger Knopf = in den Spam-Ordner. Im Spam-Ordner holt der orange Knopf die Mail zurück in den
  Posteingang, im Papierkorb entfernt der rote die Mail aus dem Postfach (mit Rückfrage; im Mail-Archiv bleibt sie).
- **Wischen auf Handy und Tablet** (statt der Knöpfe): Mail in der Liste **nach links wischen = Papierkorb**
  (im Papierkorb: aus dem Postfach löschen), **nach rechts wischen = Spam** (im Spam-Ordner: zurück in den
  Posteingang). Erst ab etwa einem Drittel der Breite wird ausgelöst – das Symbol wird dann größer;
  kürzer gewischt springt die Mail zurück. Senkrechtes Scrollen löst nichts aus. Die nächste Mail
  öffnet sich dabei nicht von selbst und bleibt ungelesen.
- Gesendete Mails landen im Ordner „Gesendet“ – Outlook/Handy sehen alles weiterhin
- **Schnelle Suche** über alle Ordner: Betreff, Absender, Empfänger, Text, Anhangsnamen
- Mehrere Mitarbeiter-Logins, mehrere Postfächer
- **Einstellungsseite** („Einstellungen“ oben rechts) mit Reitern: Mein Profil + Passwort ändern, Vorlagen,
  sichere Absender – und für Administratoren: Absender & Signaturen, **Benutzer** (anlegen, Rolle,
  sperren, Passwort zurücksetzen; der letzte Admin kann nicht ausgesperrt werden), **Postfächer**
  (IMAP/SMTP einrichten mit Verbindungstest) und **System & Port** (Port und „nur dieser Rechner“ /
  „im Netzwerk“ ändern – wirkt sofort, ohne Neustart; Abruf-Intervall)
- **Farben & Darstellung** pro Mitarbeiter: Akzentfarbe (Vorschläge oder frei wählbar), hell/dunkel,
  Kopfzeile neutral oder in Akzentfarbe, Schriftgröße. Administratoren können einen Hausstandard
  für alle festlegen (gilt auch für die Anmeldeseite).
- **Eigener Name und eigenes Logo** (Einstellungen → Farben & Darstellung, nur Administratoren):
  ersetzt „HotelMail“ in der Kopfzeile, auf der Anmeldeseite und im Browser-Tab. Logo als PNG, JPG,
  WebP, GIF oder SVG bis 512 KB; wahlweise mit dem Namen daneben. Das Bildformat wird am Inhalt
  geprüft, SVG-Logos werden ohne Skripte ausgeliefert.
- **Interne Notizen** sind eingeklappt und öffnen sich nur, wenn es zur Mail Notizen gibt
  (oder ein Kollege eine neue schreibt).
- **Ersteinrichtung im Browser**: Beim allerersten Start zeigt das Konsolenfenster einen
  Einrichtungscode; damit legt man im Browser den ersten Administrator an. Ohne Code kann niemand
  aus dem Netzwerk einer frischen Installation zuvorkommen.
- **Automatische Abmeldung**: Die Firma legt unter System & Port fest, nach wie vielen Minuten ohne
  Aktivität abgemeldet wird. Jeder Mitarbeiter kann unter „Mein Profil“ eine kürzere Zeit wählen –
  eine längere nur, wenn der Administrator das erlaubt (Firma 15 Minuten: 2 Minuten geht, 60 nicht).
  Eine Minute vorher erscheint ein Hinweis mit „Angemeldet bleiben“. Gezählt wird nur echte Arbeit
  (Maus, Tastatur) – das automatische Aktualisieren der Oberfläche hält die Anmeldung nicht offen.
  Wird die Firmenzeit gesenkt, gilt sie sofort auch für alle, die vorher länger eingestellt hatten.
- **Firmensignatur** (Absender & Signaturen): eine zentrale Signatur für alle Mitarbeiter, mit den
  Platzhaltern aus deren Profil. Sie gilt für jeden Absender ohne eigene Signatur – auch in den eigenen
  Postfächern der Mitarbeiter – und kann für alle Absender erzwungen werden.
- **Freischaltung von Postfächern**: Neue Mitarbeiter – auch die von Authelia automatisch angelegten –
  sehen zunächst kein Firmenpostfach, bis ein Administrator sie freischaltet (unter Benutzer oder beim
  Postfach). Die Benutzerliste markiert sie mit „wartet auf Freischaltung“. Administratoren sehen alle
  Firmenpostfächer. Die Freigabe wird überall geprüft: Liste, Suche, Lesen, Anhänge, Senden, Regeln,
  Notizen, „Für mich“ und „Wichtig“.
- **Eigene Postfächer** („Meine Postfächer“): Jeder Mitarbeiter kann zusätzlich eigene Postfächer
  hinterlegen. Diese sieht nur er selbst – auch Administratoren nicht; interne Notizen und Zuweisungen
  gibt es dort nicht. Erlaubt sind nur verschlüsselte Verbindungen auf den üblichen Ports und keine
  Server im eigenen Netz (Schutz davor, dass HotelMail als Sprungbrett ins Hausnetz dient).
  Administratoren können das Anlegen eigener Postfächer abschalten.
- Tastenkürzel: `j`/`k` bzw. Pfeile = nächste/vorige, `r` = antworten, `/` = suchen, `Entf` = löschen (die Mail
  unter dem Mauszeiger in der Liste – ohne sie zu öffnen –, sonst die geöffnete). Löschen und
  Verschieben wirken sofort in der Liste, der Mailserver arbeitet im Hintergrund; schlägt es fehl,
  kommt die Mail mit einer Meldung zurück. Antwortet der Mailserver auffällig langsam (über 2 s),
  steht das im Protokoll („Mailserver antwortet langsam“).

## Warum es schnell und schlank ist

| | |
|---|---|
| Programm | **eine einzige Datei** (~13 MB), keine Laufzeitumgebung (kein PHP, kein Node, kein Java) |
| Datenbank | SQLite, eingebaut – kein separater Datenbankserver |
| Arbeitsspeicher | ca. 30–60 MB |
| Oberfläche | reines HTML/CSS/JavaScript, **keine externen Bibliotheken** |
| Suche | 150.000 Mails: typische Suche **2–75 ms** (gemessen, `make perf`) |

Für Ordner und Gelesen/Markiert bleibt der IMAP-Server die Quelle der Wahrheit. HotelMail legt
einen **Suchindex** an (Kopfdaten + Text, bei 13 GB Postfach erfahrungsgemäß 1–3 GB) und lädt
außerdem jede Mail vollständig ins **Mail-Archiv** – komprimiert, aber etwa so groß wie die
Postfächer selbst. Geöffnete Mails kommen danach direkt vom HotelMail-Server, nicht mehr vom Mailserver.

## Sicherheit

Go statt PHP: Go ist speichersicher, das Programm ist statisch gebaut und hat
nur wenige, gut gepflegte Abhängigkeiten (alle in `go.mod` mit Prüfsumme in `go.sum`).

- **Passwörter** der Mitarbeiter: Argon2id (aktuelle OWASP-Empfehlung)
- **Postfach-Passwörter** (IMAP/SMTP): AES-256-GCM verschlüsselt; der Schlüssel liegt
  *nicht* in der Datenbank, sondern in `master.key` (Rechte 0600)
- **Vorschautexte und interne Notizen** (auch deren Auszug in Benachrichtigungen): ebenfalls
  AES-256-GCM mit demselben Schlüssel. Ältere Datenbanken werden beim ersten Start einmalig im
  Hintergrund nachverschlüsselt; danach wird die Datei neu geschrieben, damit kein alter Klartext in
  freien Bereichen zurückbleibt. Gelöschte Einträge werden überschrieben (`secure_delete`).
  Kosten: etwa 3 µs pro Mail in der Liste – nicht spürbar.
  **Wichtig:** Ohne `master.key` sind Notizen und Vorschauen nicht mehr lesbar – den Schlüssel
  getrennt von der Datensicherung der Datenbank aufbewahren.
- **Nicht verschlüsselt** (sonst gäbe es keine schnelle Suche und Sortierung): Betreff, Absender,
  Empfänger, Datum, Anhangsnamen und der Suchindex. Dafür die Festplatte verschlüsseln
  (BitLocker/LUKS).
- **Mail-Archiv**: vollständige Mails mit Anhängen, je Mail eine Datei, komprimiert und mit
  AES-256-GCM verschlüsselt (eigener, aus `master.key` abgeleiteter Schlüssel). Die SHA-256-Prüfsumme
  der Mail ist in die Verschlüsselung eingebunden: vertauschte oder veränderte Dateien lassen sich
  nicht entschlüsseln.
- **Login-Bremse**: nach 8 Fehlversuchen pro Benutzer bzw. 20 pro Adresse 15 Minuten Sperre;
  gleiche Antwortzeit für existierende/nicht existierende Benutzer. Für Adressen **verdoppelt sich die
  Sperre** bei jeder weiteren innerhalb eines Tages (30 Min., 1 Std. … bis 24 Std.); für Benutzernamen
  bleibt es bei 15 Minuten, damit niemand einen Kollegen mit Absicht aussperren kann. Die Liste der
  Sperren ist im Speicher begrenzt, auch wenn Tausende Adressen durchprobiert werden.
- **Überlastschutz**: Passwortprüfungen (Argon2id, je ~19 MiB) laufen nur in begrenzter Zahl
  gleichzeitig, überlange Passwörter werden gar nicht erst berechnet – viele parallele
  Anmeldeversuche legen den Server nicht lahm.
- **Hinter einem Reverse-Proxy** (`HM_TRUST_PROXY=1`) gilt dessen Adressangabe (`X-Real-IP`,
  `X-Forwarded-For`, `X-Forwarded-Host`) nur, wenn die Verbindung selbst aus dem internen Netz kommt.
  Wer HotelMail direkt erreicht, kann sich also keine fremde Adresse geben und so die Sperre umgehen.
- **fail2ban/CrowdSec**: Jeder Fehlversuch steht im Server-Protokoll (Docker: `docker logs hotelmail`)
  in festem Format, z. B.
  `level=WARN msg="HotelMail: Anmeldung fehlgeschlagen" art=passwort ip=203.0.113.7 zugang=anna`
  und bei einer Sperre `msg="HotelMail: Anmeldung gesperrt" … dauer=15m0s`. Damit kann eine Firewall
  Angreifer schon vor HotelMail aussperren (Filter: `msg="HotelMail: Anmeldung fehlgeschlagen" .* ip=<HOST>`).
- **PIN im Hotelnetz** (optional): nur aus eingetragenen internen Netzen, PIN als Argon2id-Hash,
  5 Fehlversuche → 15 Minuten Sperre; mit PIN begonnene Sitzungen enden sofort, sobald eine Anfrage
  von außen kommt (siehe „Schneller im Hotelnetz“)
- **KI-Assistent**: Mit Ollama läuft das Sprachmodell auf dem eigenen Server; keine Mail geht an einen
  fremden Dienst. Ein Cloud-Anbieter lässt sich erst nutzen, wenn ein Administrator bestätigt, dass ein
  Auftragsverarbeitungsvertrag besteht; E-Mail-Adressen, Telefonnummern, IBAN und Kartennummern werden
  vorher geschwärzt (abschaltbar), die Absenderadresse wird nie übermittelt. API-Schlüssel werden
  verschlüsselt gespeichert und nie wieder angezeigt. Das Modell bekommt keine Werkzeuge und kann nichts senden, löschen oder abrufen – es
  liefert nur Text. Der Mailtext gilt als nicht vertrauenswürdig (Anweisungen darin werden ignoriert),
  Mails mit Spam-/Phishing-Verdacht werden nicht bearbeitet, ebenso Mails von Absendern auf der Liste
  „Keine KI-Vorschläge“ (siehe unten) – diese gehen auch nie an einen Cloud-Anbieter. Vorschläge werden mit AES-256-GCM
  verschlüsselt gespeichert. Die Webseite wird nur von der eingetragenen Adresse gelesen (keine
  Weiterleitung auf fremde Seiten)
- **Sitzungen**: zufälliges Token, in der DB nur als Hash; Cookie `__Host-`, `Secure`,
  `HttpOnly`, `SameSite=Strict`; Abmeldung nach 10 h Inaktivität (einstellbar)
- **CSRF-Schutz**: SameSite-Cookie + Pflicht-Header + Origin-Prüfung
- **HTML-Mails** (größtes Risiko eines Webmailers) – drei Schutzschichten:
  1. Bereinigung (bluemonday): Skripte, Event-Handler, Formulare, iframes werden entfernt
  2. Anzeige in `<iframe sandbox>` ohne Skriptrechte
  3. Eigene Content-Security-Policy: keine Skripte; **externe Bilder (Tracking-Pixel)
     blockiert**, bis man „Bilder laden“ klickt
- **Anhänge**: nur geprüfte PDFs, Bilder (PNG, JPEG, GIF, WebP) und Textdateien öffnen im Browser –
  ohne Skripte (Bilder und Text in einer abgeschotteten Ansicht); alles andere, auch HTML und SVG, nur als Download
- Strenge Sicherheits-Header (CSP, HSTS, X-Frame-Options, …), keine Inline-Skripte, keine
  Verzeichnislisten
- **Eingaben**: Datenbankabfragen nur mit Platzhaltern (keine SQL-Injection), Zeilenumbrüche in Betreff
  und Empfängern werden abgewiesen (keine Header-Injection), JSON-Anfragen mit Größenlimit und nur
  bekannten Feldern, Zeitlimits gegen langsame Verbindungen (Slowloris)
- **Eigene Postfächer** der Mitarbeiter dürfen keine Verbindungen ins interne Netz oder zum Server
  selbst aufbauen (kein Abtasten des Hausnetzes über HotelMail)
- **Protokoll** (`audit_log`): Anmeldungen, Fehlversuche, Senden, Löschen, Verschieben
- Unverschlüsselte IMAP/SMTP-Verbindungen sind standardmäßig verboten
- systemd-Härtung in `deploy/hotelmail.service` (kein Schreibzugriff außer Datenverzeichnis usw.)

Vor jedem Update empfohlen: `make vuln` (prüft alle Abhängigkeiten auf bekannte Lücken).

**Empfehlungen für den Betrieb im Internet**

1. Von außen nur über den Reverse-Proxy mit HTTPS erreichbar machen (Nginx Proxy Manager), den
   Port von HotelMail selbst (8080) **nicht** im Router freigeben.
2. Anmeldung von außen über **Authelia mit zweitem Faktor** und die Passwort-Anmeldung abschalten
   (Einstellungen → Anmeldung); für den Notfall gibt es `HM_PASSWORD_LOGIN=1`.
3. fail2ban oder CrowdSec auf die Protokollzeilen oben ansetzen.
4. Updates zeitnah einspielen.

## Ausprobieren (ohne echtes Postfach)

```bash
make demo
```

Dann <http://127.0.0.1:8080> öffnen, Anmeldung `demo` / `demo-passwort`
(Kollegen zum Ausprobieren der Team-Funktionen: `max` und `lena`, gleiches Passwort –
am besten in einem zweiten Browser bzw. privaten Fenster).
Die Demo bringt eigene Test-Mailserver mit Beispielmails mit; gesendete Mails
gehen nirgendwohin.

## Installation auf dem Server

Einfacher Einstieg für Windows und Docker/Synology: **[Schritt-für-Schritt-Anleitung](EINRICHTUNG.md)**.
Dieses Kapitel beschreibt zusätzlich Linux-Server, die Kommandozeile und Reverse-Proxys.

Voraussetzung zum Bauen: Go ≥ 1.26 (oder Docker).

```bash
make build                                   # erzeugt bin/hotelmail
sudo cp bin/hotelmail /usr/local/bin/
sudo useradd --system --home /var/lib/hotelmail --shell /usr/sbin/nologin hotelmail
sudo install -d -o hotelmail -g hotelmail -m 0700 /var/lib/hotelmail
```

Einrichten – **entweder im Browser**: `hotelmail` starten (ohne Befehl = `serve`, legt
Schlüssel und Datenbank beim ersten Start selbst an), den angezeigten Einrichtungscode im Browser
eingeben, Administrator anlegen, dann unter Einstellungen → Postfächer das Postfach eintragen.

**Oder auf der Kommandozeile** (als Benutzer `hotelmail`, Datenverzeichnis per `HM_DATA_DIR`):

```bash
export HM_DATA_DIR=/var/lib/hotelmail
hotelmail init                                # Schlüssel + Datenbank
hotelmail user add -name anna -display "Anna Muster" -admin
hotelmail account add -name "Hotel Seeblick" -email info@hotel.de \
    -imap-host mail.hotel.de -imap-user info@hotel.de \
    -smtp-host mail.hotel.de                  # fragt das Passwort ab und testet die Verbindung
hotelmail sync                                # Erstabgleich (bei 13 GB: einige Stunden, darf unterbrochen werden)
```

Dienst starten und per HTTPS bereitstellen:

```bash
sudo cp deploy/hotelmail.service /etc/systemd/system/
sudo systemctl enable --now hotelmail
```

HotelMail lauscht nur auf `127.0.0.1:8080`. Davor gehört ein Reverse-Proxy mit
HTTPS – Beispiel in `deploy/nginx.conf`. **Bei Plesk**: Subdomain anlegen
(z. B. `mail-intern.hotel.de`), Let's-Encrypt-Zertifikat aktivieren und unter
„Apache & nginx“ den `location /`-Block aus `deploy/nginx.conf` eintragen.

Danach unter Einstellungen → „Absender & Signaturen“ die Absender anlegen.

**Sicherung**: den ganzen Datenordner sichern (`hotelmail.db`, Ordner `archive/`) und
`master.key` – den Schlüssel **getrennt** davon aufbewahren. Das Mail-Archiv gibt es nur auf
diesem Server: Mails, die im Postfach gelöscht wurden, sind ohne Sicherung des Ordners `archive/`
verloren. Der Suchindex wird bei Verlust einfach neu aufgebaut. In der Datenbank stecken aber auch interne Notizen, Zuweisungen,
Vorlagen, Regeln und Einstellungen. Ohne `master.key` sind Postfach-Passwörter, interne Notizen
und Vorschautexte nicht mehr lesbar.

### Docker

Zu jedem Release gibt es ein fertiges Image (`ghcr.io/dws92/hotelmail`, für amd64 und arm64).
Es ist klein (distroless, ohne Shell) und läuft als unprivilegierter Benutzer. Nötig ist nur die
Datei `compose.yaml` aus dem Repository:

```bash
mkdir hotelmail && cd hotelmail
curl -fsSLO https://raw.githubusercontent.com/dws92/HotelMail/main/compose.yaml
docker compose up -d
docker compose logs hotelmail      # zeigt beim ersten Start den Einrichtungscode
```

Dann im Browser `http://<IP-des-Servers>:8080` öffnen: Die Seite „Verbinden“ richtet das Gerät einmal
für HTTPS ein (siehe „Zugriff von anderen Rechnern“), danach den Einrichtungscode eingeben und das
Administratorkonto anlegen.

- **Daten**: alles liegt im Volume `hotelmail-data` (Datenbank, `master.key`, Zertifikate). Sichern,
  z. B. `docker run --rm -v hotelmail-data:/data -v "$PWD":/b alpine tar czf /b/hotelmail-backup.tgz -C /data .`
- **Aktualisieren**: wie beim Windows-Programm über *Einstellungen → System & Port → Updates*
  (per Knopfdruck oder automatisch nachts) – der Container muss dafür nicht neu angelegt werden. Die
  neue Version liegt signaturgeprüft im Daten-Volume unter `updates/`. Ein neueres Image
  (`docker compose pull && docker compose up -d`) hat immer Vorrang. Nur über das Image aktualisieren:
  `HM_SELF_UPDATE=0` setzen.
- **Image-Tags**: `latest` (neuestes Release), `0.1` (neuester Patch dieser Reihe), `v0.1.8`
  (genau diese Version), `main` (Entwicklungsstand, von Hand gebaut).
- **Selbst bauen** statt herunterladen: Repository klonen, in `compose.yaml` die Zeile `build: .`
  einkommentieren und `docker compose up -d --build`.
- **Hinter einem Reverse-Proxy** (nginx, Traefik, Caddy): in `compose.yaml` `HM_TRUST_PROXY: "1"`
  setzen und den Port nur lokal freigeben (`"127.0.0.1:8080:8080"`); HTTPS macht dann der Proxy.
- **Ordner statt Volume** (`./data:/data`): der Ordner muss dem Benutzer 65532 gehören –
  `mkdir data && sudo chown 65532:65532 data`.
- Ohne Compose:
  `docker run -d --name hotelmail --restart unless-stopped -p 8080:8080 -v hotelmail-data:/data ghcr.io/dws92/hotelmail:latest`.

### Synology (Container Manager)

DSM 7.2 mit Container Manager, Gerät mit Intel/AMD- oder 64-Bit-ARM-Prozessor.
1. Datenordner anlegen: File Station → Ordner `docker` → `hotelmail` → `data`.
2. Rechte einmalig setzen (der Container läuft nicht als root): Systemsteuerung → Aufgabenplaner →
   Erstellen → Geplante Aufgabe → Benutzerdefiniertes Skript, Benutzer `root`, Skript
   `chown -R 65532:65532 /volume1/docker/hotelmail/data && chmod 700 /volume1/docker/hotelmail/data`
   → speichern, Aufgabe markieren → „Ausführen“ (danach kann sie gelöscht werden).
3. Container Manager → Projekt → Erstellen: Name `hotelmail`, Pfad `/docker/hotelmail`,
   „docker-compose.yml erstellen“ und eintragen:
   ```yaml
   services:
     hotelmail:
       image: ghcr.io/dws92/hotelmail:latest
       container_name: hotelmail
       restart: unless-stopped
       stop_grace_period: 15s
       ports:
         - "8080:8080"
       volumes:
         - ./data:/data
       environment:
         HM_SYNC_INTERVAL: 2m
         TZ: Europe/Berlin
   ```
   Eine Registrierung für `ghcr.io` ist nicht nötig. Ist Port 8080 belegt: `"8443:8080"`.
4. Container → hotelmail → Protokoll: dort steht der **Einrichtungscode**.
   Browser: `http://<IP-der-Synology>:8080` – führt zur Seite „Verbinden“ (Gerät einmal einrichten).
5. Sicherung: Hyper Backup für `docker/hotelmail` (enthält Datenbank, Mail-Archiv und `master.key` –
   den Schlüssel zusätzlich getrennt aufbewahren).

### Windows: als Dienst betreiben

Im Fenster läuft HotelMail nur, solange das Fenster offen ist und jemand angemeldet ist. Als
**Windows-Dienst** startet es mit dem Server – auch ohne Anmeldung – und nach einem Absturz neu
(nach 10 s, 30 s, 60 s).

**Einrichten**: *Einstellungen → System & Port → „Als Windows-Dienst einrichten“*. Am Bildschirm des
Servers erscheint die Windows-Abfrage (UAC) – mit „Ja“ bestätigen. HotelMail

- kopiert sich als `hotelmail-dienst.exe` neben den Datenordner (diese Kopie startet immer die
  neueste geprüfte Version aus `data\updates` – Updates funktionieren wie gewohnt),
- legt den Dienst „HotelMail“ mit dem eigenen Konto `NT SERVICE\HotelMail` an – ohne
  Administratorrechte, mit Schreibrecht nur auf den Datenordner,
- öffnet die Windows-Firewall für den Port, wenn HotelMail im Netzwerk erreichbar ist,
- beendet das Fenster und startet den Dienst. Die Seite lädt danach von selbst neu.

Die Ausgaben stehen dann in `data\hotelmail.log` (ab 10 MB wird die alte Datei zu
`hotelmail.log.1`). Ein zusätzlicher Doppelklick auf die exe startet keinen zweiten Server, sondern
meldet, dass HotelMail bereits läuft. Eine eventuell angelegte Aufgabe in der Aufgabenplanung bitte löschen.

Auf der Kommandozeile (als Administrator): `hotelmail.exe dienst installieren`, `hotelmail.exe dienst
status`, `hotelmail.exe dienst entfernen`.

### Mailliste

Was in Outlook, auf dem Handy oder von Kollegen geändert wird (gelesen, verschoben, gelöscht, neue
Mails), erscheint im Posteingang nach wenigen Sekunden auch in HotelMail – ohne „Abrufen“. Andere
Ordner folgen beim regelmäßigen Abgleich (Einstellungen → System & Port). Mails, die Outlook nur
„zum Löschen markiert“, blendet HotelMail aus.

Neue Mails haben einen Punkt vor dem Absender, einen farbigen Balken links und stehen fett. Bei
Sortierung nach Eingang ist die Liste in **Heute, Gestern, Diese Woche, Letzte Woche** und danach
nach Monaten gegliedert. Unter *Einstellungen → Farben & Darstellung* lässt sich der Abstand
(**Kompakt** – ohne Vorschauzeile –, **Normal**, **Geräumig**) wählen und **Absender-Kreise** mit
Initialen einschalten; jeder Absender behält dabei seine Farbe.

**Verschieben per Maus:** eine Mail aus der Liste auf einen Ordner links ziehen (der Ordner wird
umrandet). Auf den Papierkorb gezogen gilt das wie „Löschen“. Auf Handy und Tablet geht das über
„Verschieben nach …“ in der geöffneten Mail.

### Mail-Archiv und Papierkorb

HotelMail lädt **jede Mail vollständig** (mit allen Anhängen) auf den HotelMail-Server und bewahrt
sie dort dauerhaft auf. Neue Mails sofort beim Eintreffen, gesendete Mails beim Versenden, der
vorhandene Bestand nach dem ersten Einrichten nach und nach im Hintergrund (Fortschritt:
Einstellungen → Mail-Archiv). Entwürfe werden nicht archiviert.

**Löschen und Papierkorb**
- „Löschen“ verschiebt die Mail in den Papierkorb – wie bisher.
- „Löschen“ im Papierkorb entfernt die Mail aus dem Postfach. Vorher prüft HotelMail, dass sie
  vollständig im Archiv liegt; gelingt das nicht (z. B. Mailserver nicht erreichbar), wird **nicht**
  gelöscht.
- Auch was in Outlook, auf dem Handy oder vom Mailserver gelöscht wird, bleibt im Archiv – sofern
  HotelMail die Mail vorher gesehen hat (Posteingang: sofort; andere Ordner: beim nächsten Abgleich).

**Mail-Archiv ansehen** – links in der Ordnerliste unter „Mail-Archiv“:
- alle Mails des Postfachs, auch gelöschte („nur noch im Archiv“), mit derselben Suche wie sonst
  (`von:`, `betreff:`, `anhang:`, `nach:`, `vor:` …)
- Mail lesen (externe Bilder erst auf Klick, bei Phishing-Verdacht nur als Text), Anhänge öffnen
- **Original herunterladen (.eml)** – die unveränderte Mail, z. B. für Steuerberater oder Gericht
- **In den Posteingang zurücklegen** – holt eine gelöschte Mail zurück ins Postfach
- Mitarbeiter sehen das Archiv der Postfächer, für die sie freigeschaltet sind. Das Archiv eines
  eigenen Postfachs sieht nur sein Besitzer – auch die Verwaltung nicht.

**Unveränderbar**: Im Archiv lässt sich nichts ändern oder löschen – auch nicht von der Verwaltung.
Die Datenbank verweigert Änderungen; jeder Eintrag sichert zusätzlich den vorherigen (Prüfkette).
Wird ein Postfach in HotelMail gelöscht, bleibt sein Archiv erhalten. Herunterladen, Zurücklegen,
Export und Prüfung werden im Protokoll vermerkt.

**Verwaltung** (Einstellungen → Mail-Archiv):
- Fortschritt des Herunterladens je Postfach, Größe und Zeitraum des Archivs
- **Export** eines Firmenpostfachs für einen Zeitraum als ZIP: alle Mails als `.eml`, ein Verzeichnis
  (`verzeichnis.csv`, öffnet in Excel) und die Prüfsummen (`pruefsummen.sha256`) – z. B. für die
  Betriebsprüfung. Auch für Postfächer, die in HotelMail schon gelöscht sind.
- **Archiv prüfen**: entschlüsselt jede Datei, vergleicht die Prüfsumme und prüft die Prüfkette.
  Fehlende oder veränderte Einträge werden gemeldet.

**Rechtliches** (GoBD, Aufbewahrung nach HGB/AO): HotelMail sorgt technisch dafür, dass Mails
vollständig, unverändert, jederzeit auffindbar und exportierbar aufbewahrt werden. Für eine
ordnungsgemäße Archivierung gehören außerdem dazu: eine **regelmäßige Sicherung** des Datenordners
(samt `master.key`, getrennt aufbewahrt), eine kurze **Verfahrensdokumentation** (wer archiviert wie,
wo liegen die Sicherungen) und ggf. die Abstimmung mit dem Steuerberater. HotelMail ist kein
zertifiziertes Archivsystem. Mails, die gelöscht wurden, bevor HotelMail sie gesehen hat (z. B. vor
der Einrichtung), kann es nicht archivieren. Archivierte Mails werden nie automatisch gelöscht –
auch nicht nach Ablauf der Aufbewahrungsfrist (6 bzw. 8 Jahre); ein Löschen nach Fristablauf
(DSGVO) ist für eine spätere Version vorgesehen.

### Auf Handy und Tablet

HotelMail passt sich der Bildschirmbreite an; alle Funktionen der PC-Ansicht sind vorhanden.

- **Handy**: ☰ oben links öffnet Ordner, „Für mich“, „Wichtig“ und die Postfach-Auswahl. Oben rechts:
  Neue E-Mail (+), Abrufen, Einstellungen und das Benutzermenü. Eine angetippte Mail öffnet sich im
  Vollbild; „Zurück“ (oder die Zurück-Taste des Handys) führt zur Liste, die Pfeile oben rechts zur
  vorigen bzw. nächsten Mail. Die Knöpfe zum Löschen und für Spam erscheinen an der zuletzt
  geöffneten Mail in der Liste. Schreiben läuft im Vollbild; die Formatierungsleiste lässt sich
  seitlich wischen. Die Einstellungen zeigen erst die Übersicht, dann den gewählten Bereich.
- **Tablet** (und Handy quer): Ordner und Liste nebeneinander, die Mail öffnet sich darüber.

### Als App installieren (Handy, Tablet, PC)

HotelMail lässt sich wie eine App auf den Startbildschirm legen – mit eigenem Symbol (weißer
Brief auf Marineblau) und ohne Browserleiste. Als Name erscheint der Hausname aus *Einstellungen
→ Darstellung* (bei mehr als 12 Zeichen „HotelMail“).

- **Android (Chrome)**: HotelMail öffnen → Menü ⋮ → *App installieren* bzw. *Zum Startbildschirm hinzufügen*.
- **iPhone/iPad (Safari)**: HotelMail öffnen → Teilen-Symbol → *Zum Home-Bildschirm*.
- **PC (Chrome/Edge)**: Symbol „Installieren“ rechts in der Adressleiste.

Voraussetzung ist HTTPS mit einem Zertifikat, dem das Gerät vertraut: entweder ein eigenes
Zertifikat (z. B. für `mail.ihr-hotel.de`) oder das selbst erzeugte, das auf dem Gerät installiert
wurde (siehe oben). Mit einer bloß weggeklickten Zertifikatswarnung bietet Chrome nur eine
Verknüpfung statt einer richtigen App an; das Symbol erscheint trotzdem. Das Symbol selbst wird
mit `node scripts/icons/generate.js` aus `scripts/icons/*.svg` erzeugt.

### Antworten, Signatur und Anhänge

- **Absender:** Beim Antworten ist automatisch das Postfach eingestellt, in dem die Mail liegt
  (eine Mail an info@ wird als info@ beantwortet) – auch in „Für mich“, „Wichtig“ und der Suche. Gibt es
  dort keinen passenden Absender, gilt der Standard-Absender des Postfachs. Hat ein Postfach noch gar keinen
  Absender, legt HotelMail einen mit Name und Adresse des Postfachs an (änderbar unter „Absender & Signaturen“).
  Bei einer **neuen Mail** ist das Postfach vorgewählt, das gerade geöffnet ist. Unter **Von** stehen alle
  Absender, die man benutzen darf, nach Postfach gruppiert – so lässt sich z. B. aus dem Hotel-Postfach heraus
  als Restaurant schreiben. Gesendet wird dann über das gewählte Postfach, die Kopie landet in dessen
  „Gesendet“, und die Signatur wechselt mit.
- **Signatur im Text wie in Outlook:** Sie steht zwischen eigenem Text und Zitat bzw. weitergeleiteter
  Mail. Man kann sie direkt im Text ändern (nur für diese Mail; die Platzhalter wie `{{name}}` sind schon
  ausgefüllt) oder löschen; ein Entwurf behält die Änderung. Beim Wechsel des Absenders wechselt sie mit.
  Ist die Firmensignatur erzwungen, ist sie im Text gesperrt und wird auch dann angefügt, wenn man sie löscht.
- **Original daneben anzeigen:** Beim Antworten und Weiterleiten klappt „Original anzeigen ›“ die
  ursprüngliche Mail rechts neben dem Schreibfeld auf (mit Absender, Datum, Betreff und Anhängen) – so
  lässt sich vergleichen, ob alle Fragen beantwortet sind. Die Wahl bleibt für die nächste Antwort
  erhalten. Auf dem Handy erscheint das Original oberhalb des Schreibfelds.
- **CC und BCC** sind ausgeblendet – „CC/BCC“ neben dem Empfänger blendet sie ein („Allen antworten“
  zeigt sie automatisch). **Senden** bleibt unten immer sichtbar, auch bei langen Mails.
- **Anhänge:** „Anhängen“ oder Dateien auf das Fenster ziehen (Bilder, die man direkt in den Text zieht,
  landen im Text). Höchstens 20 Dateien und 25 MB je Mail. Beim **Weiterleiten** gehen die Anhänge der
  Originalmail automatisch mit; einzelne lassen sich mit × entfernen.
- **Anhang vergessen?** Steht im eigenen Text „anbei“, „im Anhang“, „beigefügt“, „attached“ o. Ä. und
  ist keine Datei angehängt, erscheint ein Hinweis – und beim Senden eine Rückfrage.
- **Empfangene Anhänge** öffnen sich mit einem Klick im Browser (neuer Tab): PDF, Bilder (PNG, JPEG,
  GIF, WebP) und Textdateien. Alles andere (Word, Excel, ZIP …) wird heruntergeladen. Aus Sicherheitsgründen
  zeigt HotelMail nur echte PDFs und Bilder an (der Inhalt wird geprüft, nicht nur die Endung); HTML-,
  SVG- und Skriptdateien werden nie im Browser geöffnet.
- Der **Gesprächsverlauf** unter einer Mail ist eingeklappt; einmal aufgeklappt, bleibt er es.

### Drucken

In der geöffneten Mail **„Drucken …“** (oder Rechtsklick auf eine Mail in der Liste → Drucken, oder
**Strg+P**) und wählen:

- **Nur diese Nachricht** – die Mail ohne den zitierten Verlauf darunter („Am … schrieb …“,
  „Von: … Gesendet: …“). Strg+P druckt immer diese Variante. Bei Weiterleitungen bleibt der
  weitergeleitete Inhalt stehen.
- **Ganzer Verlauf** – alle Mails des Gesprächs aus allen Ordnern (z. B. Anfrage im Posteingang,
  Angebot in „Gesendet“), neueste zuerst, jede mit Von, An, Datum und Anhängen. Zitate werden dabei
  weggelassen, damit nichts doppelt auf dem Papier steht; die älteste Mail kommt vollständig.

Die Druckansicht öffnet sich in einem neuen Tab, der Druckdialog erscheint von selbst (dort geht auch
„Als PDF speichern“). Oben stehen Name des Hauses, Datum und wer gedruckt hat. Interne Notizen werden
nicht mitgedruckt. Externe Bilder erscheinen nur, wenn sie in der Mail gerade geladen sind (bzw. beim
Verlauf von sicheren Absendern); bei Phishing-Verdacht wird nur der Text gedruckt.

### Automatische Antworten (Urlaub, Feierabend)

**Einstellungen → Automatische Antworten.** Je Postfach lassen sich beliebig viele automatische Antworten
anlegen; die Knöpfe **Urlaub**, **Feierabend (Mo–Fr 18–8 Uhr)** und **Wochenende** füllen Zeitplan und
Text schon vor.

- **Zeitraum:** „Ab“ und „Bis“ mit Datum und Uhrzeit, z. B. Betriebsurlaub vom 01.07. 0:00 bis 15.07. 0:00
  (= einschließlich 14.07.). Leer lassen heißt ab sofort bzw. ohne Ende.
- **Wochentage und Uhrzeit:** z. B. Mo–Fr von 18:00 bis 08:00. Über Nacht ist erlaubt – der Morgen gehört
  zum angehakten Vortag (Freitag 18:00 bis Samstag 08:00). Kein Tag angehakt = jeden Tag, keine Uhrzeit =
  ganzer Tag. Zeitraum und Wochenplan lassen sich kombinieren.
- **Text** im gleichen Editor wie beim Schreiben von Mails (fett, Farben, Listen, Links, Logo/Bild,
  Tabellen) mit Platzhaltern über die Auswahl „Platzhalter …“: `{{gast}}` (Name des Absenders),
  `{{betreff}}`, `{{von}}`, `{{bis}}`.
  Absender ist der Standard-Absender des Postfachs (Absender & Signaturen).
- **Jeder Absender bekommt die Antwort höchstens einmal in X Tagen** (Standard 4, beim Feierabend 1).
  Wer Zeitraum oder Text ändert, fängt die Zählung neu an.
- Über der Mailliste steht ein gelber Hinweis, solange eine automatische Antwort gilt – so sieht das ganze
  Team, dass gerade automatisch geantwortet wird. Ausschalten geht mit dem Haken in der Liste.

**Nie beantwortet** werden: Newsletter und Verteiler, automatische Mails (auch andere
Abwesenheitsnotizen – keine Endlosschleifen), Unzustellbarkeitsmeldungen, „noreply“-Adressen, eigene
Postfächer, Spam- und Phishing-Verdacht sowie Mails, in denen das Postfach nicht in An/CC steht. Höchstens
60 automatische Antworten je Stunde und Postfach. Jede verschickte Antwort liegt in „Gesendet“, im
Mail-Archiv und im Protokoll.

Verschickt wird, wenn HotelMail neue Mails abruft – der Dienst bzw. Container muss also laufen. Mails, die
älter als einen Tag sind (z. B. nach einem Ausfall), werden nicht mehr beantwortet. Firmenpostfächer richtet
ein Administrator ein, eigene Postfächer ihr Besitzer. Wichtig: nicht zusätzlich die Abwesenheitsnotiz in
Plesk/Outlook einschalten, sonst kommen zwei Antworten.

### Entwürfe (Mails vorbereiten)

- **„Entwurf speichern“** im Verfassen-Fenster legt die Mail im Ordner **„Entwürfe“** des Postfachs ab –
  auch ohne Empfänger. Alle mit Zugriff auf das Postfach sehen sie dort (auch in Outlook und auf dem Handy).
- **Automatisch:** Während man schreibt, speichert HotelMail alle 30 Sekunden. Schließt man das Fenster
  mit **Esc**, wird Geschriebenes ebenfalls als Entwurf gespeichert – es geht nichts verloren.
- **Weiterschreiben:** Im Ordner „Entwürfe“ die Mail öffnen und **„Bearbeiten“** wählen. Text, Empfänger,
  Signaturstelle und Anhänge sind wieder da; eine Antwort bleibt mit der ursprünglichen Mail verknüpft.
  Auch Entwürfe aus Outlook oder Thunderbird lassen sich so weiterbearbeiten.
- **Senden** entfernt den Entwurf aus „Entwürfe“. **„Verwerfen“** löscht einen gespeicherten Entwurf
  (nach Rückfrage).
- Datenschutz: Die vollständige Fassung (mit Anhängen) liegt verschlüsselt in HotelMail; Entwürfe werden
  nicht ins Mail-Archiv übernommen. Ist ein Entwurf im Postfach gelöscht worden (z. B. in Outlook),
  entfernt HotelMail die gespeicherte Fassung nach 30 Tagen.

### Formatierte Mails und Outlook

Der Editor beim Verfassen ist [Squire](https://github.com/neilj/Squire) (MIT-Lizenz, von Fastmail
für Webmail entwickelt); was eingefügt wird, bereinigt [DOMPurify](https://github.com/cure53/DOMPurify)
(Apache-2.0). Beide liegen im Programm (`internal/web/static/vendor/`), es wird nichts aus dem
Internet geladen.

Beim Senden bereinigt der Server das HTML noch einmal streng (nur Formatierungen, keine Skripte,
Formulare, Klassen oder fremden Stylesheets) und bereitet es für **Outlook** auf: Outlook unter
Windows stellt Mails mit der Word-Engine dar und ignoriert CSS-Klassen, `<style>`-Blöcke und
Bildgrößen per CSS. Deshalb bekommt jedes Element seine Gestaltung als Inline-Style (z. B. Abstände
von Listen, Zitaten, Überschriften), Bilder und Tabellen ihre Breite als HTML-Attribut, und Bilder
werden als echte Inline-Anhänge (`cid:`) verschickt statt als `data:`-URL. Die Schriftarten im Menü
sind auf jedem Windows-PC vorhanden; Größen werden in pt angegeben wie in Outlook. Jede Mail enthält
zusätzlich eine Textfassung (Listen mit Spiegelstrichen, Zitate mit „> “, Links in spitzen Klammern)
für Empfänger, die nur Text lesen.

Grenzen: höchstens 40 Bilder bzw. 20 MB Bilder pro Mail, je Bild höchstens 5 MB.

### Falsches Passwort: Pause beim Abruf

Lehnt der Mailserver die Anmeldung eines Postfachs ab (falsches oder geändertes Passwort, gesperrtes
Konto), versucht HotelMail es nicht mehr alle paar Minuten, sondern wartet 5, dann 15, dann 60 Minuten.
Nach dem vierten Fehlversuch ist der automatische Abruf dieses Postfachs pausiert – auch das Öffnen von
Mails meldet sich dann nicht mehr an. Hintergrund: Viele Mailanbieter sperren nach mehreren
Fehlanmeldungen die IP-Adresse (z. B. mit fail2ban), und damit alle Postfächer und Rechner dahinter.

Weiter geht es, sobald das Passwort in den Postfach-Einstellungen geändert wird (sofortiger neuer
Versuch) oder jemand auf **Abrufen** klickt (ein Versuch, frühestens eine Minute nach dem letzten).
Die Meldung oben in der Statuszeile nennt den nächsten Versuch. Netzwerkfehler wie Zeitüberschreitungen
lösen keine Pause aus.

### Einstellungen (Umgebungsvariablen)

Port und Abruf-Intervall lassen sich auch in der Oberfläche ändern (Einstellungen → System & Port); sie werden
in der Datenbank gespeichert. Ist die Umgebungsvariable gesetzt, hat sie Vorrang und das Feld ist
in der Oberfläche gesperrt (sinnvoll bei systemd/Docker).

**Port belegt?** Ist der Port beim Start belegt oder von Windows reserviert (Hyper-V, WSL und Docker
sperren oft ganze Bereiche um 8080), weicht HotelMail selbst aus: erst auf den Standard, dann auf
8090, 8765, 18080, 28080, 38080, zur Not auf einen beliebigen freien Port. Die tatsächliche Adresse
steht im Fenster. War noch kein Port eingestellt, wird der gefundene gespeichert. Nur ein über
`HM_LISTEN` fest vorgegebener Port wird nie gewechselt.

**Zugriff von anderen Rechnern**: „im Netzwerk erreichbar“ (`0.0.0.0`) öffnet den Port für alle
Rechner im LAN. Die Anmeldung funktioniert von dort nur über **HTTPS** – das Sitzungs-Cookie wird
aus Sicherheitsgründen nie über unverschlüsseltes `http://` verschickt. HotelMail bringt HTTPS
selbst mit (Einstellungen → System & Port → *Verschlüsselung (HTTPS)*):

- **Selbst erzeugtes Zertifikat** (Standard): HotelMail erzeugt beim ersten Start ein eigenes
  **Stammzertifikat** und stellt damit das Zertifikat für den Rechnernamen und seine IP-Adressen aus
  (`data/tls/`). Das Serverzertifikat erneuert sich selbst (Ablauf, neue IP-Adresse) – das
  Stammzertifikat bleibt, daher muss jedes Gerät nur **einmal** verbunden werden:
  1. Auf dem Gerät im Browser `http://<rechner-oder-ip>:<port>/verbinden` öffnen (wer nur die Adresse
     mit `http://` eintippt, landet automatisch dort). Den Link zeigt auch Einstellungen → System & Port.
  2. „Zertifikat herunterladen“ und der Anleitung für das Gerät folgen (Windows, Firefox, iPhone/iPad,
     Android, Mac – die passende ist schon aufgeklappt).
  3. „Weiter zu HotelMail“ – ab jetzt ohne Warnung.

  Zur Sicherheit zeigt die Seite einen **Prüfcode**; er muss mit dem in Einstellungen → System & Port
  übereinstimmen (sonst hat jemand im Netz die Seite verfälscht). Das Stammzertifikat ist
  **eingeschränkt**: Es gilt nur für den Rechnernamen, die Endungen `.local`, `.lan`, `.intern`,
  `.internal`, `.home.arpa`, `fritz.box` und private IP-Adressen (10.x, 172.16–31.x, 192.168.x,
  100.64.x, fc00::/7) – Zertifikate für fremde Webseiten lassen sich damit nicht ausstellen, selbst
  wenn der Schlüssel gestohlen würde. Öffentliche IP-Adressen kommen nicht ins Zertifikat (dafür ein
  eigenes Zertifikat oder einen Reverse-Proxy nutzen). Ruft ein Gerät HotelMail unter einer weiteren
  Adresse im eigenen Netz auf (z. B. die IP der NAS, wenn HotelMail in Docker läuft), wird sie
  automatisch ins Zertifikat aufgenommen.

  **Viele PCs auf einmal**: In Einstellungen → System & Port „Zertifikat herunterladen“ (das
  Stammzertifikat) und per Gruppenrichtlinie unter *Computerkonfiguration → Richtlinien →
  Windows-Einstellungen → Sicherheitseinstellungen → Richtlinien für öffentliche Schlüssel →
  Vertrauenswürdige Stammzertifizierungsstellen* verteilen. Firefox übernimmt es mit der
  Firefox-Richtlinie „Certificates → ImportEnterpriseRoots“.

  Nach dem Update von einer älteren Version erzeugt HotelMail einmalig das Stammzertifikat; Geräte,
  die das alte Zertifikat installiert hatten, müssen einmal über `/verbinden` neu verbunden werden.
- **Eigenes Zertifikat**, z. B. für `mail.ihr-hotel.de`: Zertifikat (mit Zwischenzertifikaten) und
  Schlüssel als PEM-Dateien hochladen. Gilt sofort, ohne Neustart.
- **Aus**: nur `http://` – für den Betrieb hinter nginx/Plesk/IIS, die HTTPS übernehmen. Mit
  `HM_TRUST_PROXY=1` ist das der Standard.

`https://` und `http://` laufen auf demselben Port. Wer von einem anderen Rechner `http://` eintippt,
wird auf `https://` umgeleitet; am HotelMail-Rechner selbst bleibt `http://127.0.0.1:…` ohne
Zertifikatswarnung möglich. Die Kollegen öffnen also z. B. `https://rezeption-pc:8080`.

**Windows-Firewall**: Windows Server (und Windows ohne Administratorrechte) fragt nicht von selbst
nach. Den **Port** freigeben – nicht das Programm, denn nach einem Update läuft HotelMail aus
`data\updates\…` und eine Programm-Regel griffe nicht mehr. In einer Eingabeaufforderung als
Administrator:

```
netsh advfirewall firewall add rule name="HotelMail" dir=in action=allow protocol=TCP localport=8090 profile=private,domain
```

Ist das Netzwerk in Windows als „Öffentlich“ eingestuft, gilt die Regel dort nicht: in PowerShell
mit `Get-NetConnectionProfile` prüfen und das Hausnetz mit
`Set-NetConnectionProfile -InterfaceAlias "Ethernet" -NetworkCategory Private` als privat einstufen.

| Variable | Standard | Bedeutung |
|---|---|---|
| `HM_DATA_DIR` | `./data` | Datenverzeichnis (DB + Schlüssel) |
| `HM_LISTEN` | `127.0.0.1:8080` | Adresse des Webservers (sperrt die Einstellung in der Oberfläche) |
| `HM_SYNC_INTERVAL` | `2m` | Abruf-Intervall (sperrt die Einstellung in der Oberfläche) |
| `HM_SELF_UPDATE` | – | `0` = Updates nur anzeigen, nie installieren (siehe [UPDATES.md](UPDATES.md)) |
| `HM_NO_LAUNCHER` | – | `1` = ohne Starter-Prozess (dann kein Neustart nach Updates) |
| `HM_UPDATE_REPO` | `dws92/HotelMail` | GitHub-Repository für Updates |
| `HM_SESSION_IDLE` | `10h` | Abmeldung nach Inaktivität, solange in den Einstellungen nichts festgelegt ist |
| `HM_TRUST_PROXY` | – | `1` = Client-IP vom Reverse-Proxy übernehmen |
| `HM_MASTER_KEY` | – | Schlüssel statt Datei (z. B. aus einem Secret-Store) |
| `HM_ALLOW_INSECURE_IMAP` | – | `1` = unverschlüsselte Verbindungen erlauben (nur localhost!) |
| `HM_TLS` | – | `self` oder `off`: HTTPS-Einstellung fest vorgeben (sperrt die Oberfläche) |
| `HM_TLS_CERT`, `HM_TLS_KEY` | – | eigenes Zertifikat und Schlüssel als PEM-Dateien (z. B. von certbot) |
| `HM_INSECURE_COOKIES` | – | `1` = Betrieb ohne HTTPS (nur lokale Tests!) |
| `HM_PASSWORD_LOGIN` | – | `1` = Notzugang: Anmeldung mit Passwort erlauben, auch wenn nur Authelia eingestellt ist |

### Sicher über das Internet: Anmeldung mit Authelia

Für den Zugriff von unterwegs gehört vor HotelMail eine zentrale Anmeldung mit zweitem Faktor.
HotelMail spricht dafür **OpenID Connect** und arbeitet mit [Authelia](https://www.authelia.com)
zusammen (ebenso mit Authentik oder Keycloak). Mitarbeiter klicken auf „Mit Authelia anmelden“,
geben dort Passwort und Code aus der App ein und landen angemeldet in HotelMail.

1. HotelMail wie oben hinter einen Reverse-Proxy mit HTTPS stellen, z. B. `https://mail.hotel.de`
   (`HM_TRUST_PROXY=1` setzen). Authelia läuft unter eigener Adresse, z. B. `https://auth.hotel.de`.
2. In HotelMail unter Einstellungen → „Anmeldung (PIN, Authelia)“ die beiden Adressen eintragen. Die Seite
   zeigt den fertigen Eintrag für Authelias `configuration.yml` an (Rücksprung-Adresse
   `https://mail.hotel.de/api/oidc/callback`, PKCE, `two_factor`).
3. Ein langes Secret ausdenken (z. B. `openssl rand -hex 32`), in Authelia als Hash
   (`authelia crypto hash generate pbkdf2 --password '…'`) und in HotelMail im Klartext eintragen.
   HotelMail speichert es verschlüsselt. „Verbindung testen“, einschalten, speichern.
4. Einmal selbst über Authelia anmelden. Danach „Anmeldung mit HotelMail-Passwort“ ausschalten –
   dann gibt es keinen Weg mehr an Authelia vorbei.

Zuordnung: Der Authelia-Benutzername muss dem HotelMail-Benutzernamen entsprechen; beim ersten Anmelden
wird das Konto fest verknüpft (über die unveränderliche Konto-ID, nicht über den Namen). Optional legt
HotelMail unbekannte Mitarbeiter selbst an, lässt nur eine bestimmte Authelia-Gruppe herein und übernimmt
Administratoren aus einer Gruppe. Fällt Authelia aus, startet man HotelMail mit `HM_PASSWORD_LOGIN=1`
und meldet sich mit dem Passwort an (Benutzer-Passwort notfalls mit `hotelmail user passwd` setzen).

Geprüft wird bei jeder Anmeldung: state (an den Browser gebunden, nur einmal gültig, 10 Minuten),
PKCE, Signatur, Aussteller, Empfänger, Ablaufzeit und nonce des ID-Tokens. Beim Abmelden in HotelMail
bleibt die Authelia-Sitzung bestehen – an gemeinsam genutzten Rechnern in Authelia eine kurze
`inactivity` (z. B. `5m`) einstellen.

### Schneller im Hotelnetz: Anmeldung mit PIN

Im eigenen Netz ist Authelia mit zweitem Faktor oft mehr Aufwand als nötig. Mit der PIN-Anmeldung
wählen Mitarbeiter an der Rezeption ihren Namen aus einer Liste und geben ihre PIN ein. Von außen
gibt es weder die Namensliste noch die PIN; dort gilt weiter Authelia bzw. das Passwort.

1. Einstellungen → „Anmeldung (PIN, Authelia)“: „Anmeldung mit PIN im Hotelnetz erlauben“ anhaken
   und die internen Netze eintragen, z. B. `192.168.1.0/24`. Erlaubt sind nur interne Adressen
   (192.168.x.x, 10.x.x.x, 172.16–31.x.x). **Das Gäste-WLAN darf nicht dazugehören.**
   Die Seite zeigt, welche Adresse HotelMail für den eigenen Rechner sieht. Zur Probe einmal vom
   Handy ohne WLAN aufrufen: dort darf keine Namensliste erscheinen.
2. PINs vergeben: neue Kollegen gleich beim Anlegen unter „Benutzer“ (Feld „PIN für das Hotelnetz“),
   bestehende unter „Benutzer → Bearbeiten“ oder jeder selbst unter „Mein Profil“. 6–12 Ziffern;
   einfache Folgen wie 123456, 111111 oder 121212 werden abgelehnt. Wer **nur mit PIN** (ohne Passwort)
   angelegt wird, steht sofort in der Namensliste, kann sich aber ausschließlich im Hotelnetz anmelden
   (in der Benutzerliste „nur Hotelnetz“). Ein Passwort kann er später unter „Mein Profil“ selbst
   festlegen, oder die Verwaltung setzt eines.
3. Optional: kürzere automatische Abmeldung nach PIN-Anmeldung (Vorschlag 15 Minuten) und ob auch
   Administratoren die PIN nutzen dürfen (standardmäßig nicht).

An gemeinsamen Rechnern meldet man sich über das Benutzermenü mit „Benutzer wechseln“ ab, danach
erscheint gleich wieder die Namensliste.

Hinter einem Reverse-Proxy (`HM_TRUST_PROXY=1`) übernimmt HotelMail die Absenderadresse aus
`X-Real-IP` – aber nur, wenn die Verbindung selbst von einer internen Adresse kommt (also vom Proxy).
Damit das stimmt, muss der Proxy die echte Adresse weitergeben (Nginx Proxy Manager tut das) und
darf der Router Anfragen aus dem Internet nicht auf eine interne Absenderadresse umschreiben – das
prüft der Handy-Test oben. Damit Rechner im Hotel HotelMail direkt (nicht über die öffentliche
Adresse) erreichen, im internen DNS die Adresse von HotelMail auf den Proxy zeigen lassen.

### KI-Assistent: Antwortvorschläge

Ein Sprachmodell liest neue Mails, ordnet sie ein und schreibt zu Anfragen einen Antwortentwurf – lokal
mit Ollama (keine Mail verlässt das Haus) oder bei einem Cloud-Anbieter (siehe unten). **Gesendet wird
nie automatisch** – der Vorschlag
steht über der Mail, „Als Antwort übernehmen“ öffnet das Antwortfenster mit dem Text, Anrede und Gruß
kommen wie immer aus der Signatur.

**So arbeitet er**

1. Neue Mails im Posteingang der Firmenpostfächer (eigene Postfächer der Mitarbeiter nur auf Knopfdruck)
   werden eingeordnet: Anfrage, Änderung, Storno, Geschäftspartner (Lieferanten, Verzeichnisse, Agenturen,
   Partner – keine Gäste), Buchungsbestätigung, Rechnung, Werbung, Bewerbung, Sonstiges.
2. Automatisch entsteht ein Vorschlag nur für die angehakten Arten („Automatisch einen Vorschlag schreiben
   für“, Standard: Anfrage, Änderung, Storno). Zu jeder anderen Mail gibt es den Knopf „Vorschlag erstellen“.
3. Quellen sind die **Hotel-Infos** (Einstellungen → Hotel-Infos) und die eingelesene **Webseite**. Was das
   Modell daraus nicht sicher weiß – vor allem **freie Zimmer und Preise für bestimmte Tage** – markiert es
   gelb mit **„[bitte prüfen: …]“**. Steht so eine Stelle beim Senden noch im Text, fragt HotelMail nach.
4. Mails mit Spam- oder Phishing-Verdacht werden übersprungen; bei starkem Phishing-Verdacht gibt es keinen
   Vorschlag.

Ein Vorschlag dauert auf einer Synology je nach Modell und Prozessor etwa 30 Sekunden bis wenige Minuten.
Es wird immer nur eine Mail gleichzeitig bearbeitet; von Hand angeforderte Vorschläge kommen zuerst.

**Hotel-Infos** sind die wichtigste Quelle: kurze, genaue Fakten wie „Babybett: 15 € pro Nacht, bitte bei
der Buchung angeben“, „Ladesäule: 2 Ladepunkte, 11 kW, 0,45 €/kWh“, „Frühstück: 7–10:30 Uhr, 18 € p. P.“.
Sie haben Vorrang vor der Webseite. Alle Mitarbeiter können sie lesen, ändern nur Administratoren.

**Ollama auf der Synology einrichten** (Container Manager → Projekt, z. B. Ordner `/volume1/docker/ollama`):

```yaml
services:
  ollama:
    image: ollama/ollama:latest
    container_name: ollama
    restart: unless-stopped
    stop_grace_period: 15s
    volumes:
      - ./data:/root/.ollama
    environment:
      - OLLAMA_KEEP_ALIVE=24h   # Modell bleibt im Speicher (schneller), braucht dauerhaft RAM
    networks:
      - default
      - hotelmail_default   # Netz des HotelMail-Projekts (Name in Container Manager → Netzwerk)
networks:
  hotelmail_default:
    external: true
```

Kein Port nach außen nötig – HotelMail spricht Ollama über das gemeinsame Docker-Netz an
(`http://ollama:11434`). Danach einmal das Modell laden (Container `ollama` → Terminal → `sh`):

```bash
ollama pull qwen2.5:3b
```

Modellwahl nach Arbeitsspeicher: **qwen2.5:3b** (etwa 3 GB RAM, gute deutsche Texte, Standard),
**qwen2.5:7b** (etwa 6 GB RAM, deutlich besser, aber langsamer), **qwen2.5:1.5b** für Geräte mit wenig
Speicher. Ohne Grafikkarte rechnet der Prozessor; das ist langsam, aber für Mails ausreichend.

**Ollama auf einem Windows-Server** (statt auf der Synology, oft deutlich schneller): `OllamaSetup.exe`
von ollama.com installieren, die App im Infobereich beenden und ihren Autostart entfernen. Als
Systemvariablen `OLLAMA_HOST=0.0.0.0:11434`, `OLLAMA_MODELS` (z. B. `D:\Ollama\models`),
`OLLAMA_KEEP_ALIVE=24h` und `OLLAMA_NUM_PARALLEL=1` setzen, dann `ollama pull qwen2.5:7b`. Läuft auf dem
Server noch anderes (DNS, Domäne), die Kerne begrenzen: eine Datei `Modelfile` mit `FROM qwen2.5:7b` und
`PARAMETER num_thread 4`, dann `ollama create qwen-hotel -f Modelfile` und in HotelMail `qwen-hotel`
eintragen. `ollama.exe serve` als geplante Aufgabe „Beim Start“ unter SYSTEM einrichten und in der
Windows-Firewall Port 11434 **nur für die Adresse der Synology** freigeben – Ollama hat keine Anmeldung.
In HotelMail dann `http://<Server-IP>:11434` eintragen.

**In HotelMail** (Einstellungen → KI-Assistent): einschalten, Anbieter „Ollama“, Adresse
`http://ollama:11434` und Modell eintragen, „Modelle laden / Verbindung testen“, das Verhalten festlegen
(siehe unten), die Adresse der Webseite eintragen und speichern. Die Webseite wird dann eingelesen (nur Seiten dieser Adresse, höchstens 150, keine PDFs) und auf
Wunsch täglich aktualisiert.

**Cloud-Anbieter** (statt Ollama): OpenAI (ChatGPT), Anthropic (Claude), Google Gemini, Mistral AI (EU),
xAI (Grok), Microsoft Azure OpenAI (eigene Ressource, EU-Rechenzentrum wählbar) oder jeder andere Dienst mit
OpenAI-Schnittstelle (z. B. IONOS AI Model Hub, DeepSeek, LM Studio). Beim Anbieter einen API-Schlüssel
anlegen, in HotelMail eintragen, „Modelle laden“ und ein Modell wählen. Die Antworten sind deutlich
besser und schneller als mit einem kleinen lokalen Modell; es fallen Kosten je Mail beim Anbieter an.
**Datenschutz:** Die Inhalte der Mails (Text, Betreff, Name) gehen an den Anbieter. Das ist nur mit einem
**Auftragsverarbeitungsvertrag (AVV/DPA)** zulässig, einem Hinweis in der Datenschutzerklärung und einem
API-Zugang, dessen Daten nicht zum Training verwendet werden. Ohne den Haken „Ein
Auftragsverarbeitungsvertrag liegt vor“ bearbeitet HotelMail keine Mail mit einem Cloud-Anbieter.
Kontaktdaten (E-Mail-Adressen, Telefonnummern, IBAN, Kartennummern) werden vorher durch „[E-Mail]“,
„[Telefon]“ usw. ersetzt; die Absenderadresse wird nie übermittelt. Mistral (Frankreich) und Azure mit
EU-Rechenzentrum halten die Daten in der EU.

**So antwortet der Assistent** – damit die Vorschläge zum Haus passen:

- **Wer antwortet** (z. B. „die Rezeption“), **Anrede** (Sie/du), **Begrüßung** (z. B. „Moin Frau Muster,“),
  **Sprache** (wie der Gast oder immer Deutsch), **Länge** (kurz/mittel/ausführlich) und **Kreativität**
  (niedrig = sachlich, nah an den Fakten – empfohlen).
- **Stil**, **weitere Anweisungen** (z. B. „Bei Gruppen ab 10 Personen auf das Bankett-Team verweisen“) und
  **was der Assistent nie schreibt oder verspricht** (z. B. Rabatte, feste Zusagen, Emojis).
- **Beispielantwort**: eine echte, gelungene Antwort des Hauses; der Assistent übernimmt Ton und Aufbau.
- **Webseite für Vorschläge verwenden** lässt sich abschalten, wenn die Webseite eher stört.

Der Assistent sagt grundsätzlich keine Handlungen, Termine oder Fristen zu, die nicht in den Hotel-Infos
stehen (z. B. „wir senden Ihnen Fotos bis Freitag“), übernimmt Daten nur, wenn sie wörtlich in der Mail
stehen, und schreibt an Geschäftspartner wie an Geschäftspartner – nicht wie an Gäste.

**Geplant:** Anbindung des Hotelprogramms (z. B. ibelsa) – nur lesend –, damit der Vorschlag freie Zimmer
und Preise für den angefragten Zeitraum enthält.

## Suche

| Eingabe | Bedeutung |
|---|---|
| `rechnung mayer` | alle Wörter (Wortanfang genügt: `rech` findet „Rechnungen“) |
| `"familie müller"` | genaue Wortfolge |
| `-newsletter` | Wort ausschließen |
| `von:booking.com` | Absender |
| `an:max@hotel.de` | Empfänger (An/CC) |
| `betreff:angebot` | nur im Betreff |
| `anhang:pdf` | Dateiname eines Anhangs |
| `hat:anhang`, `ist:ungelesen`, `ist:markiert` | Filter |
| `nach:01.03.2024`, `vor:2024-12-31` | Zeitraum |
| `prio:dringend`, `prio:hoch`, `prio:niedrig` | Priorität (`prio:hoch` findet auch dringende) |

Umlaute sind egal: `muller` findet „Müller“.

## Tipp für Plesk/Outlook (sofort, unabhängig von HotelMail)

Die langsame Suche in Plesk-Webmail und Outlook liegt meist daran, dass Dovecot
ohne Volltextindex läuft. Mit dem Dovecot-Plugin **fts-flatcurve** (ab Dovecot 2.3.18)
wird auch dort die Suche schnell. Das betrifft die Server-Konfiguration – vorher
Backup und ggf. Rücksprache mit dem Hoster.

## Aufbau

```
cmd/hotelmail/        Programm + Verwaltungsbefehle
cmd/hotelmail-demo/   Demo mit eingebauten Test-Mailservern
internal/imapx/       IMAP: Verbindung, Abgleich (Sync), Aktionen
internal/store/       SQLite: Schema, Suche (FTS5), Benutzer, Sitzungen, Archiv-Verzeichnis
internal/archive/     Mail-Archiv: vollständige Mails verschlüsselt ablegen, lesen, prüfen
internal/mailparse/   MIME-Dekodierung, HTML→Text, HTML-Bereinigung
internal/smtpx/       Nachricht bauen + per SMTP senden
internal/web/         HTTP-Server, API, Sicherheits-Middleware, Oberfläche (static/)
deploy/               systemd-Dienst, nginx-Beispiel
```

Abgleich pro Ordner: `SELECT` liefert UIDVALIDITY/UIDNEXT/Anzahl (+ HIGHESTMODSEQ bei
CONDSTORE). Unverändert → übersprungen. Sonst: fehlende Mails in Paketen à 100 laden
(neueste zuerst, Abbruch jederzeit möglich), nur Kopf + Textteil (max. 256 KB), gelöschte
entfernen, Flags abgleichen.
Zum Löschen markierte Mails (`\Deleted`, noch nicht gelöscht) gelten als entfernt.

Herunterladen ins Archiv: danach je Ordner die noch nicht archivierten Mails (neueste zuerst) mit
`BODY.PEEK[]` in Portionen bis 24 MB; pro Durchlauf höchstens 512 MB bzw. 45 s, dann geht es nach
3 s weiter – so bleiben Abgleich und Sofort-Benachrichtigung auch beim ersten Laden vieler GB
flüssig. Eine verschobene Mail (gleiche Message-ID und Größe) wird nicht erneut geladen. Ablage:
`<Datenordner>/archive/ab/cd/<sha256>`, Inhalt: `HMA1` + AES-256-GCM(deflate(Mail)), die Prüfsumme
als zusätzliche authentifizierte Angabe. Verzeichnis in der Tabelle `archive` (Trigger gegen
UPDATE/DELETE, Hash-Kette über alle Felder), Volltext in `archive_fts`.

Posteingang sofort: pro Postfach hält HotelMail eine zusätzliche Verbindung mit IMAP `IDLE`
offen. Meldet der Server eine Änderung (neue Mail, gelesen, verschoben, gelöscht), wird der
Posteingang sofort abgeglichen; ohne IDLE alle 30 s. Jede Änderung erhöht einen Zähler je
Postfach (`GET /api/accounts/{id}/changes`), den die Oberfläche alle 5 s abfragt – Liste und
Ordner werden nur dann neu geladen.

## Tests

```bash
make test   # Sync gegen IMAP-Testserver, Suche, Sicherheit (XSS, CSRF, Login-Sperre,
            # Header-Injection), Senden gegen SMTP-Testserver, Benutzer-/Postfachverwaltung,
            # Ersteinrichtung, Portwechsel im laufenden Betrieb
make perf   # Leistungstest mit 150.000 Mails
```

## Fahrplan

- **Phase 1 – Kern** ✅ (dieser Stand)
- **Phase 1b**: Ordner anlegen/umbenennen,
  Mehrfachauswahl, Text aus PDF/Word-Anhängen durchsuchbar, Löschen aus dem Archiv nach Ablauf der
  Aufbewahrungsfrist. Erledigt: Push (IMAP IDLE), Mail-Archiv, Anhänge beim Verfassen/Weiterleiten,
  Entwürfe
- **Phase 2 – Team** ✅ interne Notizen mit @Erwähnung, Zuweisung + Status, Kollisionswarnung,
  Vorlagen mit Platzhaltern. Offen: Wiedervorlage/Erinnerung, Browser-Benachrichtigungen
- **Phase 3 – KI** ✅ lokales Modell (Ollama): Erkennung der Anfrageart, Antwortentwürfe aus Hotel-Infos und
  Webseite, Auslesen von Anreise/Abreise/Personen. Offen: Anbindung des Hotelprogramms (ibelsa) für freie Zimmer
- **Phase 4 – Hotel-Extras**: Optionsdaten, Gast-Historie, PMS-Anbindung, GoBD-Archivhinweise
