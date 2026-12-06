# Zu hvv-anzeiger-go beitragen

Beiträge sind über Pull Requests willkommen. Direkte Änderungen an `main` sind
nicht vorgesehen.

## Vor dem Start

1. Für normale Fehler oder Verbesserungsvorschläge zuerst nach bestehenden
   Issues und Pull Requests suchen.
2. Sicherheitsprobleme ausschließlich nach
   [SECURITY.md](SECURITY.md) vertraulich melden.
3. Änderungen klein und thematisch fokussiert halten.
4. Keine Geofox-Zugangsdaten, personenbezogenen Daten, privaten Schlüssel oder
   lokale Konfigurationsdateien einreichen.

## Arbeitsablauf

Externe Beitragende erstellen einen Fork. Freigeschaltete Mitwirkende verwenden
für jede Änderung einen neuen Branch. Niemals direkt auf `main` arbeiten.

```bash
git clone https://github.com/DEIN-BENUTZERNAME/hvv-anzeiger-go.git
cd hvv-anzeiger-go
git checkout -b fix/kurze-beschreibung
```

Danach:

1. Änderung und zugehörige Tests gemeinsam umsetzen.
2. README oder Beispielkonfiguration aktualisieren, wenn sich Bedienung oder
   Konfiguration ändern.
3. Die Qualitätsprüfungen lokal ausführen.
4. Den Branch in den eigenen Fork oder das berechtigte Repository pushen.
5. Einen Pull Request gegen `tboock/hvv-anzeiger-go:main` öffnen.

Ein Pull Request muss die Motivation, die sichtbare Auswirkung, Risiken und die
ausgeführten Prüfungen beschreiben. Er darf keine sachfremden Änderungen
enthalten. Das beim Öffnen automatisch eingeblendete Pull-Request-Template
vollständig ausfüllen und nicht zutreffende Punkte kurz kennzeichnen.

## Lizenz der Beiträge

Das Projekt steht unter der GNU General Public License Version 3
(`GPL-3.0-only`). Mit dem Einreichen eines Beitrags bestätigt der Beitragende,
dass er die erforderlichen Rechte daran besitzt und ihn unter denselben
GPL-3.0-Bedingungen bereitstellt. Beitragende behalten das Urheberrecht an ihren
eigenen Beiträgen.

## Sprachen und Stil

