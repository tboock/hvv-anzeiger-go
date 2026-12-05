# Home Assistant anbinden

Home Assistant kann die Abfahrten auf zwei voneinander unabhängigen Wegen
erhalten:

- **Vom Backend.** Die HVV-Integration aus diesem Repository oder das
  REST-Paket fragt die Schnittstelle des Backends ab. Das Backend muss dafür
  laufen und für Home Assistant erreichbar sein; siehe
  [Backend im Container betreiben](container.md).
- **Von einem ESP32.** Ein eigenständiges CYD fragt Geofox selbst ab, und Home
  Assistant erkennt es über die eingebaute ESPHome-Integration. Dafür braucht
  es weder das Backend noch die HVV-Integration. Setup, Haltestellenänderung
  und Flashen stehen unter [ESP32/CYD](esp32-setup.md) und
  [CYD-Haltestellen ändern](esp32-stations.md).

## Adresse des Backends

Unter welcher Adresse Home Assistant das Backend erreicht, hängt von dessen
[Betriebsart](container.md) ab:

| Betriebsart des Backends | Adresse für Home Assistant | Erkennung |
|---|---|---|
| HTTPS über Traefik | `https://<dein Hostname>` | Adresse von Hand eintragen |
| Host-Netzwerk mit eigenem Zertifikat | `https://<dein Hostname>:8080` | automatisch über mDNS |
| Nur auf dem Rechner des Backends | `http://127.0.0.1:8080`, falls Home Assistant auf demselben Rechner im Netz des Hosts läuft | Adresse von Hand eintragen |

Die HVV-Integration nimmt unverschlüsseltes HTTP nur für Adressen des eigenen
Rechners an. Läuft Home Assistant in einem Container neben dem Backend, führt
der Weg deshalb über Traefik und HTTPS.

Home Assistant prüft das Zertifikat. Es muss den Hostnamen auflösen können und
der ausstellenden Zertifizierungsstelle vertrauen; bei einem Zertifikat von
Let's Encrypt ist das ohne weiteres Zutun der Fall. Lass die Prüfung
eingeschaltet. Das Webpasswort brauchst du in Home Assistant im Klartext;
bewahre es dort wie jedes andere Geheimnis auf.

Solange das Erstpasswort des Backends nicht geändert ist, leitet das Backend
jede Abfrage zur Passwortänderung um, und die Einrichtung in Home Assistant
schlägt fehl. Ändere das Passwort deshalb zuerst in der Weboberfläche.

Richte nur einen der beiden folgenden Wege ein; mit beiden erscheinen die
Abfahrten doppelt.

## HVV-Integration einrichten

Die Integration liegt im Verzeichnis `custom_components/hvv_anzeiger`.

1. Das Verzeichnis `hvv_anzeiger` nach
   `/config/custom_components/hvv_anzeiger` kopieren und Home Assistant neu
   starten.
2. **Einstellungen → Geräte & Dienste** öffnen. Läuft das Backend im
   Host-Netzwerk, erscheint es dort als entdecktes Gerät. Sonst
   **Integration hinzufügen** wählen und **HVV-Anzeiger** suchen.
3. Die Adresse des Backends prüfen oder eintragen und das eigene Webpasswort
   eingeben. Der Benutzername ist `hvv-anzeiger`.

Die Integration prüft beim Einrichten die Schnittstelle und das Zertifikat.
Ein `.local`-Name aus der mDNS-Erkennung passt meist nicht zu einem öffentlich
ausgestellten Zertifikat; trage dann den Namen aus dem Zertifikat ein.

Fehlt der Eintrag in der Integrationsliste, prüfe den Kopierpfad und das
Protokoll von Home Assistant nach dem Neustart. Bei HTTP 401 prüfe das
Webpasswort, bei einem Zertifikatsfehler den Hostnamen und das Vertrauen in
die Zertifizierungsstelle.

Die Integration legt das Gerät **HVV-Anzeiger** mit
`sensor.hvv_anzeiger_abfahrtsanzeige` an. Der Zustand ist `ok`, `stale`,
`expired`, `unavailable` oder `night`; Abfahrten und das begrenzte
`display_payload` liegen als Attribute vor. Die Abfrage läuft alle
15 Sekunden.

Die Erkennung durch eine laufende Home-Assistant-Instanz ist noch nicht
geprüft. Die mDNS-Ankündigung wurde bisher nur mit `dns-sd` unter macOS
beobachtet.

## ESP32/CYD erkennen

1. Öffne **Einstellungen → Geräte & Dienste** und wähle beim erkannten
   ESPHome-Gerät **HVV-Anzeiger** die angebotene Einrichtung. Falls es fehlt,
   füge **ESPHome** hinzu und gib die lokale IP-Adresse des CYD ein.
2. Öffne auf dem Rechner, mit dem du das CYD geflasht hast, die lokale Datei
   `esphome/secrets.yaml`. Kopiere nur den Wert rechts von
   `api_encryption_key:`, ohne Anführungszeichen.
3. Füge den Wert im ESPHome-Dialog in das Feld für den
   **Verschlüsselungsschlüssel** ein und schließe die Einrichtung ab.
   Home Assistant erkennt das Gerät im lokalen Netz. Der Schlüssel
   authentifiziert und verschlüsselt die Verbindung.

Unter **HVV-Anzeiger** findest du die Abfahrten und den Sensor
**Abfahrtsdaten veraltet**. Der Sensor zeigt bei aktuellen Daten `false` und
bei einem Datenproblem `true`. Nach einem Firmware-Update müssen bestehende
Automationen auf die neue `sensor.*`-Entität und die Zustände `"true"` bzw.
`"false"` umgestellt werden. Falls Home Assistant noch einen früheren
Gerätenamen anzeigt, kannst du das Gerät dort in **HVV-Anzeiger** umbenennen.

