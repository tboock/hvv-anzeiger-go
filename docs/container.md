# Backend im Container betreiben

Das Backend ist ein einzelnes Programm, `hvv-anzeiger`. Es ruft Geofox ab,
zeigt die Abfahrten im Browser und stellt sie Home Assistant und den
ESP32-Profilen bereit, die ihre Daten über Home Assistant oder per HTTPS
beziehen. Ein eigenständiges CYD braucht kein Backend; siehe
[ESP32 einrichten](esp32-setup.md).

Das Repository bringt ein `Dockerfile` und drei Compose-Dateien mit:

| Betriebsart | Dateien | Adresse | Verschlüsselung |
|---|---|---|---|
| [Nur auf diesem Rechner](#einrichten) | `compose.yaml` | `http://127.0.0.1:8080` | keine; der Port ist nur lokal erreichbar |
| [HTTPS über Traefik](#https-über-traefik) | `compose.yaml` und `compose.traefik.yaml` | `https://<dein Hostname>` | Traefik holt und erneuert ein Zertifikat von Let's Encrypt |
| [Host-Netzwerk mit eigenem Zertifikat](#host-netzwerk-mit-eigenem-zertifikat) | `compose.yaml` und `compose.host.yaml` | `https://<dein Hostname>:8080` | das Backend selbst, mit deinem Zertifikat |

Beginne mit der ersten Betriebsart. Die beiden anderen bauen darauf auf und
machen das Backend im Netz erreichbar.

## Voraussetzungen

- Eine Container-Engine mit Compose: Docker Engine oder Docker Desktop,
  [colima](https://github.com/abiosoft/colima) oder
  [Podman](https://podman.io/) mit `podman compose`. Die beiden Zusatzdateien
  brauchen Docker Compose ab Version 2.24; `podman compose` verwendet es,
  wenn es installiert ist.
- Ein [Geofox-Zugang](../README.md#geofox-zugang-beantragen).
- Für die Einrichtung `git` und eine Shell.

Die Befehle in dieser Anleitung beginnen mit `docker compose`. Mit Podman
schreibst du `podman compose`; alles Weitere bleibt gleich. Was je Engine zu
beachten ist, steht unter [Hinweise zu den Engines](#hinweise-zu-den-engines).

## Einrichten

1. Repository klonen und die Geofox-Zugangsdaten eintragen:

   ```sh
   git clone https://github.com/tboock/hvv-anzeiger-go.git
   cd hvv-anzeiger-go
   scripts/configure-credentials.sh
   ```

   Das Skript legt `data/` mit den Rechten `0700` an, fragt Application-ID und
   Passwort ab (das Passwort verdeckt) und schreibt `data/credentials.env` mit
   den Rechten `0600`. Vorhandene vollständige Zugangsdaten bleiben ohne
   `--force` erhalten. Alternativ kopierst du `credentials.example.env` nach
   `data/credentials.env`, ersetzt die beiden Werte direkt hinter dem
   Gleichheitszeichen ohne Anführungszeichen und setzt `chmod 0600`. Git
   ignoriert `data/`.

2. Die Beispielkonfiguration kopieren:

   ```sh
   cp config.example.json data/config.json
   ```

3. Das Verzeichnis dem Benutzer des Containers geben. Der Dienst läuft als
   UID und GID 10001 und schreibt in `data/`, weil Konfiguration, Zugangsdaten
   und Webpasswort über die Weboberfläche geändert werden können.

   - **Docker auf Linux:** `sudo chown -R 10001:10001 data`. Danach liest und
     ändert nur noch dieser Benutzer die Dateien; von Hand geht das mit `sudo`.
   - **Podman ohne Root auf Linux:** kein `chown`. Lege stattdessen `.env`
     neben `compose.yaml` an mit der Zeile
     `HVV_USERNS=keep-id:uid=10001,gid=10001`. Dein eigener Benutzer erscheint
     dann im Container als UID 10001, und die Dateien bleiben deine.
   - **macOS:** nichts zu tun; die Dateifreigabe der virtuellen Maschine
     ordnet die Dateien zu. Geprüft mit Podman.

4. Image bauen und die Zugangsdatei `data/web.env` anlegen:

   ```sh
   docker compose build
   docker compose run --rm --no-deps hvv init
   ```

   `init` schreibt den Hash des Erstpassworts, die Pflicht zum Passwortwechsel
   und einen zufälligen CYD-Schlüssel. Eine vorhandene Datei wird nur ergänzt;
   ein eigenes Webpasswort und ein vorhandener Schlüssel bleiben erhalten. Mit
   `--show_device_token` gibt der Befehl den CYD-Schlüssel aus. Ihn braucht
   nur das ESP32-Profil `hvv-direct`; er steht später auch in der
   Weboberfläche unter **Einstellungen**.

5. Dienst starten:

   ```sh
   docker compose up -d
   docker compose logs --tail=50 hvv
   ```

6. `http://127.0.0.1:8080/` öffnen, mit Benutzername und Erstpasswort
   `hvv-anzeiger` anmelden und ein eigenes Passwort mit mindestens 12 Zeichen
   setzen. Danach Haltestellen und Linien unter **Einstellungen** speichern.

Der Container läuft mit schreibgeschütztem Root-Dateisystem, ohne
Linux-Capabilities und ohne die Möglichkeit, neue Rechte zu erlangen. Sein
Port ist nur an `127.0.0.1` des Hosts gebunden. Einen anderen Port wählst du
mit `HVV_PORT=<Port>` in `.env`.

In dieser Betriebsart spricht das Backend unverschlüsselt. Das ist vertretbar,
solange der Port den Rechner nicht verlässt. Binde ihn nicht an eine
Netzadresse: Webpasswort und CYD-Schlüssel gingen sonst im Klartext über das
Netz. Für den Zugriff aus dem Netz gibt es die beiden folgenden Betriebsarten.

## HTTPS über Traefik

`compose.traefik.yaml` stellt [Traefik](https://traefik.io/traefik/) als
Reverse-Proxy vor das Backend. Traefik nimmt HTTPS auf Port 443 an, leitet
Port 80 dorthin um und besorgt das Zertifikat selbst bei Let's Encrypt. Es
weist dabei über einen DNS-Eintrag nach, dass dir die Domain gehört
(DNS-Challenge). Der Rechner muss dafür nicht aus dem Internet erreichbar
sein. Das Backend selbst ist in dieser Betriebsart nur noch für Traefik
erreichbar.

Du brauchst:

- eine eigene Domain, deren DNS bei einem Anbieter liegt, den Traefik
  unterstützt. Die Datei ist für Cloudflare vorbereitet.
- einen DNS-Eintrag für den Hostnamen des Backends, zum Beispiel
  `hvv.example.com`, der auf den Rechner mit Traefik zeigt. Eine Adresse aus
  deinem Heimnetz genügt.
- ein API-Token des DNS-Anbieters. Bei Cloudflare: ein Token mit den
  Berechtigungen **Zone / Zone / Read** und **Zone / DNS / Edit** für die Zone
  der Domain.
- freie Ports 80 und 443 auf dem Rechner.

Einrichten, nachdem die Schritte 1 bis 4 unter [Einrichten](#einrichten)
erledigt sind:

1. Die Vorlage kopieren und ausfüllen:

   ```sh
   cp .env.example .env
   chmod 600 .env
   ```

   | Variable | Bedeutung |
   |---|---|
   | `HVV_HOSTNAME` | Hostname, unter dem das Backend erreichbar ist |
   | `ACME_EMAIL` | Adresse für das Konto bei Let's Encrypt; dorthin gehen Hinweise zum Ablauf |
   | `CF_DNS_API_TOKEN` | API-Token von Cloudflare |
   | `ACME_CA_SERVER` | optional: andere Zertifizierungsstelle, siehe Schritt 2 |
   | `COMPOSE_FILE` | optional: `compose.yaml:compose.traefik.yaml`, dann genügt `docker compose up -d` ohne `-f` |

   Git ignoriert `.env`. `docker compose config` gibt das Token im Klartext
   aus; füge dessen Ausgabe nirgends ein.

2. Für die ersten Versuche die Testumgebung von Let's Encrypt eintragen. Sie
   stellt Zertifikate aus, denen kein Browser vertraut, und hat großzügige
   Grenzen für Fehlversuche:

   ```dotenv
   ACME_CA_SERVER=https://acme-staging-v02.api.letsencrypt.org/directory
   ```

3. Starten und das Protokoll von Traefik ansehen:

   ```sh
   docker compose -f compose.yaml -f compose.traefik.yaml up -d
   docker compose -f compose.yaml -f compose.traefik.yaml logs --tail=50 traefik
   ```

   Nach etwa einer Minute liefert `https://<dein Hostname>/` ein Zertifikat
   der Testumgebung; der Browser warnt davor. Meldet das Protokoll einen
   Fehler, prüfe Token, Zone und DNS-Eintrag.

4. Auf echte Zertifikate umstellen: die Zeile `ACME_CA_SERVER` aus `.env`
   entfernen, das Testzertifikat verwerfen und neu starten. `--volumes`
   entfernt das Volume von Traefik; `data/` ist ein Verzeichnis und bleibt.

   ```sh
   docker compose -f compose.yaml -f compose.traefik.yaml down --volumes
   docker compose -f compose.yaml -f compose.traefik.yaml up -d
   ```

5. `https://<dein Hostname>/` öffnen, anmelden und das Erstpasswort ändern.

Traefik erneuert das Zertifikat selbst. Kontoschlüssel und Zertifikate liegen
im Volume `traefik-certificates`.

Zu beachten:

- Die Route zum Backend steht fest in `compose.traefik.yaml`. Traefik braucht
  deshalb keinen Zugriff auf den Socket der Container-Engine.
- Das Backend sieht jede Anfrage von der Adresse Traefiks. Seine Grenze von
  acht gleichzeitigen Anfragen je Client gilt hinter Traefik deshalb für alle
  Clients zusammen.
- Für einen anderen DNS-Anbieter ersetzt du in `compose.traefik.yaml` den
  Namen hinter `dnschallenge.provider=` und die Variable `CF_DNS_API_TOKEN`
  durch die Angaben aus der
  [Anbieterliste von Traefik](https://doc.traefik.io/traefik/https/acme/#providers).
- Ohne Root dürfen Container Ports unter 1024 meist nicht öffnen. Dann
  entweder die Engine mit Root betreiben oder die Grenze senken, zum Beispiel
  mit `sudo sysctl net.ipv4.ip_unprivileged_port_start=80`.

### Vorhandenes Traefik verwenden

Läuft auf dem Rechner schon ein Traefik, das Container über Labels findet,
brauchst du `compose.traefik.yaml` nicht. Lege stattdessen neben `compose.yaml`
eine Datei `compose.override.yaml` an; Compose liest sie automatisch mit:

```yaml
services:
  hvv:
    ports: !reset []
    networks:
      - default
      - proxy
    labels:
      traefik.enable: "true"
      traefik.docker.network: proxy
      traefik.http.routers.hvv.rule: Host(`hvv.example.com`)
      traefik.http.routers.hvv.entrypoints: websecure
      traefik.http.routers.hvv.tls.certresolver: letsencrypt
      traefik.http.services.hvv.loadbalancer.server.port: "8080"

networks:
  proxy:
    external: true
```

Ersetze `proxy`, `websecure` und `letsencrypt` durch den Namen des Netzes, des
Einstiegspunkts und des Zertifikats-Resolvers deiner Traefik-Installation.
`ports: !reset []` nimmt den lokalen Port weg, sodass das Backend nur noch
über Traefik erreichbar ist. `HVV_WEB_PLAIN_HTTP=1` aus `compose.yaml` bleibt
gesetzt: Traefik spricht im gemeinsamen Netz unverschlüsselt mit dem Backend.

Traefik leitet erst weiter, wenn der Healthcheck des Containers bestanden ist.
Nach einem Start antwortet es deshalb bis zu einer halben Minute mit 404.

## Host-Netzwerk mit eigenem Zertifikat

`compose.host.yaml` hängt den Container an das Netz des Hosts. Das Backend
spricht dann selbst HTTPS und kündigt sich per mDNS an, sodass Home Assistant
es im selben Netz von allein findet. Das geht nur auf einem Linux-Host: Unter
macOS und Windows laufen Container in einer virtuellen Maschine, deren Netz
nicht das des Rechners ist.

1. Zertifikatskette und privaten Schlüssel für den Hostnamen des Rechners als
   `data/tls.crt` und `data/tls.key` ablegen, bevor du `data/` in Schritt 3
   der Einrichtung übergibst. Den Schlüssel nur für den Eigentümer lesbar
   machen (`chmod 0600`).
2. Starten:

   ```sh
   docker compose -f compose.yaml -f compose.host.yaml up -d
   ```

3. `https://<dein Hostname>:8080/` öffnen, anmelden und das Erstpasswort
   ändern.

Der Dienst startet in dieser Betriebsart nur mit Zertifikat, Schlüssel und
Passwort-Hash. Das Erstpasswort lässt er dabei nur zu, solange der
Passwortwechsel noch aussteht.

Das Backend kündigt den Dienst `_hvv-anzeiger._tcp` über IPv4 an. Home
Assistant und der Host müssen dafür mDNS-Multicast (UDP 5353) im selben Netz
austauschen können. Schlägt die Ankündigung fehl, läuft der Dienst ohne sie
weiter und meldet das im Protokoll; die Adresse lässt sich in Home Assistant
auch von Hand eintragen. Trägt das Zertifikat einen DNS-Namen statt des
`.local`-Namens des Rechners, nenne ihn in `.env`:

```dotenv
HVV_WEB_DISCOVERY_HOSTNAME=hvv.example.com
```

Home Assistant muss diesen Namen auflösen können und der ausstellenden
Zertifizierungsstelle vertrauen. Das Passwort wird nicht über mDNS übertragen.

## Hinweise zu den Engines

| Engine | Stand | Zu beachten |
|---|---|---|
| Docker Engine auf Linux | Installationstest der CI für lokalen Port und Host-Netzwerk | `data/` mit `chown` an UID 10001 übergeben |
| Podman ohne Root auf Linux | Zugriff auf `data/` von Hand geprüft, auch mit SELinux | `HVV_USERNS` statt `chown`, siehe [Einrichten](#einrichten) |
| Podman auf macOS | lokaler Port und Traefik von Hand durchgespielt | Befehle mit `podman compose`; kein Host-Netzwerk |
| Docker Desktop, colima | nicht geprüft | sollten sich wie Docker verhalten; kein Host-Netzwerk unter macOS und Windows |

Nicht geprüft ist bisher, dass Traefik ein echtes Zertifikat erhält: Die
Weiterleitung wurde gegen eine nicht erreichbare Zertifizierungsstelle
getestet.

Auf Hosts mit SELinux, etwa Fedora, darf ein Container ein Verzeichnis des
Hosts erst nach einer Kennzeichnung lesen. `compose.yaml` bindet `data/`
deshalb mit der Option `z` ein; ohne SELinux hat sie keine Wirkung.

Bei Docker ohne Root oder mit umgeschriebenen Benutzer-IDs gehört `data/` dem
Benutzer, auf den die Engine die UID 10001 abbildet. Die Nummer auf dem Host
weicht dann ab.

Dies ist ein eigenständiger Container, kein Add-on für den Supervisor von
Home Assistant. Unter Home Assistant OS brauchst du einen eigenen Rechner für
das Backend.

## Betreiben

Haltestellen, Linien, Anzeige und Geofox-Zugangsdaten pflegst du in der
Weboberfläche unter **Einstellungen**. Vor dem Speichern prüft das Backend
alle Eingaben; lehnt es etwas ab, bleiben Konfiguration, Zugangsdaten und
Webpasswort unverändert.

Eine Änderung von Hand an `data/config.json` oder `data/credentials.env`
übernimmt das Backend beim nächsten Abruf, ohne Neustart. Erhalte dabei
Eigentümer und Rechte der Dateien. Geänderte Zertifikate, eine von Hand
bearbeitete `data/web.env` und geänderte Umgebungsvariablen gelten erst nach
einem Neustart:

```sh
docker compose restart hvv
docker compose logs --tail=50 hvv
```

`docker compose stop` beendet den Dienst geordnet: Laufende Anfragen werden
noch beantwortet, und eine mDNS-Ankündigung wird zurückgezogen.

Den Zustand des Containers prüft Compose mit `hvv-anzeiger healthcheck`;
`docker compose ps` zeigt das Ergebnis. Was der Healthcheck aussagt und wie du
das Backend überwachst, steht unter [Gesundheit und Monitoring](health-monitoring.md).

### Aktualisieren

```sh
git pull --ff-only
docker compose build
docker compose up -d
```

Die Dateien in `data/` bleiben erhalten. Verwendest du eine Zusatzdatei, gib
sie bei `up` wieder mit an oder trage sie als `COMPOSE_FILE` in `.env` ein.

### Kommandozeile

Dasselbe Programm bringt Befehle für Einrichtung, Prüfung und Konfiguration
mit:

| Befehl | Zweck |
|---|---|
| `serve` | Webdienst mit Weboberfläche und Schnittstellen starten |
| `init` | Zugangsdatei `web.env` für eine neue Installation anlegen oder ergänzen |
| `healthcheck` | prüfen, ob der Webdienst auf diesem Rechner antwortet |
| `version` | Version des Programms ausgeben |
| `config-export` | Konfiguration als Sicherungsdatei ohne Zugangsdaten ausgeben |
| `config-backups` | interne Sicherungen auflisten, neueste zuerst |
| `config-backup` | aktive Konfiguration als interne Sicherung ablegen |
| `config-preview` | zeigen, was eine Sicherung an der Konfiguration ändern würde |
| `config-apply` | geprüfte Sicherung als aktive Konfiguration übernehmen |
| `config-stations` | Haltestellen der Konfiguration ersetzen |
| `config-convert` | Konfiguration des ursprünglichen Projekts umwandeln |

Im laufenden Container rufst du das Programm über seinen Pfad auf:

```sh
docker compose exec hvv /hvv-anzeiger version
docker compose exec hvv /hvv-anzeiger config-backups
docker compose exec hvv /hvv-anzeiger help config-apply
```

Optionen mit mehreren Wörtern schreiben sich mit Unterstrich, zum Beispiel
`--stations_file`. `hvv-anzeiger help <Befehl>` zeigt die Optionen eines
Befehls. Die Konfigurationsbefehle enden mit Status 0 bei Erfolg, 2 bei
abgelehnter Eingabe oder fehlgeschlagenem Dateizugriff und 3 bei einem
Konflikt. Dateien, die ein Befehl lesen soll, müssen in `data/` liegen und für
UID 10001 lesbar sein; im Container heißen sie `/data/<Name>`. Eine
Haltestellendatei für `config-stations` darf nicht `stations.json` heißen,
denn unter diesem Namen speichert das Backend aufgelöste Haltestellen-IDs.

### Umgebungsvariablen

Jede Option von `serve` hat eine Umgebungsvariable als Vorgabe.

| Variable | Vorgabe im Image | Bedeutung |
|---|---|---|
| `HVV_CONFIG` | `/data/config.json` | aktive Konfigurationsdatei |
| `HVV_CREDENTIALS_FILE` | `/data/credentials.env` | Geofox-Zugangsdaten |
| `HVV_STATION_CACHE` | `/data/stations.json` | Zwischenspeicher der Haltestellen-IDs |
| `HVV_DEPARTURE_CACHE` | `/data/departures.json` | Zwischenspeicher der letzten Abfahrten |
| `HVV_GEOFOX_RATE_LIMIT_FILE` | `/data/geofox-rate-limit.json` | Zustand des Geofox-Anfragetakts |
| `HVV_WEB_ENV_FILE` | `/data/web.env` | Zugangsdatei mit Passwort-Hash und CYD-Schlüssel |
| `HVV_WEB_HOST` | `0.0.0.0` | Adresse, auf der der Dienst lauscht; ohne Angabe `127.0.0.1` |
| `HVV_WEB_PORT` | nicht gesetzt | Port; ohne Angabe 8080 |
| `HVV_WEB_PLAIN_HTTP` | nicht gesetzt | `1`: an einer Netzadresse unverschlüsselt sprechen, für den Betrieb hinter einem Reverse-Proxy. `compose.yaml` setzt den Wert. |
| `HVV_WEB_TLS_CERTFILE` | nicht gesetzt | TLS-Zertifikat mit Kette |
| `HVV_WEB_TLS_KEYFILE` | nicht gesetzt | privater TLS-Schlüssel |
| `HVV_WEB_DISCOVERY` | nicht gesetzt | `1`: Dienst per mDNS für Home Assistant ankündigen |
| `HVV_WEB_DISCOVERY_HOSTNAME` | nicht gesetzt | Hostname in der Ankündigung, wenn das Zertifikat keinen `.local`-Namen trägt |
| `LOG_LEVEL` | nicht gesetzt | `DEBUG`, `INFO`, `WARNING` oder `ERROR`; ohne Angabe `INFO` |

Vier weitere Variablen ergänzen die Dateien: `HVV_WEB_PASSWORD_HASH` hat
Vorrang vor dem Hash in `web.env`. `HVV_WEB_PASSWORD_MUST_CHANGE=1` erzwingt
den Passwortwechsel zusätzlich. `HVV_ESPHOME_API_TOKEN` gilt nur, wenn
`web.env` keinen CYD-Schlüssel enthält. `GEOFOX_USER` und `GEOFOX_PASSWORD`
füllen Werte auf, die in `credentials.env` fehlen.

Ist der Dienst aus dem Netz erreichbar, startet er nur mit Passwort-Hash und
entweder TLS oder `HVV_WEB_PLAIN_HTTP=1`. Ein CYD-Schlüssel ist keine
Startbedingung: Ohne Schlüssel antwortet `/api/esphome` mit 401.

## Konfiguration des ursprünglichen Projekts übernehmen

Das Backend liest nur sein eigenes Konfigurationsformat. Eine `config.json`
oder eine exportierte Sicherung des
[ursprünglichen Projekts](https://github.com/Ben1991/hvv-anzeiger) wandelt der
Befehl `config-convert` um.

**Konfigurationsdatei:** Lege sie statt der Beispielkonfiguration aus Schritt 2
der [Einrichtung](#einrichten) unter anderem Namen in `data/` ab, zum Beispiel
als `data/original-config.json`. Nach dem Bau des Image in Schritt 4 entsteht
daraus die neue `config.json`:

```sh
docker compose run --rm --no-deps hvv config-convert \
  --file /data/original-config.json --output /data/config.json
```

**Exportierte Sicherung:** Wandle sie auf dieselbe Weise in eine neue Datei um
und spiele das Ergebnis in der Weboberfläche unter **Sicherung &
Wiederherstellung** oder mit `config-preview` und `config-apply` ein.

Sieben Einstellungen für ein direkt angeschlossenes Display gibt es nicht
mehr; war eine davon geändert, nennt der Befehl sie. Eine vorhandene Datei
überschreibt er nie. Interne Sicherungen des ursprünglichen Projekts wandelt
er nicht um.

## Fehlersuche

| Anzeichen | Prüfen |
|---|---|
| Container startet nicht | `docker compose ps` und `docker compose logs --tail=50 hvv` |
| `permission denied` im Protokoll | Eigentümer und Rechte von `data/`, siehe Schritt 3 der Einrichtung; unter SELinux die Option `z` am Verzeichnis |
| Port belegt | anderen Port mit `HVV_PORT` wählen oder den Konflikt auf dem Host klären |
| Dienst verweigert den Start | Die Meldung nennt den Grund: fehlender Passwort-Hash, Erstpasswort ohne Pflicht zum Wechsel oder weder TLS noch `HVV_WEB_PLAIN_HTTP` |
| Traefik liefert kein gültiges Zertifikat | Protokoll von Traefik; Token, Zone und DNS-Eintrag prüfen, erst mit der Testumgebung üben |
| Home Assistant findet das Backend nicht | Nur die Betriebsart mit Host-Netzwerk kündigt sich an. Sonst die Adresse von Hand eintragen. |
