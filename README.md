# HotelMail

**Schlanker, sicherer E-Mail-Client im Browser – gemacht für Hotels und Restaurants.**

HotelMail verbindet sich mit Ihrem vorhandenen Mailserver (IMAP/SMTP, z. B. Plesk) und
macht daraus ein gemeinsames Postfach für das ganze Team: mit Suche in Millisekunden,
internen Notizen, Zuständigkeiten, Vorlagen und Phishing-Warnungen. Kein Ticketsystem –
ein klassisches Mailprogramm, das sich anfühlt wie Outlook, aber im Browser läuft.

Ein einziges Programm ohne Abhängigkeiten: kein PHP, keine Datenbank-Installation,
kein Node.js. Starten, im Browser einrichten, fertig.

![Posteingang](docs/bilder/posteingang.png)

---

## Funktionen

**E-Mail**
- Alle IMAP-Ordner, Lesen als Text oder HTML (sicher abgeschottet), Antworten, Weiterleiten, Anhänge herunterladen
- **Volltextsuche** über alle Ordner – auch bei Postfächern mit 13 GB und mehr in Millisekunden
  (`von:booking.com anreise hat:anhang`, Umlaute egal)
- **Gesprächsverlauf** über Ordnergrenzen hinweg (Anfrage im Archiv, Antwort in „Gesendet“)
- Sortieren nach Eingang, Priorität, Absender, Empfänger; Schnellaktionen beim Überfahren
- Mails bleiben auf dem Mailserver – Outlook und Handy sehen weiterhin alles
- **Handy- und Tablet-Ansicht** mit allen Funktionen der PC-Ansicht, auch als App auf dem Startbildschirm
- **Mail-Archiv**: jede Mail vollständig und unveränderbar auf dem eigenen Server – auch nach dem Löschen
  im Postfach; Suche, Export als ZIP (z. B. für die Betriebsprüfung), Prüfung

**Team**
- **Interne Notizen** mit @Erwähnung – werden nie an den Gast gesendet
- **Zuständigkeit und Status** („erledigt“), Ansicht „Für mich“, Priorität und Ansicht „Wichtig“
- **Kollisionswarnung**: „Max antwortet gerade auf diese Mail“
- **Vorlagen** mit Platzhaltern (Gast, Anreise, Zimmer …)
- **Formatierte Mails** mit HTML-Editor (Schriften, Farben, Listen, Tabellen, Bilder, Links …),
  aufbereitet für die Darstellung in Outlook
- **Absender und HTML-Signaturen** mit Editor, zentrale **Firmensignatur** für alle

**Schutz**
- **Spam- und Phishing-Einschätzung** jeder Mail mit Begründung, erweiterbare Liste bekannter
  Absender (Booking.com, Expedia, Banken, Lieferanten …)
- **Regeln (Auto-Sortierer)**: Mails nach Absender, Betreff usw. automatisch einsortieren
- Externe Bilder (Tracking-Pixel) blockiert, bis man sie ausdrücklich lädt

**Verwaltung**
- Mehrere Postfächer und Mitarbeiter, Rollen Administrator/Mitarbeiter
- **Freischaltung**: Neue Mitarbeiter sehen Firmenpostfächer erst nach Freigabe durch einen Administrator
- **Eigene Postfächer** je Mitarbeiter – nur für den Besitzer sichtbar
- **Anmeldung über Authelia** (OpenID Connect, Zwei-Faktor) für den sicheren Zugriff aus dem Internet
- **KI-Assistent** (lokal mit Ollama oder – mit Auftragsverarbeitungsvertrag und geschwärzten Kontaktdaten – bei OpenAI, Anthropic, Google, Mistral, xAI, Azure u. a.): ordnet Mails ein und schreibt Antwortvorschläge aus Hotel-Infos und Webseite – gesendet wird nie automatisch
- **Browser-Benachrichtigungen** bei neuen Mails (ohne fremde Push-Dienste)
- **Profilbilder** (auch in der Signatur über `{{profilbild}}`) und **Vorlagen** global für alle oder persönlich
- **Anmeldung mit PIN im Hotelnetz**: Namen wählen, PIN eingeben – gilt nur im eigenen Netz, von außen weiter Authelia
- **Automatische Abmeldung** nach Inaktivität: zentral vorgegeben, pro Mitarbeiter kürzer einstellbar
- Eigener Name, Logo und Farben; hell/dunkel; Port und Abruf-Intervall in der Oberfläche änderbar
- **Windows-Dienst per Klick**: startet mit dem Server, Neustart nach Absturz, eigenes Konto ohne Administratorrechte
- **Als App installierbar** auf Android, iPhone/iPad und PC (eigenes Symbol, ohne Browserleiste)
- **HTTPS eingebaut**: selbst erzeugtes oder eigenes Zertifikat, ohne zusätzlichen Webserver; belegte Ports werden automatisch umgangen