Die Stationen dafür stehen in der [CYD-Haltestellenanleitung](esp32-stations.md).

## Alternative: YAML-Paket und REST-Sensor

In `configuration.yaml` Pakete aktivieren, bestehende `homeassistant:`-Einträge
dabei zusammenführen:

```yaml
homeassistant:
  packages: !include_dir_named packages
```

`home-assistant/hvv.yaml` nach `/config/packages/hvv.yaml` kopieren.
Die Werte aus `home-assistant/secrets.example.yaml` in `/config/secrets.yaml`
übernehmen und ersetzen. `hvv_smart_home_url` muss auf
`<Adresse des Backends>/api/smart-home` zeigen, zum Beispiel
`https://hvv.example.com/api/smart-home`. Benutzername ist `hvv-anzeiger`.
Für die Backend-Diagnose zusätzlich `hvv_health_url` auf
`<Adresse des Backends>/api/diagnostics` setzen; auch bei einem Update beide
URL-Secrets und das vorhandene Webpasswort übernehmen.
TLS-Prüfung eingeschaltet lassen; bei eigener CA deren Vertrauenskette auf dem
HA-System einrichten. Konfiguration prüfen und HA neu starten. Bei einem YAML-Fehler prüfe die
Einrückung und die Namen in `secrets.yaml`. Ist der Sensor nach dem Neustart
`unavailable`, prüfe die HA-Logs, Erreichbarkeit, Webpasswort und Zertifikat
des Backends.

Erwartete Entität: `sensor.hvv_board`, Zustand `ok`, `stale`, `expired`,
`unavailable` oder `night`. Bei Namenskollision den tatsächlich vergebenen
Entity-Namen in den Vorlagen, Recorder-Ausschlüssen und ESPHome-Substitutionen
anpassen. Abfahrten und `display_payload` sind Attribute, weil ein HA-Zustand
auf 255 Zeichen begrenzt ist. Der vollständige Datensatz wird nicht im Recorder
gespeichert. `home-assistant/dashboard.yaml` ist eine optionale Dashboardkarte.

Das Paket ergänzt `sensor.hvv_diagnostics` und
`binary_sensor.hvv_backend_problem`. Der Zustand von `sensor.hvv_diagnostics`
ist der Status des Backends: `healthy`, `degraded` oder `unavailable`. Die
Attribute enthalten die übrigen Statusfelder, zum Beispiel `error_kind`,
`consecutive_failures`, `last_successful_fetch` und `rate_limit_active`. Die
Bedeutung der Felder und der drei Zustände steht unter
[Gesundheit und Monitoring](health-monitoring.md).
`binary_sensor.hvv_backend_problem` ist an, sobald der Status nicht `healthy`
ist. Der Zustand `unavailable` kann zweierlei bedeuten: Das Backend meldet
sich selbst als nicht funktionsfähig, oder Home Assistant erreicht es nicht.
In beiden Fällen ist der Problemsensor an.

Die REST-Diagnose löst keinen Geofox-Abruf aus; sie liest nur den Zustand des
Backends. `/api/diagnostics` liefert auch bei einem Problem HTTP 200, damit
Home Assistant die Attribute auswerten kann. Authentifizierung, TLS-Prüfung und
Rate-Limit gelten wie für `/api/health`, das mit HTTP 200, 503 oder 500
antwortet.

Die REST-Abfrage läuft alle 15 Sekunden. Ihr Timeout ist 30 Sekunden: Ein
erster Abruf kann mehrere Geofox-Aufrufe zur Haltestellenauflösung benötigen.
Bei sehr vielen Haltestellen können ein größerer Timeout und ein passender
Abfrageabstand nötig sein. Der Cache des Backends verhindert zusätzliche
Geofox-Abfragen, wenn mehrere Abnehmer dasselbe Backend abfragen.

## Aktualisieren

Aktualisiere zuerst das [Backend](container.md#aktualisieren) und prüfe, ob
seine Schnittstelle antwortet. Danach aktualisierst du die verwendete
Anbindung in Home Assistant. Bei einem eigenständigen CYD aktualisierst du die
Firmware per ESPHome.

### Native HVV-Integration aktualisieren

Sichere `/config/custom_components/hvv_anzeiger` und kopiere den aktuellen
Ordner `custom_components/hvv_anzeiger` vollständig aus dem Repository nach
`/config/custom_components/`. Starte Home Assistant neu und prüfe die
Entität **Abfahrtsanzeige**. Bei einem Ladefehler prüfe die HA-Logs und ob
`manifest.json` direkt im Integrationsordner liegt. Bleibt die Integration
fehlerhaft, spiele den gesicherten Ordner zurück und starte HA erneut.

### Home-Assistant-Paket aktualisieren

Neue Versionen von `home-assistant/hvv.yaml` mit der eigenen Paketdatei vergleichen,
eigene Entity-Namen und Einstellungen beibehalten und nur die benötigte Paketdatei
übernehmen. HA-Konfiguration prüfen und Home Assistant neu starten. Die
`secrets.yaml` nicht durch die Beispieldatei ersetzen.

### Integrierte ESPHome-Anbindung aktualisieren

Die ESPHome-Integration wird über das reguläre Home-Assistant-Update gepflegt.
Aktualisiere die Gerätesoftware über die
[ESP32-Updateanleitung](esp32-setup.md#firmware-aktualisieren). Prüfe anschließend
**Backendstatus** und die Abfahrtssensoren in Home Assistant. Ist das Gerät
nicht erreichbar, prüfe zuerst IP und API-Verbindung wie bei der
[Einrichtung](esp32-setup.md#cyd-in-home-assistant-erkennen).
