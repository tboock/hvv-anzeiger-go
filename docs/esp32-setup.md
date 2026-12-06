# ESP32 mit ESPHome einrichten und flashen

Mit dieser Anleitung bringst du ein CYD mit eingebautem Bildschirm per USB
zum Laufen. Es holt die Abfahrten direkt von Geofox. Das Backend im Container
ist dafür nicht erforderlich. Home Assistant ist optional.

## Schnellstart für Windows: CYD einrichten und flashen

Dieser Ablauf ist für das **2,8-Zoll-CYD ESP32-2432S028 mit 320×240 Pixeln im
Querformat**, einschließlich der abgebildeten Dual-USB-Revision.
Es verwendet `hvv-cyd` mit dem ILI9342-Profil und standardmäßiger 90°-Drehung
im Querformat.
Eine automatische Erkennung des Controllers ist bei diesen Boards nicht
zuverlässig. Für andere Displayrevisionen siehe
[Displayrevision und Pinbelegung](#hardware-displayrevision-und-pinbelegung).

### 1. Voraussetzungen und Projektdateien

1. Lege dein CYD, ein USB-Datenkabel, den Namen und das Passwort deines
   2,4-GHz-WLANs und deinen Geofox-Zugang bereit. Das USB-Kabel muss Daten
   übertragen können. Bei einem reinen Ladekabel taucht später kein Anschluss
   zur Auswahl auf. [Geofox-Zugang beantragen](../README.md#geofox-zugang-beantragen)
2. Installiere [Git für Windows](https://git-scm.com/download/win) und
   [Python 3.12](https://www.python.org/downloads/windows/). Lass den
   Python Launcher bei der Installation ausgewählt.
3. Öffne das Windows-Startmenü, tippe **PowerShell** und öffne
   **Windows PowerShell**. Kopiere die nächsten vier Zeilen nacheinander hinein
   und drücke nach jeder Zeile die Eingabetaste.

```powershell
py -3.12 --version
git --version
git clone https://github.com/tboock/hvv-anzeiger-go.git
cd hvv-anzeiger-go
```

Die erste Zeile sollte eine Versionsnummer wie **Python 3.12.10** anzeigen.
Wenn `py` oder `git` unbekannt ist, schließe PowerShell nach der Installation
und öffne sie erneut. Fehlt Python 3.12 weiterhin, ergänze die Version samt
Launcher. Schlägt das Klonen fehl, prüfe die Internetverbindung und warte
mit `cd hvv-anzeiger-go`, bis der Download abgeschlossen ist.
Nach der letzten Zeile endet die Eingabeaufforderung auf `hvv-anzeiger-go>`.
Ist der Projektordner bereits vorhanden, öffne ihn im Explorer, tippe
`powershell` in die Adressleiste und drücke die Eingabetaste. Ein vorhandenes
lokales Profil lässt das Setup-Skript unverändert.

### 2. Profil, Zugangsdaten und Haltestellen

Kopiere diese Zeile in dasselbe PowerShell-Fenster und drücke die Eingabetaste:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\setup-esphome.ps1 -Profile hvv-cyd
```

Gib bei der Abfrage den WLAN-Namen, das WLAN-Passwort sowie deine Geofox
Application-ID und dein Geofox-Passwort ein. Drücke nach jeder Eingabe die
Eingabetaste. Bei der Passworteingabe bleiben auch die Platzhalterzeichen
unsichtbar. Gib beide Passwörter ohne zusätzliche Anführungszeichen ein.

Warte auf **Konfiguration geprüft.** Das Skript speichert die Einstellungen im
Projektordner unter `esphome`. Lass für den ersten Test die mitgelieferten
Haltestellen stehen. Damit kannst du zuerst WLAN, Geofox-Zugang und Display
prüfen. Nach dem Test kannst du [eigene Haltestellen eintragen](esp32-stations.md).

Wenn der Setup-Befehl nicht startet, prüfe zuerst den
[Projektpfad und die PowerShell-Fehlermeldung](#wenn-der-setup-befehl-nicht-startet).
Bei ungültigen Geofox-Werten setze das betroffene Feld in `esphome/secrets.yaml`
auf `'""'` und starte das Setup erneut. WLAN-Daten kannst du in derselben Datei
ändern. Die Änderung gilt nach dem nächsten Flash.

Linux, macOS und bereits installierte ESPHome-Geräteverwaltungen folgen der
[manuellen Einrichtung](#manuelle-installation-oder-esphome-device-builder).

### 3. Validieren, bauen und übertragen

1. Verbinde das CYD mit einem USB-Datenkabel mit deinem Computer. Hat das
   Gerät zwei USB-Buchsen, verwende eine davon.
2. Kopiere den Befehl in dasselbe PowerShell-Fenster und drücke die Eingabetaste.
   Beim ersten Mal kann der Bau einige Minuten dauern.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\setup-esphome.ps1 -Profile hvv-cyd -Flash
```

3. Wähle bei der Abfrage den USB-Anschluss des CYD. Windows zeigt ihn als
   **COM** mit einer Nummer an, zum Beispiel **COM3**. Wenn du mehrere siehst,
   ziehe das CYD ab und prüfe, welcher Anschluss im Geräte-Manager
   verschwindet. Stecke das Gerät wieder ein und wähle diesen Anschluss.
4. Warte auf die Meldung zum erfolgreichen Upload. Anschließend startet das
   CYD mit der neuen Gerätesoftware. Dieser Vorgang heißt **Flashen**.

Wenn kein COM-Port angeboten wird, versuche ein anderes USB-Datenkabel und
prüfe im Geräte-Manager, ob ein USB-Seriell-Treiber für den Chip deiner
Board-Revision fehlt. Bei einem belegten COM-Port schließe serielle Monitore.
Wenn der Anschluss erkannt wird, der Verbindungsaufbau aber scheitert, nutze
den Flash-Modus nach Anleitung deiner Board-Revision. Bei einem Buildfehler
führe das Setup zunächst ohne `-Flash` aus. Prüfe danach freien Speicher,
Internetzugang für die Downloads und den [ESP-IDF-Pfad](#wenn-der-setup-befehl-nicht-startet).
Du kannst dieselbe Befehlszeile später für Updates per USB benutzen. Für
drahtlose Updates füge `-Device hvv-cyd.local` am Ende an. Wenn der Name
nicht funktioniert, verwende die IP-Adresse, die dein Router beim CYD anzeigt.

### 4. Funktion am Gerät prüfen

Warte, bis das Display die aktuelle Uhrzeit und die ersten Abfahrten zeigt.
Dann ist die Grundinstallation fertig. Wenn etwas fehlt oder du die Verbindung
prüfen möchtest, kopiere diesen Befehl in dasselbe PowerShell-Fenster:

```powershell
.\.venv-esphome\Scripts\python.exe -m esphome logs .\esphome\hvv-cyd.local.yaml --device hvv-cyd.local
```

Wenn die Verbindung steht, zeigt ESPHome laufende Meldungen vom Gerät an.
Suche nach **Backendstatus** und **ok** sowie nach **Abfahrt 1** mit einer
Verbindung. Sind zur Testzeit keine passenden Abfahrten vorhanden, kann der
Status trotzdem **ok** sein. Drücke **Strg+C**, um die Meldungen zu schließen.
Auf Linux oder macOS lautet der Befehl in der aktivierten Umgebung
`esphome logs esphome/hvv-cyd.local.yaml --device hvv-cyd.local`.

| Symptom | Prüfung |
|---|---|
| Geofox meldet HTTP 401 | Geofox-Benutzername und Passwort lokal prüfen, korrigieren und erneut bauen und übertragen. |
| Geofox meldet HTTP 400 | Stations-IDs und Konfiguration prüfen. Auch falsch übernommene Zugangsdaten oder ein fehlerhafter HMAC-Header können je nach Geofox-Antwort mit 400 auffallen. |
| Bildschirm bleibt leer oder Farben sind falsch | USB-Stromversorgung und Anzeigeschalter prüfen. Bei funktionierender API die [Displayrevision und Rotation](#hardware-displayrevision-und-pinbelegung) prüfen. |
| Uhrzeit fehlt | WLAN, DNS und SNTP prüfen. Die Firmware startet Geofox-Abfragen erst mit gültiger Uhrzeit. |
| Status `ok`, aber keine Abfahrt | Stations-ID, Linien- und Richtungsfilter nach der Stationsanleitung prüfen. |
| Keine API- oder OTA-Verbindung | Gerätenamen, IP und WLAN prüfen. Bei Bedarf USB-Logs verwenden. Für API-Verbindungen muss der lokale Schlüssel zur installierten Firmware passen. |

### CYD in Home Assistant erkennen

Das Profil `hvv-cyd` veröffentlicht die ESPHome-Native-API mit Verschlüsselung
und mDNS. Home Assistant entdeckt das eingeschaltete CYD unter
**Einstellungen → Geräte & Dienste** und bietet die integrierte ESPHome-
Integration für **HVV-Anzeiger** an. Kopiere den Wert rechts von
`api_encryption_key:` aus der lokalen `esphome/secrets.yaml`, die beim Flashen
verwendet wurde. Füge ihn ohne Anführungszeichen als **Verschlüsselungsschlüssel**
ein. Die Schritte stehen in der
[Home-Assistant-Anleitung](home-assistant.md#esp32cyd-erkennen). Das Profil
`hvv-cyd` genügt für die direkte Verbindung zwischen Home Assistant und CYD.

Fehlt die automatische Erkennung, prüfe im Router, ob das CYD verbunden ist,
und gib seine IP-Adresse in der ESPHome-Integration ein. Prüfe bei einem
Timeout, ob Home Assistant das WLAN des Geräts erreichen kann. Wird der
Schlüssel abgelehnt, verwende den Schlüssel der tatsächlich geflashten Firmware.
`hvv-cyd-ha` bleibt ein separates Profil für Setups mit `sensor.hvv_board`.

### Weitere Profile

| Profil | Zielhardware und Display | Transport |
|---|---|---|
| `hvv-cyd` | Dual-USB-CYD ESP32-2432S028; 2,8 Zoll, 320×240 nativ, ILI9342, Querformat | Eigenständiger Geofox-Backenddienst + Display; HA optional über ESPHome |
| `hvv-cyd-ha` | Dasselbe CYD-Board und Display | HA-Entität `sensor.hvv_board` als Datenquelle |
| `hvv-display` | ESP32 DevKit + externes ILI9341, 320×240 quer | HA-Entität als Datenquelle |
| `hvv-s3-ili9488` | ESP32-S3 DevKit + externes ILI9488, 480×320 quer | HA-Entität als Datenquelle |
| `hvv-direct` | ESP32 DevKit + externes ILI9341 | Direkter HTTPS-Zugriff auf das Backend |
| `hvv-jc3248w535` | Guition JC3248W535: ESP32-S3 mit integriertem 3,5-Zoll-Display, 320×480 nativ, AXS15231B über QSPI; Querformat 480×320 per Software-Rotation | Eigenständig wie `hvv-cyd`: fragt Geofox direkt ab; HA optional über ESPHome |

Für ein anderes Board `-Profile` auf den Profilnamen setzen. Eigene Namen,
Stationsdaten und Pin-Änderungen gehören nur in die zugehörige `*.local.yaml`.
Gemeinsame Dateien in `boards/` und `packages/` nicht editieren. `hvv-cyd`
und `hvv-jc3248w535` verlangen Geofox-Zugangsdaten; `hvv-direct` benötigt
Backend-URL, separaten CYD-Schlüssel und private CA.

### Wenn der Setup-Befehl nicht startet

Prüfe mit `Test-Path .\scripts\setup-esphome.ps1`, ob PowerShell im
Projektordner steht. Bei `False` wechsle in den geklonten Ordner.

Falls Windows meldet, dass das Ausführen von Skripts blockiert ist, den Befehl
genau wie oben mit `powershell -NoProfile -ExecutionPolicy Bypass -File` starten.
Diese Einstellung gilt nur für den gestarteten PowerShell-Prozess und ändert
nicht die Richtlinie für das ganze System.

Der Build verwendet standardmäßig den kurzen ESP-IDF-Pfad `C:\ei`. Wenn dein
Benutzer ihn nicht erstellen darf, lege einen kurzen beschreibbaren lokalen
Ordner an und übergib ihn mit `-EspIdfPrefix 'C:\Users\<Name>\ei'`.

### Manuelle Installation oder ESPHome Device Builder

ESPHome **2026.9.1 oder neuer** verwenden. Unter Linux/macOS lässt sich die
Umgebung so erstellen:

Erstelle bei Bedarf eine Umgebung mit `python3.12 -m venv .venv-esphome`,
aktiviere sie mit `. .venv-esphome/bin/activate` und installiere
`python -m pip install esphome==2026.9.1`. Eine vorhandene kompatible
ESPHome-Umgebung kannst du direkt verwenden.

```sh
test -e esphome/secrets.yaml || cp esphome/secrets.example.yaml esphome/secrets.yaml
test -e esphome/hvv-cyd.local.yaml || cp esphome/hvv-cyd.yaml esphome/hvv-cyd.local.yaml
```

Ergänze WLAN, einen individuellen 32-Byte-Base64-API-Schlüssel aus deinem
Passwortmanager und die beiden Geofox-Literale in `esphome/secrets.yaml`.
Die Felder `geofox_user_cpp` und `geofox_password_cpp` enthalten jeweils ein
C++-Stringliteral mit doppelten Anführungszeichen. YAML hält das Literal in
einfachen Anführungszeichen. Beispiel mit erfundenen Werten:

```yaml
geofox_user_cpp: '"demo-user"'
geofox_password_cpp: '"demo-passwort"'
```

Im Literal werden Backslash und doppeltes Anführungszeichen als `\\` und `\"`
geschrieben. Ein einfaches Anführungszeichen wird für YAML verdoppelt.
Gib dem Windows-Skript die ursprünglichen Werte ohne zusätzliche Anführungszeichen.
Für eine erneute Abfrage setze das betreffende Feld lokal auf `'""'`.
Die Prüfung erkennt fehlende und falsch formatierte Werte vor dem Build.
Ob die Zugangsdaten beim Anbieter gültig sind, zeigt der Funktionscheck am Gerät.

Setze die Stationen im lokalen Profil und führe aus:

```sh
python scripts/check_cyd_secrets.py esphome/hvv-cyd.local.yaml --esphome config
python scripts/check_cyd_secrets.py esphome/hvv-cyd.local.yaml --esphome compile
esphome upload esphome/hvv-cyd.local.yaml
```

Für OTA an den letzten Befehl `--device hvv-cyd.local` oder die Geräte-IP
anhängen. Prüfe nach dem Upload die API und die Abfahrten wie oben.

Für das [Guition JC3248W535](#guition-jc3248w535) gelten dieselben Schritte
mit `hvv-jc3248w535` statt `hvv-cyd`, also mit
`esphome/hvv-jc3248w535.local.yaml` und für OTA
`--device hvv-jc3248w535.local`. Die erste Installation muss per USB
erfolgen, weil das Profil die Partitionen für 16 MB Flash anlegt.

Für `hvv-direct` `backend_url` auf die HTTPS-Adresse des Backends mit dem Pfad
`/api/esphome` setzen und den zufälligen CYD-Schlüssel aus der
Backend-Weboberfläche als `Bearer <Schlüssel>` in `backend_authorization`
eintragen. `backend-ca.pem` muss das Zertifikat enthalten, dem der ESP32
vertrauen soll. Details stehen unter
[Direkter HTTPS-Transport zum Backend](#direkter-https-transport-zum-backend). Die Profile `hvv-cyd` und `hvv-cyd-ha` benötigen
diese Werte nicht. Das Profil `hvv-cyd` fragt Geofox direkt ab und hält seine
Geofox-Zugangsdaten lokal.

Die Profile `hvv-cyd` und `hvv-jc3248w535` schicken die Geofox-Anfrage in
einem eigenen Task (`hvv_fetch.h`, ESP-IDF-HTTP-Client). Anzeige und
Touchscreen laufen währenddessen weiter. Der Server wird wie bisher über das
Zertifikatspaket von ESP-IDF geprüft, Weiterleitungen folgt das Board nicht,
und eine Antwort darf höchstens 32 KiB groß sein. Nach dem Start wartet die
erste Abfrage, bis das WLAN verbunden ist, und folgt dann sofort; ohne dieses
Warten schlug sie fehl, wenn die Uhr nach einem Neustart schon lief. Fällt das
WLAN später aus, zählt das als fehlgeschlagene Abfrage. Auf dem JC3248W535 ist
die Abfrage im Hintergrund am Gerät geprüft, beim `hvv-cyd` nur gebaut.

Im ESPHome Device Builder kopierst du den kompletten Ordner `esphome/` in den
Konfigurationsordner, einschließlich `hvv_board.h`, `hvv_geofox.h`, `hvv_linestyle.h`, `hvv_fetch.h`, `boards/`, `packages/` und `fonts/`.
Die Header müssen neben den Profil-YAML-Dateien liegen. Geheime Werte aus
`secrets.example.yaml` in eine eigene `secrets.yaml` übernehmen; vorhandene
Geheimnisse zusammenführen statt überschreiben. Das Format der Zugangsdaten vorab mit `python scripts/check_cyd_secrets.py <Pfad-zur-Profil-YAML>` aus einer ESPHome-Umgebung prüfen. Anschließend über den Builder per USB installieren.

## Hardware, Displayrevision und Pinbelegung

Das CYD-Profil verwendet ILI9342 und 320×240 Pixel im Querformat (90° Rotation).
Der resistive Touchscreen wird nicht verwendet; die Abfahrtsanzeige läuft als
reine Anzeige. SPI-Pins und Hintergrundbeleuchtung sind im Hardwareprofil gesetzt.

Eine zuverlässige automatische Erkennung des Displaycontrollers ist nicht
konfiguriert: ESPHome wählt die Controller-Initialisierung beim Firmware-Build,
und Produktname sowie Platinenaufdruck unterscheiden die Displayrevisionen
nicht eindeutig. Das Standardprofil zielt auf die hier getestete Dual-USB-
Revision mit ILI9342 und `display_rotation: '90'`. Für die ILI9341-Revision
oder die Dual-USB-Revision mit ST7789V muss `display_model` in der eigenen
`*.local.yaml` auf `ILI9341` beziehungsweise `ESP32-2432S028-7789` gesetzt
werden; die Ausrichtung ist am konkreten Modul zu prüfen. Bei
abweichenden Farben kann `display_color_order` auf `bgr` geändert werden.
Änderungen nur in der eigenen `*.local.yaml` vornehmen.

Für den generischen ESP32 gelten folgende GPIOs; die Pins stehen als
Substitutionen im Hardwareprofil und können in der Hauptdatei überschrieben werden:

| Signal | ESP32 DevKit | ESP32-S3-Referenz |
|---|---:|---:|
| SCK | 18 | 12 |
| MOSI | 23 | 11 |
| CS | 21 | 10 |
| DC | 27 | 9 |
| RESET | 33 | 8 |
| Backlight PWM | 32 | 7 |

Gemeinsame Masse und 3,3-V-Logik verwenden. Die Versorgungsspannung richtet sich
nach dem Displaymodul; dessen Datenblatt prüfen. Eine nackte LED-Hinterleuchtung
nicht direkt mit einem GPIO versorgen: nur einen geeigneten BL-Steuereingang
oder eine passende Transistorstufe verwenden. Ein Aufsteck-Display mit eigenem
Adapter (HAT) ist nicht automatisch mit diesen Pins kompatibel. MISO ist für
diese Anzeige nicht erforderlich.

Andere SPI-Controller wie ST7789V/ST7796 sind über `display_model`, Rotation,
Pins und gegebenenfalls `dimensions` im Hardwareprofil anpassbar. Andere
ESP32-Familien benötigen das passende `esp32.board` und gültige GPIOs.
Der Renderer verwendet ESPHomes allgemeine Display-Schnittstelle; für RGB,
QSPI oder andere Treiber ein eigenes `boards/`-Profil mit denselben IDs
`hvv_screen` und `hvv_backlight` erstellen. Mindestens 240×135 rechteckige Pixel
sind für das vorhandene Layout sinnvoll; für kleinere/runde Displays ist ein
eigenes Layout nötig.

Die DejaVu-Schriften liegen samt Lizenz im Repository; das Gerät
benötigt dafür im Betrieb keinen Zugriff.

### Guition JC3248W535

Das Profil `hvv-jc3248w535` zielt auf das Guition JC3248W535: ein ESP32-S3 mit
16 MB Flash und 8 MB Octal-PSRAM sowie ein integriertes 3,5-Zoll-IPS-Display
mit 320×480 Pixeln und dem Controller AXS15231B, angeschlossen über QSPI.
Das Hardwareprofil `boards/jc3248w535.yaml` verwendet das Board-Modell
`JC3248W535` des ESPHome-Treibers `mipi_spi`. Es setzt Auflösung, CS-Pin und
Initialisierung des Controllers und verlangt PSRAM; der Bildspeicher liegt
vollständig mit 16 Bit Farbtiefe im PSRAM.

| Signal | GPIO |
|---|---:|
| QSPI CLK | 47 |
| QSPI D0–D3 | 21, 48, 40, 39 |
| Display CS (aus dem ESPHome-Modell) | 45 |
| Backlight PWM | 1 |
| Touch I²C SDA / SCL (zum Wecken) | 4 / 8 |

Der AXS15231B kann die Achsen nicht tauschen. ESPHome dreht das Bild deshalb
per Software ins Querformat (`display_rotation: '90'`). Für eine um 180°
gedrehte Montage `display_rotation: '270'` in der eigenen
`hvv-jc3248w535.local.yaml` setzen. Der kapazitive Touchscreen dient nur
zum Wecken des Displays; Bedienelemente gibt es nicht.

Das Board zeichnet das Layout skaliert: Linienschilder, Schriften und die fünf
Abfahrtszeilen wachsen um den Faktor 4/3 und füllen die 480×320 Pixel. Die
Kopfzeile ist nur 40 Pixel hoch und zeigt statt des Titels „HVV ABFAHRT“ links
ein kleines Zahnrad, das sich während einer Geofox-Abfrage dreht, und rechts
die Uhr. Schlägt eine Abfrage fehl, färbt sich das Zahnrad rot, bis wieder
eine gelingt. Trennlinien stehen nur zwischen den Abfahrten. Am unteren Rand füllt
sich ein 4 Pixel dünner, gedämpfter Ladebalken mit einem Verlauf von
Dunkelblau nach Kobalt in den 15 Sekunden bis zur nächsten Geofox-Abfrage.
Die zusätzliche Breite geht an das Fahrtziel. Statt des
Kürzelschilds steht der volle Name der Haltestelle klein und grau unter dem
Ziel; Ziel und Name werden mit „…“ gekürzt, wenn der Platz nicht reicht. Die
nötigen größeren Schriften bindet `boards/jc3248w535.yaml` über
`packages/fonts-large.yaml` ein.

Das Display leuchtet in der Vorgabe täglich von 06:00 Uhr bis Mitternacht
Ortszeit (`display_off: '00:00'`), auch am Wochenende, und schläft sonst:
Hintergrundbeleuchtung aus, Bild schwarz, keine Geofox-Abfragen. Eine Berührung weckt es; es leuchtet dann bis drei Minuten
nach der letzten Berührung. Beim Aufwachen fragt das Board sofort Geofox ab.
Bis die Antwort da ist, meist nach etwa einer Sekunde, zeigt es den letzten
Stand ohne Warnhinweis, nach mehr als fünf Minuten Schlaf stattdessen „Warte
auf Abfahrtsdaten“. Bleibt die Antwort 15 Sekunden lang aus, erscheinen die
üblichen Hinweise auf veraltete Daten. Solange die Uhrzeit nach dem
Start noch nicht per SNTP gestellt ist, leuchtet das Display. Der Schalter
„Anzeige“ in Home Assistant hat Vorrang: Ist er aus, bleibt das Display auch
nach einer Berührung dunkel. Im Schlaf meldet der Sensor „Abfahrtsdaten
veraltet“ `false`, weil die Daten dann absichtlich nicht erneuert werden.

Tage und Zeiten sind Substitutionen in `boards/jc3248w535.yaml`. Die eigene
`hvv-jc3248w535.local.yaml` überschreibt sie unter `substitutions:`, etwa für
die Werktage von 06:00 bis 09:00 Uhr:

```yaml
substitutions:
  display_days: 'Mo-Fr'
  display_on: '06:00'
  display_off: '09:00'
  display_wake: 5min
```

`display_days` nennt die Tage mit `Mo`, `Di`, `Mi`, `Do`, `Fr`, `Sa` und `So`,
durch Kommas getrennt, jeweils einzeln oder als Bereich: `'Mo-Fr'`,
`'Sa,So'`, `'Mo-Mi,Fr'`. Vorgegeben ist `'Mo-So'`. An den übrigen Tagen
schläft das Display ganztägig und lässt sich ebenso per Berührung wecken.
Feiertage kennt die Firmware nicht; ein Feiertag an einem Werktag zählt als
Werktag.

`display_on` zählt mit, `display_off` nicht. Eine Zeitspanne über Mitternacht
ist erlaubt, etwa von `'22:00'` bis `'02:00'`; sie gehört zu dem Tag, an dem
sie beginnt. Gleiche Zeiten lassen das Display an den gewählten Tagen
ganztägig leuchten. Eine Uhrzeit, die nicht genau `HH:MM` lautet, etwa
`6:00`, oder eine Tagesangabe in anderer Form, etwa `'mo-fr'`, bricht den
Build ab.

Grenzen dieses Profils:

- Den Haltestellennamen liefert nur der eigenständige Weg, bei dem das Board
  Geofox selbst abfragt. Bezieht ein eigenes Profil mit diesem Board die Daten
  vom Backend oder aus Home Assistant, bleibt es beim Kürzelschild.
- Es gibt Berichte, dass einzelne Chargen des AXS15231B Befehle für
  Teilbereiche des Bildes ignorieren. Bildfehler oder ein versetztes Bild nach
  einigen Minuten Laufzeit deuten darauf hin.
- Getestet ist ein Board mit ESP32-S3 (Revision v0.2), 8 MB PSRAM und 16 MB
  Flash: per USB geflasht, Querformat, Farben, Uhr, Abfahrten und ein über
  mehrere Minuten sauberes Bild. Am Display bestätigt sind außerdem das
  skalierte Layout mit Zahnrad und Ladebalken, das rote Zahnrad nach einer
  fehlgeschlagenen Abfrage und die Verspätungsfarben. Am Gerät geprüft sind
  der Zeitplan mit Wecken per Berührung und das Ruhen der Abfragen im Schlaf.
  Noch nicht geprüft sind OTA-Updates, Nachtabschaltung, Dimmen der
  Hintergrundbeleuchtung per Home Assistant und der Dauerbetrieb.

## Darstellung auf dem Display

Bei 320 × 240 Pixeln nutzt die Firmware dieses Layout: Kopfzeile mit lokaler Uhr,
fünf feste Abfahrtszeilen, dieselben Linienfarben und Logoformen, Stationskürzel
und rechts Countdown plus absolute Abfahrtszeit. Profile, die Geofox selbst
abfragen, bestimmen Farbe und Form eines Linienschilds mit denselben Regeln wie
das Backend, zum Beispiel AKN als orangen Kreis und U3 gelb mit schwarzer
Schrift. Die Firmware wertet dabei nur ASCII-Zeichen genau aus; ein Linienname
mit anderen Zeichen, etwa einem Umlaut, kann ein anderes Schild als im Backend
erhalten. Im Modus `departure_time` wird
rechts nur die absolute Zeit dargestellt. Eine Verspätung steckt bereits in der
prognostizierten Abfahrtszeit; es erscheint keine zusätzliche
`+0 min`-/`+N min`-Zeile. Stattdessen färbt sie die Zeiten der Abfahrt, den
Countdown beziehungsweise die Abfahrtszeit und die kleine Uhrzeit darunter:
ab einer Minute Verspätung gelb, ab fünf Minuten rot. Kürzere Verspätungen und
verfrühte Abfahrten bleiben weiß. Das gilt für alle Profile. Ausfälle bleiben
rot mit `AUS` markiert.

Die Schriften werden aus `fonts/` eingebunden. Diesen Ordner auch bei manuellen
Updates im Device Builder übernehmen. Nachtabschaltung, Display-Schalter und
Warnungen bei veralteten oder abgelaufenen Daten bleiben erhalten.

Die Darstellung wird automatisch auf dem Host geprüft: Der Renderer aus
`esphome/hvv_board.h` läuft als natives Programm, und seine Zeichenoperationen
werden mit eingecheckten Sollwerten verglichen (siehe
[Lokale Prüfung](../CONTRIBUTING.md#lokale-prüfung)). Das ist keine
LCD-Emulation. Schrift-Antialiasing, Displayfarben, SPI-Übertragung,
Panelrevision, OTA-Platz und Heap müssen mit der gebauten Firmware am Gerät
geprüft werden. Skaliert zeichnet nur das Profil `hvv-jc3248w535`; bei anderen
Auflösungen als 320×240, auch bei `hvv-s3-ili9488`, bleiben die festen Zeilen
erhalten und die Darstellung wird nicht skaliert.

## Laufendes CYD konfigurieren

1. Sichere `esphome/hvv-cyd.local.yaml` und `esphome/secrets.yaml` privat.
2. Ändere [Haltestellen, Linien und Richtungen](esp32-stations.md) in
   `esphome/hvv-cyd.local.yaml` unter `hvv_stations_json`. Dort kannst du auch
   [Displaymodell und Rotation](#hardware-displayrevision-und-pinbelegung)
   anpassen. WLAN- und Geofox-Zugangsdaten stehen in `esphome/secrets.yaml`.
3. Validiere das lokale Profil, baue die Firmware und übertrage sie wie beim
   [Flashen unter Windows](#3-validieren-bauen-und-übertragen) oder bei der
   [manuellen Einrichtung](#manuelle-installation-oder-esphome-device-builder).
   Nutze USB, wenn das CYD für ein WLAN-Update nicht erreichbar ist.
4. Prüfe am Display und über die [ESPHome-API](#4-funktion-am-gerät-prüfen),
   ob die gewünschten Abfahrten erscheinen.

## Firmware aktualisieren

### ESPHome Device Builder

Im Device Builder `hvv_board.h`, `hvv_geofox.h`, `hvv_linestyle.h`, `hvv_fetch.h`, `boards/`, `packages/` und `fonts/` aus dem aktualisierten
Repository übernehmen. Eigene Haupt-YAML, `secrets.yaml`, Gerätename, GPIOs und
API-Schlüssel erhalten. Versionshinweise auf Änderungen am Beispielprofil prüfen.
Das Profil validieren und über **Installieren → Drahtlos** neu bauen und übertragen.
Falls der Builder die benötigte ESPHome-Version noch nicht unterstützt, zuerst
den Builder aktualisieren. Bei nicht erreichbarem Gerät per USB flashen.

### ESPHome über die Kommandozeile

Sichere `esphome/hvv-cyd.local.yaml` und `esphome/secrets.yaml` privat
und führe im Repository aus:

```sh
git status --short
git switch main
git pull --ff-only origin main
```

Wenn Git lokale Änderungen oder abweichende Commits meldet, sichere und kläre
diese vor dem Update. Die ignorierten lokalen Profile und Secrets bleiben
erhalten. Vergleiche bei neuen Profiloptionen deine lokale YAML mit dem
aktualisierten Beispiel. Prüfe unter Linux/macOS auch die ESPHome-Version
und wiederhole den [Validierungs- und Buildablauf](#manuelle-installation-oder-esphome-device-builder).

Unter Windows aktualisierst du die Firmware über das Setup-Skript:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\setup-esphome.ps1 -Profile hvv-cyd -Flash -Device hvv-cyd.local
```

Verwende bei einem eigenen Gerätenamen dessen `.local`-Adresse oder die IP
aus dem Router. Scheitert OTA, verbinde das Gerät per USB und führe denselben
Befehl ohne `-Device` aus. Bei einer Regression kannst du den vorherigen
Repository-Stand zusammen mit dem gesicherten lokalen Profil neu bauen
und per USB übertragen.

### Nach jedem Update prüfen

1. ESPHome-API verbunden, `Backendstatus` ist `ok` und bei passenden Verbindungen sind Abfahrtssensoren befüllt.
2. Auf dem Display die eigenen Linien, Ziele und Labels sowie aktuelle Abfahrtszeiten.
3. Helligkeit, Anzeigeschalter und Rückkehr aus dem Nachtmodus.
4. Bei Verbindungsausfall Warnung und Ablauf alter Daten; nach Wiederverbindung
   erneute Aktualisierung. Das ist ein Test am realen Aufbau und wird durch
   einen erfolgreichen Compilerlauf nicht ersetzt.

## Direkter HTTPS-Transport zum Backend

Nur das generische Profil `hvv-direct.yaml` fragt das separate
[Backend im Container](container.md) per HTTPS ab. Das Standardprofil
`hvv-cyd.yaml` nutzt diesen Transport nicht.

`backend_url` ist die HTTPS-Adresse des Backends mit dem Pfad `/api/esphome`,
`backend_authorization` lautet `Bearer <zufälliger CYD-Schlüssel>`. Der
Hostname muss im Zertifikat stehen und für den ESP32 auflösbar sein. Welches
Zertifikat als `backend-ca.pem` neben die Haupt-YAML gehört, hängt von der
[Betriebsart des Backends](container.md) ab:

- **HTTPS über Traefik:** Die Adresse ist
  `https://<dein Hostname>/api/esphome`. `backend-ca.pem` muss das
  Stammzertifikat enthalten, auf das die Kette des Zertifikats zurückgeht, bei
  Let's Encrypt also
  [ISRG Root X1 oder X2](https://letsencrypt.org/certificates/). Das
  Serverzertifikat selbst taugt nicht: Es wechselt bei jeder Erneuerung. Lege
  die Datei an, bevor du das Windows-Setup-Skript startest; das Skript lädt
  sonst das aktuelle Serverzertifikat.
- **Host-Netzwerk mit eigenem Zertifikat:** Die Adresse ist
  `https://<dein Hostname>:8080/api/esphome`. `backend-ca.pem` ist das
  Zertifikat des Backends oder das seiner Zertifizierungsstelle. Das
  Windows-Setup-Skript fragt für `hvv-direct` die Backend-Adresse ab, solange
  in `secrets.yaml` noch der Platzhalter `hvv.example.com` steht, lädt das
  Zertifikat und zeigt dessen SHA-256-Fingerabdruck. Vergleiche ihn auf dem
  Rechner des Backends mit
  `openssl x509 -in data/tls.crt -noout -fingerprint -sha256`; die
  Doppelpunkte in dieser Ausgabe gehören nicht zum Wert.

Den Schlüssel zeigt die
Weboberfläche des Backends unter **Einstellungen**; im Container gibt ihn auch
`hvv-anzeiger init --show_device_token` aus. Ohne hinterlegten Schlüssel
beantwortet das Backend `/api/esphome` mit HTTP 401. Der Schlüssel ist vom
Webpasswort getrennt und nur für den schreibgeschützten Abfahrtsfeed gültig.
`verify_ssl: true` und `follow_redirects: false` bleiben aktiv.
SNTP synchronisiert hier die Gerätezeit. Die ESPHome-API bleibt für
Diagnose, Helligkeit und Updates verfügbar. Genau einen Transport einbinden.

Dieser Transport ist mit dem Backend dieses Projekts noch nicht an einem ESP32
geprüft, weder mit eigenem Zertifikat noch über Traefik. Das betrifft
insbesondere den TLS-Handshake der Firmware.

## Fehlerverhalten und Prüfung

Der ESP32 nimmt nur Schema 1, höchstens fünf Zeilen und maximal 8 KiB JSON an.
Zeilen werden gemeinsam übernommen; unvollständige oder wiederholte Snapshots
verlängern die Gültigkeit nicht. Bei älteren API-Daten sinkt die verbleibende
Gültigkeitsfrist trotz erfolgreicher HTTPS-Abfrage weiter. Nach deren Ablauf
verschwinden die Zeilen. Eine einzelne Freigabe ist auf 24 Stunden begrenzt;
normal ist `api.max_stale_age_minutes` (standardmäßig fünf Minuten).
Nach 45 Sekunden ohne neuen Snapshot erscheint ein Verbindungswarnhinweis.
Systemzeit und Daten werden nach einem Neustart neu bezogen; ohne gültige
Systemzeit erscheinen keine Abfahrten. Bei einem Neustart werden keine alten
Snapshots aus dem Flash geladen.

Nacht-Snapshots gelten 60 Sekunden. Bei Verbindungsausfall während der Nacht
wechselt das Gerät danach zu einer sichtbaren Fehlermeldung. Damit bleibt ein
ausgefallener Datenweg nicht unbemerkt hinter einer dauerhaft schwarzen Anzeige.
Ein ausgeschalteter Anzeigeschalter bleibt davon unabhängig ausgeschaltet.

Vor dem produktiven Einsatz am konkreten Gerät prüfen:

1. Farben, Rotation, Text, alle fünf Zeilen und Helligkeitssteuerung.
2. HA/Backend/WLAN getrennt unterbrechen: Warnung, Ablauf, Wiederverbindung.
3. Neustart von ESP32 und HA: keine Wiederverwendung abgelaufener Daten.
4. Zeitdarstellung, Stationslabels, reale Verspätung und `AUS`.
5. Nachtbeginn/-ende und Rückkehr nach einer Nacht ohne Verbindung.

Die CI prüft die Protokoll- und Darstellungslogik der Firmware auf dem Host,
validiert alle sechs ESPHome-Profile und baut ihre Firmware. Das ersetzt keinen
Flash- und Sichttest des tatsächlich verwendeten Displays.

Offizielle Referenzen: [Compose env_file](https://docs.docker.com/reference/compose-file/services/#env_file),
[HA REST-Sensor](https://www.home-assistant.io/integrations/sensor.rest/),
[ESPHome HA-Textsensor](https://esphome.io/components/text_sensor/homeassistant/),
[MIPI-SPI-Displaytreiber](https://esphome.io/components/display/mipi_spi/),
[HTTP Request](https://esphome.io/components/http_request/).
