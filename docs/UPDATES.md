# Updates

HotelMail hält sich selbst aktuell. Neue Versionen kommen als **signierte Releases**
von GitHub; jeder HotelMail-Server prüft regelmäßig, ob es eine neue gibt.

```
Sie auf GitHub:  Release v1.2.0 veröffentlichen
        │
        ▼
GitHub Actions:  testen → bauen (Windows, macOS, Linux) → mit privatem Schlüssel signieren
        │
        ▼
Jeder Server:    alle 6 Stunden nachfragen → herunterladen → Signatur + Prüfsumme prüfen
                 → (je nach Einstellung) nachts installieren → in wenigen Sekunden neu starten
```

## Warum Releases und nicht jede Änderung?

Nicht jede Änderung auf `main` ist fertig und getestet. Würde jeder Server jeden Commit
übernehmen, landet ein halbfertiger Stand sofort in allen Hotels. Mit Releases entscheiden
Sie bewusst: *„Diese Version ist fertig.“* Das ist ein Klick auf GitHub.

## Sicherheit

- **Signatur**: Installiert wird nur, was mit dem privaten Schlüssel des Projekts
  unterschrieben ist (Ed25519). Der passende öffentliche Schlüssel ist fest ins Programm
  eingebaut. Ein manipulierter Download, ein falscher Server oder eine untergeschobene
  Datei werden abgelehnt.
- **Version ist mit unterschrieben**: Niemand kann eine alte Version mit bekannter Lücke
  als „neu“ ausgeben. Ältere oder gleiche Versionen werden nie installiert.
- **Prüfung bei jedem Start**: Auch die heruntergeladene Datei auf der Festplatte wird
  vor jedem Start erneut geprüft.
- **Rückfall**: Startet eine neue Version nicht (Absturz in der ersten Minute), wird sie
  gesperrt und automatisch die vorherige gestartet.
- **Wartezeit** (Standard 3 Tage, einstellbar): Ein Release wird erst nach dieser Zeit
  automatisch installiert. Bemerken Sie einen Fehler, löschen Sie das Release auf GitHub –
  Server, die noch warten, bekommen es dann nicht.
- **Nachts**: Automatische Updates laufen zwischen 2 und 5 Uhr. Läuft der Rechner nachts
  nicht, wird spätestens drei Tage nach Fälligkeit tagsüber installiert (Neustart dauert
  wenige Sekunden; alle bleiben angemeldet).
- Das installierte Programm wird **nie überschrieben**. Neue Versionen liegen im
  Datenverzeichnis unter `updates/`. So funktioniert das Update auch, wenn das Programm
  schreibgeschützt installiert ist (z. B. `/usr/local/bin` mit systemd-Härtung).

Wer den privaten Schlüssel **und** Schreibzugriff auf das GitHub-Repository hat, kann
Updates an alle Server verteilen. Deshalb: Zwei-Faktor-Anmeldung bei GitHub einschalten,
den Schlüssel nur als GitHub-Secret speichern und eine Sicherung im Passwort-Manager
aufbewahren.

## Einmalige Einrichtung

### 1. Schlüssel erzeugen

Auf **Ihrem** Rechner (nicht auf dem Server):

```bash
go run ./cmd/hotelmail-sign keygen
```

oder das fertige Programm `hotelmail-sign` starten (unter Windows: Doppelklick).
Es legt die Datei `hotelmail-signatur-PRIVAT.txt` an und zeigt den öffentlichen Schlüssel.

### 2. Privaten Schlüssel bei GitHub hinterlegen

GitHub → Repository → **Settings → Secrets and variables → Actions → New repository secret**

- Name: `HOTELMAIL_SIGNING_KEY`
- Wert: der Wert hinter „Wert:“ aus der Datei

Danach die Datei sicher aufbewahren (Passwort-Manager) und vom Rechner löschen.

### 3. Öffentlichen Schlüssel ins Programm eintragen

In `internal/update/keys.go`:

```go
var TrustedKeys = []string{"…öffentlicher Schlüssel…"}
```

Committen. Ab dem nächsten Release können sich die Server selbst aktualisieren.
Server mit einer älteren Version ohne Schlüssel müssen **einmal** von Hand auf diese
Version gebracht werden – danach geht es automatisch.