| Phishing-Warnung | Gesprächsverlauf |
|---|---|
| ![Phishing-Warnung](docs/bilder/phishing-warnung.png) | ![Gesprächsverlauf](docs/bilder/gespraechsverlauf.png) |
| **Firmensignatur** | **Automatische Abmeldung** |
| ![Firmensignatur](docs/bilder/firmensignatur.png) | ![Abmelde-Warnung](docs/bilder/abmelde-warnung.png) |

---

## Schnellstart

➡ **Neu hier? Die [Schritt-für-Schritt-Anleitung](docs/EINRICHTUNG.md) führt durch die Einrichtung
unter Windows oder mit Docker (z. B. Synology) – ohne Programmierkenntnisse.**

### Ausprobieren ohne echtes Postfach

Voraussetzung: [Go](https://go.dev/dl/) ab Version 1.26.

```bash
git clone https://github.com/dws92/HotelMail.git
cd HotelMail
make demo        # oder: go run ./cmd/hotelmail-demo
```

Dann <http://127.0.0.1:8080> öffnen und mit `demo` / `demo-passwort` anmelden.
Kollegen zum Ausprobieren der Team-Funktionen: `max` und `lena` (gleiches Passwort).
Die Demo bringt eigene Test-Mailserver mit Beispielmails mit – gesendete Mails gehen nirgendwohin.

### Für den echten Betrieb

```bash
make build                 # erzeugt bin/hotelmail (eine einzige Datei)
./bin/hotelmail            # legt beim ersten Start Datenbank und Schlüssel an
```

Beim ersten Start zeigt das Konsolenfenster einen **Einrichtungscode**. Damit legt man im Browser
den ersten Administrator an und trägt unter *Einstellungen → Postfächer* das Postfach ein.

Für mehrere Rechner im Hausnetz schaltet man unter *Einstellungen → System & Port* auf „im Netzwerk
erreichbar“ – HTTPS bringt HotelMail selbst mit (eigenes oder selbst erzeugtes Zertifikat). Für den
Zugriff aus dem Internet gehört HotelMail hinter einen Reverse-Proxy (nginx, Plesk) und
idealerweise hinter Authelia. Programme für Windows, macOS und Linux
lassen sich mit `GOOS`/`GOARCH` ohne Weiteres erzeugen; ein Dockerfile liegt bei.

➡ **Alle Schritte, Umgebungsvariablen, Docker, Plesk und Authelia: [Handbuch](docs/HANDBUCH.md)**

---

## Updates

HotelMail aktualisiert sich selbst: Wird auf GitHub ein neues Release veröffentlicht, baut und
signiert GitHub Actions die Programme, und jeder Server holt sich das Update – je nach Einstellung
nur als Hinweis für den Administrator oder automatisch nachts nach einer Wartezeit. Installiert wird
nur, was mit dem Projektschlüssel unterschrieben ist; startet eine neue Version nicht, läuft
automatisch wieder die vorherige. Bibliotheken hält Dependabot aktuell – mit 14 Tagen Wartezeit
gegen gehackte Pakete, Sicherheitskorrekturen sofort.

➡ **Einrichtung und Ablauf: [docs/UPDATES.md](docs/UPDATES.md)**

---

## Sicherheit und Datenschutz

- **Go statt PHP**: speichersicher, statisch gebaut, wenige gut gepflegte Abhängigkeiten
- Passwörter mit **Argon2id**; Postfach-Passwörter, **interne Notizen und Vorschautexte** mit
  **AES-256-GCM** verschlüsselt – der Schlüssel liegt getrennt von der Datenbank (`master.key`)
- Vollständige Mails (Mail-Archiv) liegen je Mail komprimiert und mit **AES-256-GCM** verschlüsselt
  auf dem Server, mit Prüfsumme und Prüfkette gegen Veränderung
- HTML-Mails: Bereinigung + `<iframe sandbox>` + strenge Content-Security-Policy
- Cookies `__Host-`, `Secure`, `HttpOnly`, `SameSite=Strict`; CSRF-Schutz; Login-Bremse
- Rechte pro Postfach, Protokoll aller Anmeldungen und Änderungen
- Unverschlüsselte Verbindungen zum Mailserver sind standardmäßig verboten

Empfehlung für den Betrieb: Festplatte des Servers verschlüsseln (BitLocker/LUKS),
`master.key` getrennt von der Datensicherung aufbewahren und vor jedem Update `make vuln`
ausführen (prüft alle Abhängigkeiten auf bekannte Sicherheitslücken).

---

## Entwicklung

```bash
make test    # alle Tests (IMAP/SMTP-Testserver, Sicherheit, Suche, Rechte …)
make perf    # Leistungstest mit 150.000 Mails
make vuln    # bekannte Sicherheitslücken in Abhängigkeiten prüfen
```

```
cmd/hotelmail/        Programm + Verwaltungsbefehle (user, account, sync …)
cmd/hotelmail-demo/   Demo mit eingebauten Test-Mailservern
internal/imapx/       IMAP: Verbindung, Abgleich, Aktionen
internal/store/       SQLite: Schema, Volltextsuche (FTS5), Rechte, Verschlüsselung
internal/mailparse/   MIME, HTML→Text, HTML-Bereinigung
internal/risk/        Spam-/Phishing-Einschätzung
internal/smtpx/       Nachrichten bauen und senden
internal/web/         HTTP-Server, API, Oberfläche (static/)
deploy/               systemd-Dienst, nginx-Beispiel
```

Technik: Go, SQLite (rein in Go, ohne C-Compiler), Oberfläche in reinem JavaScript ohne
Frameworks und ohne externe Server (kein CDN).

## Lizenz

Copyright (C) 2026 Dennis Westermann.

HotelMail ist freie Software unter der [GNU General Public License v3.0](LICENSE) –
ohne jede Gewährleistung (siehe [COPYRIGHT](COPYRIGHT)).

HotelMail enthält freie Bibliotheken anderer Urheber (alle unter MIT-, BSD-, ISC- oder
Apache-2.0-Lizenz und damit GPL-3.0-vereinbar). Die vollständige Liste mit Version, Quelle,
Urheber und Lizenztext steht in [`internal/web/static/lizenzen.txt`](internal/web/static/lizenzen.txt);
sie ist ins Programm eingebettet und erscheint

- in der Oberfläche unter **Einstellungen → Über HotelMail**,
- mit `hotelmail lizenzen` auf der Kommandozeile,
- als `DRITTSOFTWARE.txt` (zusammen mit `LIZENZ.txt`) in jedem Download-Paket,
- im Docker-Image unter `/usr/share/doc/hotelmail/`.

Die Liste wird aus `go.mod` erzeugt (`make notices` bzw. `go run ./scripts/notices`), beim
Release-Bau automatisch. Die Browser-Bibliotheken Squire (MIT) und DOMPurify (Apache-2.0) liegen
mit ihren Lizenztexten in `internal/web/static/vendor/`.