Das Backend ist in Go geschrieben. Go-Code folgt den
[Google Go Best Practices](https://google.github.io/styleguide/go/best-practices)
und den Stilregeln, auf denen sie aufbauen. Das betrifft unter anderem
Paket- und Funktionsnamen, strukturierte Fehler, den Verzicht auf globalen
Zustand und die Regeln für Tests (Tabellentests mit Feldnamen, Vergleich mit
`cmp`, keine Hilfsfunktionen, die selbst Testfehler melden).

Python gibt es nur an zwei Stellen: in der Home-Assistant-Integration
`custom_components/hvv_anzeiger/`, weil Home Assistant nur Python lädt, und in
den ESP32-Hilfsskripten `scripts/check_cyd_secrets.py` und
`scripts/update_esphome_stations.py`, weil sie in der Python-Umgebung von
ESPHome laufen. Neuer Python-Code außerhalb dieser Stellen wird nicht
angenommen.

## Lokale Prüfung

Go in der Version aus `go.mod` verwenden. Die Prüfungen stehen als Ziele im
`Makefile`; `make` listet sie auf, und die CI ruft dieselben Ziele auf. Vor
dem Pull Request mindestens ausführen:

```bash
make check
```

`make check` umfasst `make lint` (Formatierung mit `gofmt`, `go vet` und
`staticcheck`, auch für die Tests hinter Build-Tags), `make coverage` (Tests
mit Race-Detektor und Coverage-Schwellen) und `make vuln` (`govulncheck`). Die
Schwellen liegen bei mindestens 95 Prozent Anweisungsabdeckung in jedem der
Pakete `internal/config`, `internal/geofox`, `internal/linestyle`,
`internal/smarthome`, `internal/webauth` und `internal/board` sowie bei
mindestens 85 Prozent insgesamt. `make fmt` formatiert, `make test` führt nur
die Tests aus.

Je nach Änderung kommen weitere Prüfungen hinzu:

- Weboberfläche: `make browser`, nach `npm ci --prefix browser`.
- Antworten der Weboberfläche oder das Konfigurationsformat: Die Tests
  vergleichen mit eingecheckten Sollwerten. Nach einer beabsichtigten
  Änderung schreibt `make golden` sie neu; der Unterschied gehört in den Pull
  Request und wird wie Code durchgesehen. Der Aufbau steht in
  `internal/web/testdata/README.md`.
- Anzeigedaten oder `esphome/hvv_board.h`: `make firmware`, die Host-Tests der
  Firmware. Sie brauchen einen C++17-Compiler und ArduinoJson v7.4.3, dessen
  Verzeichnis `src` die Variable `HVV_ARDUINOJSON` nennt. Ändert sich das
  Layout, zeichnet `make screens` die ESP32-Bilder der README aus den neu
  aufgezeichneten Zeichenbefehlen.
- ESPHome-Profile: `make esphome` prüft alle sechs Profile in einer isolierten
  Kopie ohne eigene Geheimnisse; mit `ARGS="--compile <Profil>"` wird ein
  Profil zusätzlich gebaut. Dafür muss ESPHome installiert sein.
- `Dockerfile` oder Compose-Dateien: `make image`, `make compose-config` und
  `make smoke`. Der Compose-Teil von `make smoke` braucht Docker auf Linux;
  auf anderen Systemen läuft nur der Teil ohne Container.
- Home-Assistant-Integration oder ESP32-Hilfsskripte: die festgeschriebenen
  Python-Werkzeuge in eine eigene Umgebung installieren und `make python`
  ausführen:

  ```bash
  python3 -m venv .venv
  . .venv/bin/activate
  python -m pip install --require-hashes --requirement requirements-dev.txt
  make python
  ```

- Shell-Skripte: `make shell`; braucht ShellCheck.

Ein erfolgreicher Build ist kein Gerätetest. Im Pull Request angeben, was lokal,
in der CI und tatsächlich am Gerät geprüft wurde.

## Review und Merge

### Ein Konfigurationsformat

Das Backend liest genau ein Konfigurationsformat: das Schema mit der Nummer
`CurrentSchemaVersion` aus `internal/config`. Aktive `config.json`,
exportierte und interne Sicherungen prüft derselbe strenge Leser; unbekannte
Felder, andere Schemaversionen und Dateien ohne die passende Hülle lehnt er
ab. Leser für frühere oder fremde Formate gehören nicht in das Backend.

Ändert sich das Format, wird die Schemanummer erhöht und nie zurückgesetzt,
und die Umwandlung vorhandener Dateien bekommt einen eigenen Befehl nach dem
Vorbild von `config-convert`, das Dateien des ursprünglichen Projekts
umwandelt. Die Änderung steht in den Release Notes. Die Erwartungen an den
Leser stehen in `internal/config/testdata/documents.json`.

- Alle Änderungen an `main` müssen über einen Pull Request erfolgen.
- Die vorgeschriebenen GitHub-Actions-Prüfungen müssen erfolgreich sein.
- Der Code Owner `@tboock` muss die Änderung freigeben.
- Neue Commits nach einer Freigabe machen eine erneute Prüfung erforderlich.
- Nur der Repository-Administrator führt den Merge aus.
- Force-Pushes und das Löschen von `main` sind nicht erlaubt.

Eine Freigabe oder ein Merge ist nicht garantiert. Änderungen können zur
Überarbeitung zurückgegeben oder abgelehnt werden, wenn sie nicht zum
Projektumfang, zur Wartbarkeit, zu den Geofox-Bedingungen oder zu den
unterstützten Geräten und Installationswegen passen.