### 4. Sicherheits-Updates für Bibliotheken einschalten

GitHub → Settings → **Code security** → „Dependabot alerts“ und
„Dependabot security updates“ einschalten.

## Ein Update veröffentlichen

1. GitHub → **Releases → Draft a new release**
2. **Choose a tag** → neuen Tag eingeben, z. B. `v1.2.0` (immer `v` + drei Zahlen, jedes
   Mal höher als vorher)
3. Titel und Beschreibung („Was ist neu?“) eintragen – die Beschreibung sehen die
   Administratoren in HotelMail
4. **Publish release**

GitHub Actions testet, baut und signiert (Reiter „Actions“, dauert einige Minuten) und hängt
die Dateien an das Release – auch die ZIP-Pakete zum Herunterladen für neue Installationen.

**Fehlerhaftes Release zurückziehen**: Release auf GitHub löschen. Server, die es schon
installiert haben, bekommen die Korrektur mit dem nächsten Release (höhere Versionsnummer).

## Einstellungen in HotelMail

*Einstellungen → System & Port → Updates* (nur Administratoren):

| Einstellung | Wirkung |
|---|---|
| nur anzeigen (Standard) | Administratoren sehen neue Versionen und installieren per Knopfdruck |
| automatisch installieren | nach der Wartezeit nachts |
| nicht nach Updates suchen | keine Verbindung zu GitHub |

Umgebungsvariablen:

| Variable | Bedeutung |
|---|---|
| `HM_SELF_UPDATE=0` | Updates nur anzeigen, nie installieren |
| `HM_NO_LAUNCHER=1` | ohne Starter-Prozess laufen (dann kein Neustart nach Updates) |
| `HM_UPDATE_REPO` | anderes GitHub-Repository (Standard `dws92/HotelMail`) |

Der Server braucht für Updates ausgehenden HTTPS-Zugriff auf `api.github.com`, `github.com`
und `release-assets.githubusercontent.com` bzw. `objects.githubusercontent.com`.

**Docker** (ab v0.1.24): aktualisiert sich wie das Windows-Programm, ohne den Container neu
anzulegen. Die neue Version wird signaturgeprüft nach `/data/updates` geladen (also ins Daten-Volume,
sie übersteht damit auch einen Neustart des Containers); der Starter im Container beendet den
Server kurz und startet die neue Version – der Container selbst läuft durch. Ein später gezogenes
**neueres Image hat immer Vorrang**, ältere heruntergeladene Versionen werden aufgeräumt. Startet eine
neue Version nicht, läuft automatisch wieder die vorherige. Wer Updates nur über das Image will,
setzt `HM_SELF_UPDATE=0`.

## Bibliotheken (Abhängigkeiten)

Die Bibliotheken sind fest ins Programm eingebaut. Ein Server lädt also nie selbst
Bibliotheken nach – sie kommen nur mit einem neuen HotelMail-Release. Aktuell gehalten werden
sie im Repository durch **Dependabot** (`.github/dependabot.yml`):

- **Normale Updates mit 14 Tagen Wartezeit.** Wird eine Bibliothek gehackt und eine
  Schadversion veröffentlicht, wird das fast immer innerhalb weniger Tage entdeckt und die
  Version zurückgezogen. Durch die Wartezeit kommt sie gar nicht erst bei uns an.
- **Sicherheitskorrekturen ohne Wartezeit.** Ist eine Lücke öffentlich bekannt, wird sie
  auch angegriffen – hier wäre Warten das größere Risiko.
- Jeder Vorschlag kommt als Pull Request und wird automatisch getestet (`go test`,
  `govulncheck`). Übernommen wird er erst nach Ihrer Freigabe (Merge) und erreicht die
  Server mit dem nächsten Release.
- Go schützt zusätzlich: `go.sum` und die öffentliche Prüfsummen-Datenbank von Go sorgen
  dafür, dass eine einmal veröffentlichte Version nicht nachträglich ausgetauscht werden
  kann. Angriffe kommen deshalb als *neue* Version – genau dagegen hilft die Wartezeit.
- Wöchentlich prüft GitHub Actions alle Bibliotheken auf bekannte Sicherheitslücken.
