# HotelMail einrichten – Schritt für Schritt

Diese Anleitung richtet sich an Gastronomen und Hoteliers, die sich mit Computern auskennen, aber keine
IT-Profis sind. Sie brauchen keine Programmierkenntnisse. Rechnen Sie mit **30 bis 60 Minuten**.
Die Bilder zeigen, wie die jeweilige Seite in HotelMail aussieht (mit Beispielangaben).

**Inhalt**

1. [Bevor Sie anfangen](#1-bevor-sie-anfangen)
2. [Welche Variante passt zu Ihnen?](#2-welche-variante-passt-zu-ihnen)
3. [Variante A: Windows-PC oder Windows-Server](#3-variante-a-windows-pc-oder-windows-server)
4. [Variante B: Docker (z. B. Synology-NAS)](#4-variante-b-docker-z-b-synology-nas)
5. [Ersteinrichtung im Browser](#5-ersteinrichtung-im-browser) (für beide Varianten gleich)
6. [Kollegen und weitere Geräte verbinden](#6-kollegen-und-weitere-geräte-verbinden)
7. [Sicherung und Updates](#7-sicherung-und-updates)
8. [Wenn etwas nicht klappt](#8-wenn-etwas-nicht-klappt)
9. [Begriffe kurz erklärt](#9-begriffe-kurz-erklärt)

---

## 1. Bevor Sie anfangen

Legen Sie sich diese Angaben bereit. Sie stehen in Ihrem jetzigen Mailprogramm (Outlook:
*Datei → Kontoeinstellungen*) oder in der Mail Ihres Anbieters zur Einrichtung.

| Was | Beispiel | Wo finde ich das? |
|---|---|---|
| E-Mail-Adresse des Hauses | `info@ihr-hotel.de` | – |
| Passwort dieses Postfachs | – | wie in Outlook/Handy |
| Posteingangsserver (IMAP) | `mail.ihr-hotel.de`, Port **993**, SSL/TLS | Outlook: Kontoeinstellungen → Ändern → Weitere Einstellungen |
| Postausgangsserver (SMTP) | `mail.ihr-hotel.de`, Port **465** (SSL/TLS) oder **587** (STARTTLS) | ebenda |

> **Tipp:** Bei vielen Webhostern (z. B. mit Plesk) ist der Server `mail.<ihre-domain>` und der
> Benutzername die vollständige E-Mail-Adresse. Fragen Sie im Zweifel Ihren Anbieter nach
> „IMAP- und SMTP-Zugangsdaten“.

Außerdem brauchen Sie **einen Rechner, der dauerhaft läuft** – HotelMail ist nur erreichbar,
solange dieser Rechner an ist:

- ein Windows-PC oder Windows-Server (z. B. der Rezeptions-PC, der ohnehin immer läuft), **oder**
- ein NAS (Synology, QNAP …) bzw. ein Server mit Docker.

HotelMail ändert an Ihrem Postfach nichts Grundsätzliches: Die Mails bleiben auf dem Mailserver,
Outlook und Handy sehen weiterhin alles.

---

## 2. Welche Variante passt zu Ihnen?

| | **A: Windows** | **B: Docker / NAS** |
|---|---|---|
| Geeignet für | Rezeptions-PC, kleiner Windows-Server | Synology/QNAP-NAS, Linux-Server |
| Aufwand | sehr gering – entpacken, Doppelklick | gering – eine Konfigurationsdatei |
| Läuft dauerhaft | als Windows-Dienst (ein Klick) | automatisch |
| Updates | automatisch | automatisch |

Beides funktioniert gleich gut. Wenn Sie ein NAS haben, das ohnehin läuft: **Variante B**.
Sonst: **Variante A**.

---

## 3. Variante A: Windows-PC oder Windows-Server

### Schritt 1: Herunterladen

1. Öffnen Sie <https://github.com/dws92/HotelMail/releases/latest>.
2. Laden Sie unter *Assets* die Datei **`hotelmail-windows.zip`** herunter.
3. Rechtsklick auf die ZIP-Datei → **Alle extrahieren …** → als Ziel z. B. **`C:\HotelMail`** wählen.

> Nehmen Sie einen festen Ordner wie `C:\HotelMail` – nicht „Downloads“ oder den Desktop.
> Neben dem Programm entsteht später der Ordner `data` mit allen Daten.

### Schritt 2: Starten

1. Doppelklick auf **`hotelmail.exe`**.
2. Erscheint „**Der Computer wurde durch Windows geschützt**“: auf **Weitere Informationen** →
   **Trotzdem ausführen** klicken. (Das erscheint bei neuen Programmen, die Windows noch nicht kennt.)
3. Es öffnet sich ein schwarzes Fenster. Darin steht ein Kasten mit:
   ```
   ERSTEINRICHTUNG
   Im Browser öffnen: http://127.0.0.1:8080
   Einrichtungscode:  K7QF-9XZP
   ```
   **Notieren Sie den Einrichtungscode.** Lassen Sie das Fenster offen.

### Schritt 3: Im Browser einrichten

Öffnen Sie **am selben Rechner** im Browser die Adresse aus dem Fenster (meist
`http://127.0.0.1:8080`) und machen Sie mit [Kapitel 5](#5-ersteinrichtung-im-browser) weiter.
Danach kommen Sie hierher zurück.

### Schritt 4: Für andere Rechner freigeben

Damit Kollegen von ihren Rechnern zugreifen können:

1. In HotelMail oben rechts **Einstellungen** → **System & Port**.
2. Bei „Erreichbar von“ **allen Rechnern im Netzwerk** wählen → **Übernehmen**.
3. Der gelbe Hinweis zeigt, was die Kollegen eintippen, z. B. `rezeption-pc:8080`.

   <img src="bilder/einrichtung/04-netzwerk.png" alt="Einstellungen → System & Port: Erreichbar von allen Rechnern im Netzwerk" width="640">


### Schritt 5: Dauerhaft im Hintergrund laufen lassen (empfohlen)

Ohne diesen Schritt läuft HotelMail nur, solange das schwarze Fenster offen und jemand angemeldet ist.

1. **Einstellungen → System & Port → „Als Windows-Dienst einrichten“**.
2. Am Bildschirm erscheint die Windows-Frage „Möchten Sie zulassen …?“ → **Ja**.
3. Das Fenster schließt sich, die Seite lädt neu. Fertig.

HotelMail startet jetzt mit Windows (auch ohne Anmeldung), nach einem Absturz von selbst neu und gibt
den Port in der Windows-Firewall frei.

> **Firewall ohne Dienst:** Wer den Dienst nicht einrichtet, muss den Port selbst freigeben:
> Eingabeaufforderung **als Administrator** öffnen und eingeben (8080 ggf. durch Ihren Port ersetzen):
> ```
> netsh advfirewall firewall add rule name="HotelMail" dir=in action=allow protocol=TCP localport=8080 profile=private,domain
> ```

Weiter mit [Kapitel 6: Kollegen verbinden](#6-kollegen-und-weitere-geräte-verbinden).

---

## 4. Variante B: Docker (z. B. Synology-NAS)

### Synology (DSM 7.2, Container Manager)

Voraussetzung: Synology mit Intel/AMD- oder 64-Bit-ARM-Prozessor und installiertem **Container Manager**
(Paket-Zentrum).

**Schritt 1: Ordner anlegen**
File Station → im freigegebenen Ordner `docker` einen Ordner **`hotelmail`** anlegen, darin den
Ordner **`data`**.

**Schritt 2: Rechte setzen (einmalig)**
HotelMail läuft aus Sicherheitsgründen nicht als Administrator und braucht deshalb Schreibrecht auf
den Ordner:

1. **Systemsteuerung → Aufgabenplaner → Erstellen → Geplante Aufgabe → Benutzerdefiniertes Skript**
2. Reiter *Allgemein*: Name `HotelMail Rechte`, Benutzer **root**
3. Reiter *Aufgabeneinstellungen*, Feld „Benutzerdefiniertes Skript“:
   ```
   chown -R 65532:65532 /volume1/docker/hotelmail/data && chmod 700 /volume1/docker/hotelmail/data
   ```
4. **OK**, die Aufgabe markieren → **Ausführen**. Danach können Sie die Aufgabe löschen.

**Schritt 3: Projekt anlegen**
Container Manager → **Projekt → Erstellen**:
- Projektname: `hotelmail`
- Pfad: `/docker/hotelmail`
- Quelle: **docker-compose.yml erstellen** und Folgendes hineinkopieren:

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

→ **Weiter** → **Fertig**. Der Container wird heruntergeladen und gestartet.

> Ist Port 8080 auf der NAS schon belegt, schreiben Sie `"8443:8080"` und nutzen später Port 8443.

**Schritt 4: Einrichtungscode ablesen**
Container Manager → **Container → hotelmail → Protokoll**. Dort steht der **Einrichtungscode**.

**Schritt 5: Im Browser öffnen**
Von einem beliebigen PC im Hausnetz: `http://<IP-der-NAS>:8080`, z. B. `http://192.168.1.18:8080`.
Sie landen auf der Seite **„Mit HotelMail verbinden“** – folgen Sie ihr einmal (siehe
[Kapitel 6](#6-kollegen-und-weitere-geräte-verbinden)), dann geht es mit
[Kapitel 5](#5-ersteinrichtung-im-browser) weiter.

### Andere Systeme mit Docker (QNAP, Linux-Server …)

```bash
mkdir hotelmail && cd hotelmail
curl -fsSLO https://raw.githubusercontent.com/dws92/HotelMail/main/compose.yaml
docker compose up -d
docker compose logs hotelmail      # zeigt den Einrichtungscode
```

Dann im Browser `http://<IP-des-Servers>:8080` öffnen und wie oben weitermachen.

---

## 5. Ersteinrichtung im Browser

### Schritt 1: Administrator anlegen

1. Einrichtungscode eingeben.
2. Benutzername (z. B. `anna`), Ihren Namen und ein **sicheres Passwort** (mindestens 10 Zeichen,
   besser länger) festlegen → **Einrichten und anmelden**.

   <img src="bilder/einrichtung/01-einrichten.png" alt="Formular „HotelMail einrichten“ mit Einrichtungscode" width="360">


Sie sind jetzt angemeldet. Das Konto ist Administrator und darf alles einstellen. HotelMail öffnet
direkt die Einstellungen für das erste Postfach.

### Schritt 2: Postfach verbinden

**Einstellungen → Postfächer** (das Formular „Neues Postfach“ ist schon geöffnet, sonst auf **Neu**):

| Feld | Was eintragen |
|---|---|
| Name in der Oberfläche | wie es in der Liste heißen soll, z. B. „Hotel“ |
| E-Mail-Adresse | `info@ihr-hotel.de` |
| IMAP-Server / Port | aus [Kapitel 1](#1-bevor-sie-anfangen), meist Port 993, SSL/TLS |
| SMTP-Server / Port | meist Port 465 (SSL/TLS) oder 587 (STARTTLS) |
| Benutzer / Passwort | wie in Outlook (Benutzer meist = E-Mail-Adresse) |

→ **Verbindung testen** → wenn grün: **Speichern**.

<img src="bilder/einrichtung/02-postfach.png" alt="Einstellungen → Postfächer: Formular „Neues Postfach“ ausgefüllt" width="800">


HotelMail lädt jetzt die Mails. Bei großen Postfächern (mehrere GB) dauert der erste Abgleich
einige Stunden – Sie können währenddessen schon arbeiten.

> Mehrere Postfächer (z. B. Hotel und Restaurant)? Einfach weitere anlegen. Oben links lässt sich
> dann zwischen ihnen wechseln.

### Schritt 3: Absender und Signatur

**Einstellungen → Absender & Signaturen**: Für jede Adresse, von der gesendet wird, einen Absender
anlegen (Name, Adresse, Signatur). Die Signatur können Sie aus Outlook kopieren und einfügen.
Platzhalter wie `{{name}}` werden beim Senden durch den Namen des Mitarbeiters ersetzt.

<img src="bilder/einrichtung/09-signatur.png" alt="Einstellungen → Absender & Signaturen: Absender mit Signatur" width="800">


### Schritt 4: Kollegen anlegen

**Einstellungen → Benutzer** (Formular „Neuer Benutzer“, sonst auf **Neu**): Benutzername, Name,
vorläufiges Passwort, Rolle **Mitarbeiter**. Unter **„Zugriff auf Postfächer“** ankreuzen, welche
Postfächer die Person sieht – ohne Haken sieht sie keines.

<img src="bilder/einrichtung/03-benutzer.png" alt="Einstellungen → Benutzer: Formular „Neuer Benutzer“" width="800">


> Im Hotelnetz kann man statt Passwort auch eine **PIN** erlauben (Einstellungen →
> Anmeldung (PIN, Authelia)). Die PIN funktioniert nur im eigenen Netz.

### Schritt 5 (optional): Aussehen

**Einstellungen → Farben & Darstellung**: unter „Name & Logo“ den Namen des Hauses und das Logo,
darunter die Hausfarben.

---

## 6. Kollegen und weitere Geräte verbinden

HotelMail verschlüsselt die Verbindung (HTTPS), damit Passwörter und Mails nicht offen durchs Netz
gehen. Damit der Browser HotelMail vertraut, wird **jedes Gerät einmal verbunden**. Das dauert
eine Minute und gilt danach dauerhaft.

**So geht es auf jedem Gerät (PC, Handy, Tablet):**

1. Im Browser die Adresse von HotelMail eintippen, z. B. `192.168.1.18:8080` oder
   `rezeption-pc:8080`. Es öffnet sich die Seite **„Mit HotelMail verbinden“**.
   (Direkt: `http://<adresse>:<port>/verbinden`)

   <img src="bilder/einrichtung/06-verbinden.png" alt="Seite „Mit HotelMail verbinden“ am PC" width="700">

2. **Prüfcode vergleichen:** Der Code auf der Seite muss mit dem in HotelMail unter
   *Einstellungen → System & Port* übereinstimmen (Kasten „Weitere Geräte verbinden“). Stimmt er
   nicht, nicht weitermachen und den Administrator fragen.

   <img src="bilder/einrichtung/05-https.png" alt="Einstellungen → System & Port: Kasten „Weitere Geräte verbinden“ mit Prüfcode" width="640">

3. **„Zertifikat herunterladen“** und der Anleitung für Ihr Gerät folgen – die passende ist schon
   aufgeklappt (Windows, Firefox, iPhone/iPad, Android, Mac). Meist drei bis vier Klicks.
4. **„Weiter zu HotelMail“** → anmelden → als Lesezeichen speichern.

Auf dem Handy sieht die Seite so aus – die Anleitung für das Gerät ist schon aufgeklappt:

<img src="bilder/einrichtung/07-verbinden-handy.png" alt="Seite „Mit HotelMail verbinden“ auf dem iPhone" width="300">


> **Auf dem Handy als App:** Nach der Anmeldung im Browser-Menü „Zum Startbildschirm hinzufügen“
> (iPhone: Teilen-Symbol → „Zum Home-Bildschirm“). HotelMail erscheint dann mit eigenem Symbol.

**Viele PCs auf einmal (mit Windows-Domäne):** *Einstellungen → System & Port → „Zertifikat
herunterladen“* und per Gruppenrichtlinie verteilen – Details im [Handbuch](HANDBUCH.md#einstellungen-umgebungsvariablen).

---

## 7. Sicherung und Updates

### Sicherung – wichtig!

Alle Daten liegen in **einem Ordner**:

- **Windows:** `C:\HotelMail\data`
- **Synology:** `docker/hotelmail/data`

Sichern Sie diesen Ordner regelmäßig (Windows: z. B. auf ein NAS oder eine externe Festplatte;
Synology: **Hyper Backup**). Darin liegen auch das **Mail-Archiv** (jede Mail, auch nach dem Löschen im
Postfach) und die Datei **`master.key`**.

> **`master.key` zusätzlich getrennt aufbewahren** (z. B. auf einem USB-Stick im Tresor). Ohne diese
> Datei lassen sich Postfach-Passwörter und interne Notizen nicht mehr lesen.

### Updates

HotelMail aktualisiert sich selbst – auch im Docker-Container. Unter
**Einstellungen → System & Port → Updates → „Neue Versionen“** wählen Sie:

- **nur anzeigen** – ein Administrator installiert per Knopfdruck, oder
- **automatisch installieren (nachts)** – empfohlen. Standardmäßig frühestens einige Tage nach
  Erscheinen einer Version, damit etwaige Fehler vorher auffallen.

<img src="bilder/einrichtung/08-updates.png" alt="Einstellungen → System & Port → Updates" width="640">


Installiert wird nur, was vom Projekt digital unterschrieben ist. Startet eine neue Version nicht,
läuft automatisch wieder die vorherige.

---

## 8. Wenn etwas nicht klappt

| Problem | Lösung |
|---|---|
| Windows: „Der Computer wurde durch Windows geschützt“ | **Weitere Informationen → Trotzdem ausführen** |
| Im Fenster steht ein anderer Port als 8080 | Port war belegt; HotelMail hat selbst einen freien gewählt. Die Adresse aus dem Fenster verwenden. |
| Kollegen erreichen HotelMail nicht | 1. Einstellungen → System & Port: „allen Rechnern im Netzwerk“? 2. Windows-Firewall: Dienst einrichten oder Port freigeben ([Schritt 5](#schritt-5-dauerhaft-im-hintergrund-laufen-lassen-empfohlen)). 3. Rechner an und HotelMail gestartet? |
| Browser warnt „Verbindung ist nicht privat“ | Gerät noch nicht verbunden: `http://<adresse>:<port>/verbinden` öffnen ([Kapitel 6](#6-kollegen-und-weitere-geräte-verbinden)). Nach der Installation den Browser einmal neu starten. |
| Anmeldung von anderem Rechner klappt nicht | Immer über `https://…` anmelden (die Seite „Verbinden“ führt dorthin). Über `http://` ist die Anmeldung aus Sicherheitsgründen nur am HotelMail-Rechner selbst möglich. |
| „Verbindung testen“ beim Postfach schlägt fehl | Server, Port und Verschlüsselung prüfen (993 SSL/TLS; 465 SSL/TLS oder 587 STARTTLS), Passwort neu eintippen. Bei mehreren Fehlversuchen sperren manche Anbieter kurz – 15 Minuten warten. |
| Synology: Container startet nicht, „permission denied“ | [Schritt 2 (Rechte)](#synology-dsm-72-container-manager) ausführen. |
| Einrichtungscode verloren | Windows: Fenster ansehen bzw. HotelMail neu starten. Docker: Container-Protokoll. Der Code gilt, bis der erste Administrator angelegt ist. |
| Passwort des Administrators vergessen | Ein anderer Administrator setzt es unter Einstellungen → Benutzer neu. Gibt es keinen: am HotelMail-Rechner in einer Eingabeaufforderung im Ordner `C:\HotelMail` `hotelmail.exe user passwd -name <benutzername>` eingeben (bei laufendem Windows-Dienst als Administrator). |

Weitere Fragen beantwortet das ausführliche [Handbuch](HANDBUCH.md).

### Zugriff von unterwegs (über das Internet)

Das ist **nicht** Teil der Grundeinrichtung. HotelMail sollte dafür nicht einfach im Router
freigegeben werden, sondern hinter einem Reverse-Proxy mit Zwei-Faktor-Anmeldung (Authelia) stehen.
Lassen Sie das am besten von jemandem einrichten, der sich damit auskennt – die Schritte stehen im
[Handbuch](HANDBUCH.md#sicher-über-das-internet-anmeldung-mit-authelia).

---

## 9. Begriffe kurz erklärt

| Begriff | Bedeutung |
|---|---|
| **IMAP / SMTP** | Die Wege, über die Mails abgerufen (IMAP) und gesendet (SMTP) werden. Dieselben Daten wie in Outlook. |
| **Port** | Eine Art Türnummer am Rechner. HotelMail nutzt standardmäßig 8080. |
| **HTTPS / Zertifikat** | Verschlüsselte Verbindung zwischen Browser und HotelMail. Das Zertifikat ist der „Ausweis“ von HotelMail, dem jedes Gerät einmal vertraut. |
| **Prüfcode** | Kurzer Code zum Vergleichen, damit niemand ein falsches Zertifikat unterschieben kann. |
| **Docker / Container** | Eine Art fertig verpackte Programm-Box, die z. B. auf einer Synology läuft. |
| **Windows-Dienst** | Programm, das im Hintergrund mit Windows startet – ohne offenes Fenster. |
| **`master.key`** | Der Hauptschlüssel, mit dem HotelMail Passwörter und Notizen verschlüsselt. Getrennt sichern! |
| **Einrichtungscode** | Einmaliger Code, damit nur Sie selbst den ersten Administrator anlegen können. |
