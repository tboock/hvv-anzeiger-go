# hvv-anzeiger-go

HVV-Abfahrtsanzeige für ESP32, Home Assistant und ein Container-Backend in Go.

![Foto eines Guition JC3248W535 im Betrieb](docs/hvv-anzeiger-jc3248w535-photo.webp)

> **Dies ist ein Fork** des
> [HVV-Anzeigers von @Ben1991](https://github.com/Ben1991/hvv-anzeiger).
> Danke, Ben, für das Projekt und die Arbeit, auf der dieser Fork aufbaut. Wer Ben
> unterstützen möchte, kann dies hier tun:
>
> [![Ko-fi](https://ko-fi.com/img/githubbutton_sm.svg)](https://ko-fi.com/U3D523YISZ)
>
> Der Fork ist zum ursprünglichen Projekt nicht kompatibel: Das Backend wurde in Go
> neu geschrieben und läuft als Container. Zur Anzeige wird ein ESP32 Board benötigt. Die Verwendung eines Raspberry Pi wird nicht unterstützt.
>
> Die Weiterentwicklung dieses Forks wurde durch [CODEGY](https://codegy.de/) ermöglicht. CODEGY ist ein Dienstleister aus Hamburg mit Spezialisierung auf KI-Integration, Automatisierung von Geschäftsprozessen, Schnittstellenentwicklung und Softwaremodernisierung.

[![CI](https://github.com/tboock/hvv-anzeiger-go/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/tboock/hvv-anzeiger-go/actions/workflows/ci.yml)
[![Lizenz: GPL-3.0-only](https://img.shields.io/badge/Lizenz-GPL--3.0--only-blue.svg)](LICENSE)

## Hier anfangen

Der HVV-Anzeiger zeigt die nächsten Abfahrten auf einem kleinen Bildschirm, im
Browser oder in Home Assistant. Wähle den Weg, der zu deinem Aufbau passt.

- [ESP32 mit eingebautem CYD-Display](#esp32-schritt-für-schritt): vom ersten USB-Anschluss bis zur ersten eigenen Abfahrt. Das CYD ruft Geofox selbst ab und braucht kein Backend.
- [Backend im Container](#backend-im-container): Weboberfläche, Kioskanzeige und Schnittstellen unter Docker oder einer kompatiblen Engine wie Podman oder colima.
- [Home Assistant mit Backend](#home-assistant-mit-backend): bindet ein laufendes Backend über die HVV-Integration ein.
- [Home Assistant mit ESP32](#home-assistant-mit-esp32): bindet ein laufendes CYD über die eingebaute ESPHome-Integration ein.

| System | Einrichtung | Konfiguration im laufenden Betrieb | Update |
|---|---|---|---|
| ESP32 + CYD | [CYD einrichten](#esp32-schritt-für-schritt) | [Lokales ESPHome-Profil und Secrets bearbeiten](docs/esp32-setup.md#laufendes-cyd-konfigurieren), dann Firmware neu bauen und übertragen. | Projektdateien aktualisieren und [Firmware per WLAN (OTA) oder USB übertragen](docs/esp32-setup.md#firmware-aktualisieren). |
| Backend im Container | [Container einrichten](docs/container.md#einrichten) | [Weboberfläche oder `data/config.json` nutzen](docs/container.md#betreiben). | [Repository aktualisieren, Image bauen und Container ersetzen](docs/container.md#aktualisieren). |
| Home Assistant mit Container-Backend | [HVV-Integration hinzufügen](docs/home-assistant.md#hvv-integration-einrichten) | Adresse des Backends und Webpasswort in HA einrichten. Haltestellen und Linien im Backend ändern. | [HVV-Integration ersetzen und HA neu starten](docs/home-assistant.md#native-hvv-integration-aktualisieren). |
| Home Assistant mit REST-Paket | [YAML-Paket einrichten](docs/home-assistant.md#alternative-yaml-paket-und-rest-sensor) | Backend-Adresse und Webzugang in HA unter `/config/secrets.yaml` pflegen. Haltestellen und Linien im Backend ändern. | [Paketdatei abgleichen, HA-Konfiguration prüfen und HA neu starten](docs/home-assistant.md#home-assistant-paket-aktualisieren). |
| Home Assistant mit ESP32 | [ESPHome-Gerät hinzufügen](#home-assistant-mit-esp32) | Geräteadresse und API-Schlüssel in HA hinterlegen. Haltestellen und Linien im CYD-Profil ändern und flashen. | [ESPHome-Integration mit Home Assistant aktualisieren](docs/home-assistant.md#integrierte-esphome-anbindung-aktualisieren). Die Gerätefirmware separat flashen. |

Für jeden Weg brauchst du [Geofox-Zugangsdaten](#geofox-zugang-beantragen).
Beantrage den Zugang zuerst, falls du ihn noch nicht hast. Home Assistant ist
optional.

Was diesen Fork vom ursprünglichen Projekt unterscheidet, steht in den
[Release Notes](#release-notes).

## Inhalt

- **Das Projekt kennenlernen.** [Worum es geht](#wieso-gibt-es-dieses-projekt),
  [Plattformen im Vergleich](#plattformen-und-gemeinsame-funktionen),
  [Funktionen](#funktionen), [Praxisbeispiel](#praxisbeispiel) und
  [mitgelieferte Beispielhaltestellen](#vorkonfigurierte-anzeige).
- **Einrichten.** [Geofox-Zugang](#geofox-zugang-beantragen),
  [ESP32 mit CYD](#esp32-schritt-für-schritt),
  [Backend im Container](#backend-im-container) und
  [optionaler Anschluss an Home Assistant](#home-assistant-optional-einrichten).
- **Betreiben.** [Backend konfigurieren](#konfigurieren),
  [Backend aktualisieren](docs/container.md#aktualisieren),
  [Fehler und Diagnose](#fehlerverhalten-und-diagnose),
  [CYD-Haltestellen ändern](docs/esp32-stations.md),
  [CYD aktualisieren](docs/esp32-setup.md#firmware-aktualisieren) und
  [CYD-Fehler beheben](docs/esp32-setup.md#4-funktion-am-gerät-prüfen).
- **Projektinformationen.** [Stromverbrauch](#ressourcen--und-stromverbrauch),
  [Datenschutz](#sicherheit-und-datenschutz), [Mitmachen](#projektentwicklung),
  [Grenzen](#grenzen), [Änderungen](#release-notes) und
  [Lizenz und Unterstützung](#lizenz-und-unterstützung).

## Geofox-Zugang beantragen

### Datenquelle

Das [Geofox Thin Interface (GTI)](https://gti.geofox.de/) stellt unter anderem
Haltestellen, Linien, Abfahrten, Fahrtverläufe sowie Plan- und
Echtzeitinformationen bereit. Dieses Projekt ruft die Abfahrtsliste mit
aktivierten Echtzeitdaten ab.

Die HOCHBAHN stellt die GTI-Schnittstelle für hvv-Fahrplandaten bereit.
Verbindliche Informationen, aktuelle Nutzungsbedingungen und den Antragsweg
veröffentlicht der hvv auf der
[offiziellen Seite „Fahrplandaten für Entwickler mit individuellen Projekten“](https://www.hvv.de/de/fahrplaene/abruf-fahrplaninfos/datenabruf).

### Antrag

Der Zugriff ist beschränkt und wird im Einzelfall geprüft. Laut hvv besteht kein
grundsätzlicher Anspruch auf einen Zugang. So beantragst du ihn:

1. Die
   [offizielle hvv-Seite zum Datenabruf](https://www.hvv.de/de/fahrplaene/abruf-fahrplaninfos/datenabruf)
   öffnen und die dort eingeblendeten Nutzungsbedingungen vollständig lesen.
2. Prüfen, ob das Vorhaben die aktuellen Bedingungen erfüllt. Die
   Fahrplanauskunft muss insbesondere für Fahrgäste kostenfrei bleiben; auch
   eine mittelbare oder verdeckte Kostenpflichtigkeit ist nicht zulässig.
3. Den Zugang über den E-Mail-Kontakt auf der hvv-Seite beantragen und einen
   Ansprechpartner sowie eine kurze Beschreibung des Vorhabens nennen.
4. Die Rückmeldung abwarten. Eine Freigabe ist nicht garantiert
   und kann mit projektspezifischen Bedingungen oder Abrufgrenzen verbunden
   sein.
5. Nach einer Freigabe die erhaltene Geofox Application-ID und das Passwort für
   die Installation bereithalten.

Eine mögliche Beschreibung für den Antrag:

```text
Vorhaben: Private, kostenfreie Abfahrtsanzeige auf einem ESP32 mit
2,8-Zoll-Display.

Angezeigt werden die nächsten Busabfahrten ausgewählter Linien und Haltestellen
einschließlich der verfügbaren Echtzeitprognosen. Die Daten werden gemeinsam
alle 15 Sekunden über die Geofox-GTI-Schnittstelle abgerufen. Die Anzeige ist
nicht kostenpflichtig und die Fahrplandaten werden nicht an Dritte weitergegeben.

Ansprechpartner: <Name und erreichbare Kontaktdaten>
```

Die Beschreibung ist nur eine Vorlage. Maßgeblich bleiben die aktuellen Angaben
und Nutzungsbedingungen auf der verlinkten hvv-Seite.

### Nutzungsgrenzen

- Die aktuellen Bedingungen von hvv und HOCHBAHN haben immer Vorrang.
- Die Fahrplanauskunft muss für Endnutzer kostenfrei bleiben.
- Herkunft und Anbieter der Fahrplandaten müssen erkennbar sein.
- Bei einer öffentlichen Bereitstellung müssen die jeweils aktuellen
  Darstellungs- und Hinweispflichten geprüft werden. Die hvv-Bedingungen nennen
  unter anderem einen sichtbaren Link zu `www.hvv.de` und den Hinweis
  `ohne Gewähr`. Das kleine Display dieses privaten Zielsetups zeigt diese
  Hinweise nicht automatisch an.
- Für Vollständigkeit, Richtigkeit, Aktualität und Verfügbarkeit der externen
  Daten gibt es keine Garantie.
- Laut
  [GTI-Anwenderhandbuch](https://gti.geofox.de/html/GTIHandbuch_p.html)
  kann ein Durchschnitt von mehr als einem API-Aufruf pro Sekunde eine
  temporäre Sperre auslösen. Der Projektdefault liegt mit einem gemeinsamen
  Abruf alle 15 Sekunden deutlich darunter.
- Das Anwenderhandbuch weist darauf hin, dass inaktive Konten nach einem Jahr
  gelöscht werden können.

Geofox-Zugangsdaten gehören niemals in `config.json`, einen Commit, ein
GitHub-Issue oder einen Screenshot. Das Backend liest sie aus
`data/credentials.env`; `scripts/configure-credentials.sh` legt die Datei an.
Beim CYD liegen sie im Projektordner unter `esphome/secrets.yaml`.

## ESP32 Schritt für Schritt

Das ESP32+CYD-System braucht ein CYD, 2,4-GHz-WLAN, ESPHome und einen
[Geofox-Zugang](#geofox-zugang-beantragen). Das Profil `hvv-cyd` fragt Geofox
direkt ab und betreibt die Anzeige eigenständig. Home Assistant kann die
verschlüsselte ESPHome-API optional zur Anzeige der Gerätesensoren nutzen.

| Hardware | Bezugsquelle | Profil |
|---|---|---|
| CYD mit integriertem Display | [ESP32-2432S028 (Affiliate-Link)](https://link.amazon/B05zqAOgp) | `hvv-cyd.yaml` zielt standardmäßig auf die getestete Dual-USB-Revision mit ILI9342, 2,8 Zoll, 320×240 Pixel im nativen Querformat; andere Revisionen brauchen ggf. einen anderen Controller |
| ESP32-S3 mit integriertem 3,5-Zoll-Display | Guition JC3248W535 (kein Bezugslink hinterlegt) | `hvv-jc3248w535.yaml` fragt Geofox ebenfalls direkt ab; 320×480 Pixel nativ mit AXS15231B über QSPI, im Querformat 480×320 angezeigt. Details und Grenzen in der [ESP32-Anleitung](docs/esp32-setup.md#guition-jc3248w535) |
| USB-Netzteil zum Betrieb | [USB-Ladeadapter (Affiliate-Link)](https://link.amazon/B06zFO9fd) | Versorgt die Anzeige über USB mit Strom; laut Lieferumfang des verlinkten ESP32-Referenzangebots ist das USB-Kabel enthalten. Bei einem anderen Angebot den Lieferumfang prüfen |

1. Beantrage den [Geofox-Zugang](#geofox-zugang-beantragen).
2. Folge der [CYD-Ersteinrichtung](docs/esp32-setup.md#schnellstart-für-windows-cyd-einrichten-und-flashen).
   Dort lädst du das Projekt, richtest WLAN und Geofox ein und überträgst die
   Gerätesoftware per USB. Für Linux, macOS und den ESPHome Device Builder
   gibt es die [manuelle Einrichtung](docs/esp32-setup.md#manuelle-installation-oder-esphome-device-builder).
3. Prüfe auf dem Display die Uhrzeit und die Beispielabfahrten. Bei Problemen
   hilft der [Funktionscheck](docs/esp32-setup.md#4-funktion-am-gerät-prüfen).
4. Trage [eine eigene Haltestelle](docs/esp32-stations.md#eine-haltestelle-eintragen)
   ein, übertrage die Änderung und prüfe, ob die gewünschte Verbindung erscheint.

Wenn die Anzeige läuft, kannst du [später drahtlos aktualisieren](docs/esp32-setup.md#firmware-aktualisieren)
oder [das CYD in Home Assistant einbinden](#home-assistant-mit-esp32).

## Backend im Container

Das Backend ist ein einzelnes Programm, `hvv-anzeiger`. Es ruft Geofox ab,
zeigt die Abfahrten im Browser und stellt sie Home Assistant und den
ESP32-Profilen bereit, die ihre Daten über Home Assistant oder per HTTPS
beziehen. Ein eigenständiges CYD braucht kein Backend.

Es läuft als Container unter Docker oder einer kompatiblen Engine wie Podman
oder colima. Drei Compose-Dateien decken die Betriebsarten ab:

| Betriebsart | Dateien | Adresse |
|---|---|---|
| Nur auf diesem Rechner | `compose.yaml` | `http://127.0.0.1:8080` |
| HTTPS über Traefik, das sein Zertifikat selbst bei Let's Encrypt holt | zusätzlich `compose.traefik.yaml` | `https://<dein Hostname>` |
| Host-Netzwerk mit eigenem Zertifikat und Erkennung durch Home Assistant (nur Linux) | zusätzlich `compose.host.yaml` | `https://<dein Hostname>:8080` |

Die vollständige Anleitung steht unter
[Backend im Container betreiben](docs/container.md).

### Schnellstart

Du brauchst eine Container-Engine mit Compose und einen
[Geofox-Zugang](#geofox-zugang-beantragen).

```sh
git clone https://github.com/tboock/hvv-anzeiger-go.git
cd hvv-anzeiger-go
scripts/configure-credentials.sh          # fragt die Geofox-Zugangsdaten ab
cp config.example.json data/config.json
sudo chown -R 10001:10001 data            # nur Docker auf Linux
docker compose build
docker compose run --rm --no-deps hvv init
docker compose up -d
```

Öffne danach `http://127.0.0.1:8080/`, melde dich mit Benutzername und
Erstpasswort `hvv-anzeiger` an und setze ein eigenes Passwort mit mindestens
12 Zeichen. Haltestellen und Linien speicherst du unter **Einstellungen**.

- Mit Podman heißen die Befehle `podman compose …`.
- Der Container läuft als UID 10001 und schreibt in `data/`. Docker auf Linux
  braucht dafür das `chown`. Podman ohne Root auf Linux bekommt stattdessen
  die Zeile `HVV_USERNS=keep-id:uid=10001,gid=10001` in einer Datei `.env`
  neben `compose.yaml`. Unter macOS ist nichts zu tun.
- `scripts/configure-credentials.sh` legt `data/` mit den Rechten `0700` an und
  schreibt `data/credentials.env` mit `0600`; die Vorlage dazu ist
  `credentials.example.env`. Git ignoriert `data/`.
- `init` legt `data/web.env` an: den Hash des Erstpassworts, die Pflicht zum
  Passwortwechsel und einen zufälligen CYD-Schlüssel.

In dieser Betriebsart ist das Backend nur von dem Rechner aus erreichbar, auf
dem es läuft, und spricht dort unverschlüsselt.

### Aus dem Netz erreichbar machen

Für Home Assistant auf einem anderen Rechner, ein ESP32-Profil mit
HTTPS-Transport oder einen Browser auf einem anderen Gerät braucht das
Backend HTTPS. Dafür gibt es zwei Wege.

Mit [HTTPS über Traefik](docs/container.md#https-über-traefik) steht Traefik
als Reverse-Proxy vor dem Backend und besorgt und erneuert das Zertifikat
selbst. Du brauchst eine eigene Domain und ein API-Token deines DNS-Anbieters.
Aus dem Internet erreichbar sein muss der Rechner nicht.

```sh
cp .env.example .env    # Hostname, E-Mail-Adresse und DNS-Token eintragen
docker compose -f compose.yaml -f compose.traefik.yaml up -d
```

Ein [vorhandenes Traefik](docs/container.md#vorhandenes-traefik-verwenden)
lässt sich ebenso nutzen.

Im [Host-Netzwerk mit eigenem Zertifikat](docs/container.md#host-netzwerk-mit-eigenem-zertifikat)
spricht das Backend selbst HTTPS mit einem Zertifikat aus `data/` und kündigt
sich per mDNS an, sodass Home Assistant es findet. Das geht nur auf einem
Linux-Host.

Ist das Backend aus dem Netz erreichbar, startet es nur mit Webpasswort und
entweder eigenem Zertifikat oder der ausdrücklichen Angabe, dass ein
Reverse-Proxy die Verschlüsselung übernimmt. Das Erstpasswort lässt es dabei
nur zu, solange der Passwortwechsel noch aussteht.

### Betreiben und aktualisieren

Haltestellen, Linien, Anzeige und Geofox-Zugangsdaten pflegst du in der
[Weboberfläche](#lokale-weboberfläche) unter **Einstellungen**. Protokoll,
Neustart, Healthcheck, Kommandozeile und Umgebungsvariablen beschreibt
[Betreiben](docs/container.md#betreiben). Ein Update besteht aus drei
Befehlen; die Dateien in `data/` bleiben erhalten:

```sh
git pull --ff-only
docker compose build
docker compose up -d
```

Wer vom ursprünglichen Projekt kommt, übernimmt seine `config.json` mit
[`config-convert`](docs/container.md#konfiguration-des-ursprünglichen-projekts-übernehmen).

## Home Assistant optional einrichten

Home Assistant kann Abfahrten und Gerätestatus einer bereits eingerichteten
Anzeige übernehmen. Wähle den Abschnitt für deinen Aufbau.

<a id="home-assistant-schritt-für-schritt"></a>

### Home Assistant mit Backend

1. Prüfe, ob das [Backend](#backend-im-container) Abfahrten zeigt und du dich
   an seiner Weboberfläche anmelden kannst.
2. Installiere einmal die [HVV-Integration für Home Assistant](docs/home-assistant.md#hvv-integration-einrichten)
   und starte Home Assistant neu.
3. Öffne **Einstellungen → Geräte & Dienste**. Wähle den erkannten HVV-Anzeiger
   oder füge **HVV-Anzeiger** manuell hinzu. Gib die HTTPS-Adresse des Backends
   und das Webpasswort ein. Home Assistant muss dem Zertifikat vertrauen; bei
   einem Zertifikat von Let's Encrypt ist das ohne Zutun der Fall.
4. Öffne die Entität **Abfahrtsanzeige**. Der Zustand sollte bei erfolgreichem
   Abruf `ok` sein. Die Abfahrten stehen in den Attributen der Entität.

Von allein erkannt wird das Backend nur in der Betriebsart mit
Host-Netzwerk; dafür müssen Home Assistant und Backend mDNS-Multicast im
selben Netz austauschen können. Die Erkennung durch eine echte
Home-Assistant-Instanz ist noch nicht geprüft. Die Einrichtung von Hand mit
Adresse und Passwort hängt nicht davon ab.

Die [Home-Assistant-Anleitung](docs/home-assistant.md) nennt die Adresse des
Backends je Betriebsart und beschreibt die alternative Einrichtung per YAML.

### Home Assistant mit ESP32

1. Prüfe, ob die [CYD-Anzeige](#esp32-schritt-für-schritt) Abfahrten zeigt.
   Das CYD und Home Assistant müssen einander im Netzwerk erreichen.
2. Öffne **Einstellungen → Geräte & Dienste** und wähle das erkannte
   ESPHome-Gerät **HVV-Anzeiger**. Wenn es fehlt, füge **ESPHome** manuell
   hinzu und gib die lokale IP-Adresse des CYD ein.
3. Kopiere den Wert rechts von `api_encryption_key:` aus der lokalen
   `esphome/secrets.yaml`, die du beim Flashen verwendet hast. Füge ihn ohne
   Anführungszeichen als **Verschlüsselungsschlüssel** in Home Assistant ein.
4. Öffne **HVV-Anzeiger** in Home Assistant. Bei aktuellen Daten zeigt
   **Abfahrtsdaten veraltet** den Wert `false` und **Abfahrt 1** eine Abfahrt.

Weitere Hilfe steht unter [CYD in Home Assistant erkennen](docs/esp32-setup.md#cyd-in-home-assistant-erkennen).



## Wieso gibt es dieses Projekt?

Ich möchte morgens möglichst schnell sehen, wann ich los muss, um meinen Bus oder meine Bahn zu bekommen - ohne auf mein Handy gucken zu müssen.

## Und wie funktioniert es?

Der HVV-Anzeiger lädt im Normalbetrieb alle 15 Sekunden aktuelle
Geofox-Prognosen. Er filtert die gewünschten Verbindungen und sortiert sie
über mehrere Haltestellen hinweg nach der erwarteten Abfahrtszeit.

Es gibt zwei eigenständige Wege. Ein ESP32 mit eingebautem Display ruft Geofox
selbst ab und zeigt die Abfahrten an. Das Backend läuft als Container, zeigt
die Abfahrten im Browser und liefert sie an Home Assistant und an
ESP32-Profile, die ihre Daten von dort beziehen. Das Backend fragt Geofox nur
ab, solange jemand Abfahrten anfordert.

## Plattformen und gemeinsame Funktionen

ESP32+CYD und das Backend sind zwei eigenständige Systeme. Beide beziehen
Geofox-Daten, filtern und sortieren Abfahrten. Das CYD ruft dafür in seiner
ESPHome-Firmware selbst ab; die Haltestellen stehen fest in seinem lokalen
Profil. Es hat keine Weboberfläche und braucht keinen Containerhost.
Das Backend bringt Weboberfläche, Sicherungen und Schnittstellen mit.

| Funktion | ESP32+CYD | Backend im Container |
|---|---|---|
| Haltestellen, Linien und Ziele | lokales ESPHome-Profil | Weboberfläche oder `data/config.json` |
| Geofox-Abruf und Sortierung | ESP32-Firmware | Go-Programm `hvv-anzeiger` |
| Anzeige | eingebautes Display | Browser mit Dashboard und Displaymodus, Home Assistant, ESP32-Profile mit Home-Assistant- oder HTTPS-Transport |
| Nachtmodus | CYD-Firmware | pausiert die Daten für Home Assistant und ESP32 |
| Helligkeit und Neustart | ESPHome-Steuerung/OTA | Compose |
| Weboberfläche und Sicherungen | — | ✓ |
| Optionale Home-Assistant-Anbindung | ESPHome-API/mDNS | HVV-Integration oder REST-Paket |

Backend und ESP32-Firmware verwenden dasselbe versionierte Display-Datenmodell;
Konfiguration und Laufzeit bleiben getrennt. Das Backend änderst du über die
Weboberfläche oder in `data/config.json`. CYD-Haltestellen liegen in
`esphome/hvv-cyd.local.yaml` und werden erst nach einem neuen Firmware-Flash
aktiv. Siehe [Haltestellen im ESP32-Profil ändern](docs/esp32-stations.md).
Welches ESP32-Profil welchen Datenweg nutzt, steht unter
[Weitere Profile](docs/esp32-setup.md#weitere-profile).

![Abfahrten an Eidelstedter Brook, Hörgensweg und Wietersheim auf dem CYD mit 320 × 240 Pixeln und Stationskürzeln](docs/hvv-anzeiger-preview.png)

![Dieselben Abfahrten auf dem Guition JC3248W535 mit 480 × 320 Pixeln: Zahnrad in der Kopfzeile, volle Haltestellennamen und Ladebalken am unteren Rand](docs/hvv-anzeiger-jc3248w535.png)

Die Bilder zeigen Abfahrten an den Haltestellen des Beispielprofils
`esphome/hvv-jc3248w535.yaml` mit den Linien 21 und 284 und der AKN-Linie A1.
Das erste zeigt das CYD ESP32-2432S028 mit 320 × 240 Pixeln und
Stationskürzeln, das zweite das Guition JC3248W535 mit dem um 4/3
vergrößerten Layout, vollen Haltestellennamen, dem Zahnrad und dem Ladebalken
bis zur nächsten Abfrage. Die 284 nach AK Altona ist zwei Minuten verspätet
und deshalb gelb, die nach Rugenbarg (Nord) sechs Minuten und deshalb rot. Die
Zeiten sind Beispielwerte.

Die Bilder sind keine Fotos: `make screens` zeichnet sie aus den
aufgezeichneten Zeichenbefehlen der Firmware, in den Farben, die das jeweilige
Board darstellen kann. Das CYD speichert nur 8 Bit pro Pixel, deshalb wirkt
Rot dort orangestichig. Die Kantenglättung der Schrift weicht leicht vom Gerät
ab.



## Funktionen

### Anzeige

- bis zu fünf Abfahrten auf 320 × 240 Pixeln im Querformat; auf dem Guition
  JC3248W535 skaliert auf 480 × 320 Pixel, mit dem vollen Haltestellennamen
  unter dem Ziel, einem Zahnrad, das sich während einer Abfrage dreht, und
  einem Ladebalken bis zur nächsten Abfrage
- auf dem JC3248W535 ein Zeitplan für das Display mit wählbaren Tagen und
  Uhrzeiten, vorgegeben täglich von 06:00 Uhr bis Mitternacht; außerhalb davon
  weckt eine Berührung es für drei Minuten
- Linie, Fahrtziel, absolute Uhrzeit und verbleibende Minuten
- gemeinsame chronologische Sortierung über mehrere Haltestellen
- Haltestellen, Linien, Ziele und sichtbare Kürzel nach eigener Wahl
- Bus-, U-Bahn-, S-Bahn-, AKN-, Regional- und Fährverbindungen mit passender
  Linienkennzeichnung
- wahlweise Countdown oder absolute Abfahrtszeit sowie optional ausgeblendete
  Haltestellenkürzel
- Geofox-Echtzeitprognosen einschließlich Verspätungen und Ausfällen; auf dem
  ESP32 werden die Zeiten einer Abfahrt ab einer Minute Verspätung gelb, ab
  fünf Minuten rot

### Daten und Fehlerverhalten

- Aktualisierung im Normalbetrieb alle 15 Sekunden; das Backend ruft Geofox nur
  ab, solange jemand Abfahrten anfordert
- sichtbare Hinweise bei veralteten Daten mit Datenalter und letztem
  erfolgreichen Abruf; der ESP32 zeigt ohne gültige Gerätezeit keine Abfahrten
- letzter erfolgreicher Datenstand bleibt bei vorübergehenden Fehlern sichtbar,
  bis er älter als `api.max_stale_age_minutes` ist
- Wiederholungsversuche mit wachsendem Abstand bei API-Fehlern
- Geofox-Anfragetakt mit Mindestabstand; eine von Geofox verlangte Wartezeit
  (`Retry-After`) gilt auch nach einem Neustart des Backends weiter
- optionaler Nachtmodus: Das Display bleibt schwarz, und die Daten für Home
  Assistant und ESP32 kommen ohne Geofox-Abfrage

### Weboberfläche, Konfiguration und Diagnose des Backends

- Dashboard und reiner Displaymodus für Kiosk- und Zweitbildschirme, beide
  hinter der Anmeldung
- Haltestellen- und Linienauswahl mit Geofox-Vorschlägen und Filtern nach
  Richtung oder Zielstation
- Konfiguration ohne Zugangsdaten exportieren, importieren und aus internen
  Sicherungen wiederherstellen; einen Import prüft das Backend erst und
  übernimmt ihn nach deiner Bestätigung
- Gesundheits- und Diagnoseansicht, JSON-Health-API und ein Healthcheck für den
  Container

### Welche Abfahrtszeit wird angezeigt?

Die Anzeige verwendet die aktuelle Geofox-Prognose statt der geplanten
Abfahrtszeit:

```text
erwartete Abfahrtszeit = Planabfahrt + gemeldete Verspätung
```

Die große Restzeit und die kleine absolute Uhrzeit basieren auf derselben
erwarteten Abfahrtszeit. Liefert Geofox keine Verspätung, wird die Planzeit
verwendet. Gemeldete Ausfälle erscheinen als `AUS`.

Bis zur Abfahrt bleibt das eine Prognose, die sich noch ändern kann.

## Praxisbeispiel

### ESP32 im 3D-gedruckten Gehäuse

Die HVV-Abfahrtsanzeige läuft hier auf einem ESP32-Display im 3D-gedruckten Gehäuse.
Die Einrichtung ist in der [ESP32-Anleitung](docs/esp32-setup.md) beschrieben.

![HVV-Abfahrtsanzeige auf einem ESP32-Display im schwarzen 3D-gedruckten Gehäuse](docs/esp32-practice-example.jpg)

> Dieses Repository ist ein unabhängiges Open-Source-Projekt. Es ist kein
> offizielles Produkt von hvv, HOCHBAHN oder Geofox.



## Vorkonfigurierte Anzeige

Die Beispielkonfiguration des Backends (`config.example.json`) und das
CYD-Profil `esphome/hvv-cyd.yaml` zeigen dieselben Verbindungen:

| Kürzel | Haltestelle | Linie | Richtung |
|---|---|---:|---|
| W | Wietersheim | 284 | S Elbgaustraße |
| H | Hörgensweg | A1 | Eidelstedt |
| E | Eidelstedter Brook | 21 | S Elbgaustraße |

Das Backend wählt die Richtung über die Haltestellen der Strecke. Das CYD
erkennt sie am Zieltext der Abfahrt; im Profil steht deshalb jedes Fahrtziel
dieser Richtung einzeln. Für die 284 sind das „AK Altona (Eingang)“,
„Kressenweg“ und „Rugenbarg (Nord)“, für die 21 „Teufelsbrück (Fähre)“,
„S Klein Flottbek“, „Immenbusch“, „S Elbgaustraße“ und „Schenefeld,
Schenefelder Platz“. Die Liste stammt aus den Geofox-Abfahrten eines Mittwochs
(25. November 2026). Fährt an anderen Tagen ein Bus mit einem weiteren
Fahrtziel in diese Richtung, zeigt das CYD ihn erst, wenn das Ziel im Profil
ergänzt ist.

Das Kürzel macht in der gemeinsam sortierten Liste sichtbar, von welcher
Haltestelle eine Abfahrt stammt. Im Backend ersetzt du die Verbindungen in der
Weboberfläche unter **Einstellungen** oder in `data/config.json`. Für das CYD
gilt die [Anleitung für eigene Haltestellen](docs/esp32-stations.md).

## Konfigurieren

Dieser Abschnitt gilt für das [Backend](#backend-im-container). Ein
eigenständiges CYD wird über sein
[ESPHome-Profil](docs/esp32-setup.md#laufendes-cyd-konfigurieren) konfiguriert.

### Lokale Weboberfläche

Die Weboberfläche zeigt die Abfahrten in einer großen, displayähnlichen
Ansicht und führt zu Einstellungen, Sicherung und Diagnose. Ihre Adresse
hängt von der [Betriebsart](#backend-im-container) ab:

```text
http://127.0.0.1:8080/        nur auf diesem Rechner
https://<dein Hostname>/      über Traefik
```

![Abfahrten in der Weboberfläche](docs/web-dashboard.png)

Für einen Kiosk- oder Zweitbildschirm ohne Einstellungen gibt es den
geschützten reinen Displaymodus unter dem Pfad `/display`.

Die Seite aktualisiert Abfahrten, ohne neu zu laden. „Standardansicht“ führt
zurück zum Dashboard. Der reine Displaymodus zeigt immer die absolute
Abfahrtszeit; die Countdown-Einstellung betrifft das Dashboard und die Daten
für Home Assistant und ESP32.

Linien, Ziele, Uhrzeiten, Verspätungen und Ausfälle sind als lesbare Liste
strukturiert. Datenalter und letzter erfolgreicher Abruf bleiben auch bei
Netzproblemen sichtbar. Wiederholungen warten mit zunehmendem Abstand; zu alte
Abfahrten werden nach `api.max_stale_age_minutes` ausgeblendet.
„Aktualisierung pausieren“ hält die Liste zum Lesen an. Vollbild gibt es per
Button oder F11. Die Browser-Tests prüfen Tastaturfokus, reduzierte Bewegung,
Textvergrößerung und mobile Darstellung.

Die [Kiosk- und Accessibility-Anleitung](docs/kiosk-accessibility.md) erklärt
Bedienung, Fehlerverhalten und die Grenzen der Prüfungen.

<details>
<summary>Displaymodus auf Desktop und Mobilgerät ansehen</summary>

![Displaymodus auf Desktop](docs/kiosk-desktop.png)

![Displaymodus auf Mobilgerät](docs/kiosk-mobile.png)

</details>

Der Webdienst ist durch eine Anmeldung geschützt. Der Benutzername lautet:

```text
Benutzername: hvv-anzeiger
```

Bei einer Neuinstallation richtet `hvv-anzeiger init` den Zugang mit
`hvv-anzeiger` / `hvv-anzeiger` ein. Der erste Login verlangt ein neues
Passwort mit mindestens 12 Zeichen. Bis dahin leitet die Weboberfläche jede
Seite auf die Passwortänderung um; die ESP32-API ist mit ihrem separaten
zufälligen Schlüssel geschützt und bleibt erreichbar. Dein Passwort bleibt bei
Updates erhalten; ändern kannst du es auf der Einstellungsseite unter
„Weboberfläche“. Gespeichert wird nur ein gesalzener Passwort-Hash, in einer
Datei mit den Rechten `0600`.

Nach der ersten erfolgreichen Anmeldung merkt sich der Dienst im
Arbeitsspeicher einen Prüfwert des akzeptierten Passworts, damit nicht jede
Anfrage die aufwendige Hash-Berechnung wiederholt. Falsche Passwörter
durchlaufen die Berechnung immer vollständig.

Der Webserver spricht HTTP/1.1 mit Keep-Alive. Er beantwortet höchstens 32
Anfragen gleichzeitig und höchstens 8 je Client-Adresse; weitere erhalten die
Antwort 503 mit `Retry-After`. Hinter einem Reverse-Proxy teilen sich alle
Nutzer dessen Adresse und damit die Grenze von 8.

<details>
<summary>Startregeln und TLS-Konfiguration anzeigen</summary>

Ohne weitere Optionen lauscht `hvv-anzeiger serve` nur auf `127.0.0.1`. An
einer Netzadresse startet der Dienst nur mit Webpasswort und einer von zwei
Angaben zur Verschlüsselung. Die Compose-Dateien setzen sie über
Umgebungsvariablen; als Optionen lauten sie:

```sh
# Das Backend spricht selbst HTTPS.
hvv-anzeiger serve --host 0.0.0.0 --port 8080 \
  --tls_certfile /data/tls.crt --tls_keyfile /data/tls.key

# Ein Reverse-Proxy vor dem Backend übernimmt die Verschlüsselung.
hvv-anzeiger serve --host 0.0.0.0 --port 8080 --plain_http
```

Mit `--plain_http` spricht das Backend auch an einer Netzadresse
unverschlüsselt. Der Schalter ist nur dafür gedacht, dass der Port das
Container-Netz oder den Rechner nicht verlässt.

Die Zugangsdatei `web.env` enthält `HVV_WEB_PASSWORD_HASH`,
`HVV_WEB_PASSWORD_MUST_CHANGE` und `HVV_ESPHOME_API_TOKEN`. `hvv-anzeiger init`
legt sie an:

```text
HVV_WEB_PASSWORD_HASH=...
HVV_WEB_PASSWORD_MUST_CHANGE=1
HVV_ESPHOME_API_TOKEN=...
```

Die Oberfläche akzeptiert das Passwort als Browser-Anmeldung. Ohne
Passwort-Hash startet sie an einer Netzadresse nicht, und ohne Zertifikat nur
mit `--plain_http`. Anmeldedaten gehen so nur dann unverschlüsselt über eine
Leitung, wenn der Betreiber das für die Strecke zwischen Reverse-Proxy und
Backend ausdrücklich zugelassen hat. Auch lokal sind alle schreibenden
Formulare gegen Cross-Site-Requests geschützt.

Das Standardpasswort `hvv-anzeiger` ist nur für den ersten Login gedacht; die
Oberfläche blockiert alle anderen Seiten, bis ein eigenes Passwort
gesetzt ist. Der separate zufällige CYD-Schlüssel erlaubt ausschließlich den
schreibgeschützten ESPHome-Abfahrtsfeed `/api/esphome`. Ohne Schlüssel
antwortet dieser Feed mit 401.

</details>

### Persistenter Abfahrtscache

Der letzte erfolgreiche Abruf wird als begrenzter Abfahrtsstand in
`departures.json` gespeichert, im Container unter `/data/departures.json`. Der
Cache enthält nur die bereits gefilterten Abfahrten und den ursprünglichen
Abrufzeitpunkt, keine Geofox-Zugangsdaten und keine rohe API-Antwort. Der Pfad
lässt sich mit `--departure_cache` oder `HVV_DEPARTURE_CACHE` ändern.

`api.max_stale_age_minutes` steuert, wie lange diese Abfahrten bei einem
Geofox-Fehler nach einem Neustart noch sichtbar bleiben (Standard: fünf
Minuten). Danach werden die Zeilen ausgeblendet; Datenalter, Fehlerstatus und
nächster Versuch bleiben sichtbar. Der Abrufzeitpunkt bleibt der ursprüngliche
Zeitpunkt und wird bei einem Neustart nicht erneuert. Lesen des Caches löst
keine zusätzliche Geofox-Anfrage aus.

Die Datei `departures.key` neben dem Cache schützt ihn mit einer
HMAC-Prüfsumme. Beide Dateien haben Modus `0600`, und der Cache wird atomar
ersetzt. Beschädigte, zu große, verlinkte, fremde oder veränderte Dateien
werden ignoriert und erst nach einem erfolgreichen Geofox-Abruf ersetzt. Das
Datenverzeichnis muss dem Dienstbenutzer gehören und darf für andere nicht
schreibbar sein; sonst speichert der Dienst keinen Cache und protokolliert
eine Warnung.

Davon getrennt speichert `geofox-rate-limit.json` den Zeitpunkt der letzten
Anfrage und eine von Geofox verlangte Wartefrist, damit sie einen Neustart
übersteht. Die Datei enthält weder Abfahrten noch Zugangsdaten. Im Container
liegt sie unter `/data/geofox-rate-limit.json`.

Wenn der Cache manuell entfernt werden soll, den Dienst stoppen und
`departures.json` sowie `departures.key` löschen.

<details>
<summary>Haltestellen und Linien in der Weboberfläche ansehen</summary>

Haltestellen und Linien werden als eigene Karten gepflegt. Dadurch müssen
Nutzer kein verschachteltes JSON bearbeiten:

![Haltestellen und Linien in den Einstellungen](docs/web-stations.png)

Die vollständige Einstellungsseite:

![Einstellungen der Weboberfläche](docs/web-settings.png)

</details>

Die Eingabe unter „Name“ fragt passende Geofox-Vorschläge ab und zeigt sie
direkt darunter. Nach der Auswahl werden Name, Stadt und Geofox-ID übernommen;
ein freies Anzeige-Kürzel mit 1 bis 3 Anfangsbuchstaben wird vorgeschlagen. Die
Vorschläge sind nicht vollständig oder garantiert korrekt. Im Zweifel gilt die
[offizielle Geofox-GTI-Dokumentation](https://gti.geofox.de/).

Die Einstellungsseite enthält alle Werte aus `config.json` als Eingabefelder;
jeder Wert hat einen eigenen „Auf Standard zurücksetzen“-Button. Sie erklärt die Bereiche `api`
(Geofox-Verbindung und Abfrageverhalten), `display` (Zeitdarstellung und
Haltestellenkürzel), `night_shutdown` (Nachtzeitraum) und `stations`
(Haltestellen, Kürzel, Linien und Ziele). Vor dem Speichern prüft das Backend
die gesamte Konfiguration und gleicht die Haltestellen mit Geofox ab. Erst wenn
alles gültig ist, ändert es Dateien; ein abgelehntes Formular lässt
`config.json`, `credentials.env` und `web.env` unverändert. Zugangsdaten werden
nicht in `config.json` geschrieben und niemals in der Abfahrtsansicht
ausgegeben.

#### Sicherung und Wiederherstellung

Auf der Einstellungsseite öffnet **Sicherung & Wiederherstellung** den Bereich
`/config-backup`. Dort kann die aktive Konfiguration redigiert heruntergeladen,
eine lokale Sicherung angelegt, eine Exportdatei importiert oder ein früherer
Stand wiederhergestellt werden.

Beispielansichten aus der lokalen Entwicklung:

![Konfigurationssicherung im Webinterface](docs/config-backup.png)
![Änderungsvorschau vor der Wiederherstellung](docs/config-preview.png)

Der Import läuft in zwei Schritten:

1. **Import prüfen** kontrolliert die gesamte Konfiguration mit denselben
   Regeln wie beim Start und zeigt die alten und neuen Werte.
2. Die Bestätigungs-Checkbox setzen und **Änderungen anwenden** wählen.
   Erst dann wird gespeichert. **Abbrechen** verändert nichts.

Die Vorschau gilt zehn Minuten; höchstens 20 offene Vorschauen bleiben erhalten.
Ändert sich die aktive Konfiguration vor der Bestätigung, muss die Vorschau
erneut geprüft werden. Die Prüfung arbeitet offline. Sie bestätigt die
Konfigurationsregeln, aber nicht die Erreichbarkeit einer Haltestelle.

Exports enthalten ausschließlich API-Einstellungen, Anzeige, Nachtruhe und
Haltestellen. Geofox-Anwendungs-ID, API-Passwort, Webpasswort-Hash, Environment-
Dateien und unbekannte Zusatzfelder werden nicht exportiert. Haltestellen
können persönliche Orte erkennen lassen; vor dem Weitergeben prüfen.

<details>
<summary>Backup-Format, Aufbewahrung und Dateischutz</summary>

JSON-Exporte tragen `format: "hvv-anzeiger-config"` und `schema_version: 2`
und sind höchstens 256 KiB groß. Das Backend liest genau dieses Format; auch
interne Sicherungen tragen Schema- und Erzeuger-Version. Abgelehnt werden
Sicherungen mit einer anderen Schema-Version, Konfigurationsdateien ohne
diese Hülle, fremde Formate, unbekannte Felder, falsche Datentypen, doppelte
JSON-Schlüssel und ungültige Einstellungen. Eine `config.json` oder
exportierte Sicherung des ursprünglichen Projekts wandelt
[`hvv-anzeiger config-convert`](docs/container.md#konfiguration-des-ursprünglichen-projekts-übernehmen)
um. Zugangsdaten müssen in einer neuen Installation separat eingerichtet
werden.

Vor Änderungen über Webeinstellungen, Import/Restore und die Befehle
`config-apply` und `config-stations` wird das Original gesichert. Die
Sicherungen liegen in `var/config-backups` unter dem Verzeichnis der
Konfigurationsdatei, im Container also unter `/data/var/config-backups`. Es
bleiben höchstens zehn Dateien erhalten (maximal 512 KiB je Datei
einschließlich Versionshülle), mit Verzeichnisrechten `0700` und Dateirechten
`0600`. Interne Backups bewahren auch einen beschädigten Ausgangsstand und
möglicherweise früher versehentlich eingetragene Zusatzfelder auf. **Diese
internen Dateien nicht direkt teilen:** Für Support ausschließlich
**Redigiert exportieren** oder `config-export` verwenden. Ein beschädigtes
Backup kann nicht exportiert oder automatisch wiederhergestellt werden; ein
gültiger älterer Stand kann eine beschädigte aktive Konfiguration reparieren.

Abweichende Konfigurationsdateinamen verwenden ein eigenes
`var/config-backups-…`-Verzeichnis, damit ihre Historie nicht mit der aktiven
Standardkonfiguration vermischt wird.

Dateisperren schützen parallele Web-/CLI-Schreibvorgänge. Kandidat und Backup
werden vor dem atomaren Ersetzen auf Datenträger synchronisiert. Scheitert
Validierung, Sicherung oder Ersetzen, bleibt die aktive Datei erhalten.
Eigene temporäre Dateien eines abgebrochenen Vorgangs werden beim nächsten
Schreibvorgang bereinigt.

</details>

<details>
<summary>Sicherung und Wiederherstellung per Kommandozeile</summary>

Beispiel im laufenden Container. Dateien für Export und Import liegen dabei im
Datenverzeichnis, weil der Container nur dort schreiben darf:

```sh
docker compose exec hvv /hvv-anzeiger config-export \
  --output /data/hvv-sicherung.json
docker compose exec hvv /hvv-anzeiger config-preview \
  --file /data/hvv-sicherung.json
```

Der Export legt eine neue Datei mit `0600` an und überschreibt keine bestehende
Datei. Die Vorschau gibt `base_revision`, `candidate_revision` und die
Änderungen (`changes`) aus. Nach Prüfung der Änderungen beide Revisionswerte
unverändert übernehmen:

```sh
docker compose exec hvv /hvv-anzeiger config-apply \
  --file /data/hvv-sicherung.json \
  --base_revision WERT_AUS_DER_VORSCHAU \
  --candidate_revision WERT_AUS_DER_VORSCHAU --confirm
```

Für eine vorhandene Sicherung statt `--file` den von `config-backups`
ausgegebenen Namen mit `--backup_id NAME` bei `config-preview` und
`config-apply` verwenden. `config-export --backup_id NAME` erzeugt einen
redigierten Export dieser Sicherung. `config-backup` sichert ohne Änderung und
empfiehlt sich **vor manuellen Dateiedits**. Exit-Code 0 bedeutet Erfolg, 2
ungültige Eingabe oder fehlgeschlagenen Dateizugriff und 3 einen Konflikt. Web
und CLI verändern bei Import/Restore keine Zugangsdaten und übertragen keine
Konfiguration an Dritte. Das Backend übernimmt erfolgreiche Änderungen beim
nächsten Abruf.

</details>

#### Werte in der Weboberfläche

Die Einstellungsseite bildet die vollständige Konfiguration ab:

- `api`: Geofox-Adresse und API-Version, Aktualisierungsabstand, Timeout,
  Anzahl der sichtbaren Abfahrten, Zeitfenster für neue und veraltete Daten.
- `display`: Haltestellenkürzel, Countdown oder Uhrzeit, Einheit des
  Countdowns.
- `night_shutdown`: ein oder aus, Beginn und Ende des Nachtfensters.
- `stations`: Haltestellenkarten mit Name, Stadt, optionaler Geofox-ID,
  Anzeige-Kürzel und beliebig vielen Linien-Ziel-Kombinationen. Die
  Linienauswahl kann zusätzlich Verkehrsmittelkennung und einen Richtungs- oder
  Zielstationsfilter speichern.

Jeder Wert hat eine kurze Erklärung und einen Button „Auf Standard
zurücksetzen“. Änderungen werden erst gespeichert, nachdem die vollständige
Konfiguration validiert wurde.

Für Haltestellen empfiehlt sich dieser Ablauf:

1. „Haltestelle hinzufügen“ wählen oder eine vorhandene Karte öffnen.
2. Einen Namen eingeben und einen Geofox-Vorschlag direkt darunter auswählen.
   Stadt und Geofox-ID werden übernommen; ein freies Anzeige-Kürzel wird
   vorgeschlagen.
3. „Verfügbare Linien laden“ wählen. Die Linien sind nach Verkehrsmittel
   gruppiert; mit dem Suchfeld lässt sich eine konkrete Linie schnell finden.
4. Gewünschte Linien anklicken. Die markierten Karten zeigen die Auswahl an;
   die Zahl „x von y ausgewählt“ hilft bei der Kontrolle.
5. Für jede aktivierte Linie optional „Richtung“ oder „Zu Zielstation …“
   festlegen. „Richtung“ lässt auch Kurzläufer zu, das Ziel ist strenger.
6. Das vorgeschlagene Kürzel prüfen oder anpassen und unten „Speichern und
   prüfen“ wählen.

Die Oberfläche zeigt den nächsten Schritt direkt an: „1 · Haltestelle
auswählen“, „2 · Linien laden“, „3 · Linien auswählen“ oder „4 · Richtung/Ziel
prüfen“. Eine Richtung oder Zielstation ist optional; ohne Filter werden alle
Fahrten der ausgewählten Linie berücksichtigt.

Die Geofox-Auswahl ist der reguläre Einrichtungsweg. Unter „Route von Hand
eintragen“ lassen sich Linie und Ziel als Text angeben, falls die
Geofox-Auswahl eine Verbindung nicht anbietet.

Die Weboberfläche speichert geänderte Geofox-Zugangsdaten in `credentials.env`
mit den Dateirechten `0600`, im Container unter `/data/credentials.env`. Das
Backend liest Konfiguration und Zugangsdaten bei jedem Abruf neu und übernimmt
gültige gespeicherte Werte direkt. Nach dem Speichern erscheint eine kurze
Bestätigung in der Oberfläche; ein Neustart ist nicht erforderlich.

Die aktive Konfiguration liegt im Container unter:

```text
/data/config.json
```

Auf dem Host ist das `data/config.json`. Eine manuelle Änderung außerhalb der
Weboberfläche wird ebenfalls beim nächsten Abruf erkannt.

[`config.example.json`](config.example.json) enthält eine vollständige
Beispielkonfiguration. Pflichtfelder müssen gesetzt sein. Wird ein optionales
Feld weggelassen, gilt der hier dokumentierte Code-Default.

### API-Defaults

<details>
<summary>Felder, Standardwerte und Beispiele anzeigen</summary>

| Feld | Default | Bedeutung und Grenze |
|---|---:|---|
| `api.base_url` | Pflichtfeld | muss `https://gti.geofox.de/gti/public` verwenden |
| `api.version` | `63` | Geofox-GTI-API-Version |
| `api.refresh_seconds` | `15` | Aktualisierungsabstand; mindestens 15 Sekunden |
| `api.request_timeout_seconds` | `8` | HTTP-Zeitlimit in Sekunden; größer als 0 |
| `api.max_departures` | `5` | sichtbare Abfahrten; 1 bis 5 |
| `api.max_time_offset_minutes` | `90` | betrachteter Zeitraum ab jetzt; größer als 0 |
| `api.max_stale_age_minutes` | `5` | maximale Anzeigezeit alter Abfahrtszeilen bei einem Fehler |

`api.base_url` muss eine HTTPS-URL auf dem offiziellen Host `gti.geofox.de`
ohne eingebettete Zugangsdaten, Query-Parameter oder Fragment sein.

</details>

### Display-Defaults

<details>
<summary>Felder, Standardwerte und Beispiele anzeigen</summary>

| Feld | Default | Bedeutung und Grenze |
|---|---:|---|
| `display.show_station_label` | `true` | Haltestellen-Kürzel in Weboberfläche und Display-Daten anzeigen; bei mehreren Haltestellen ohne Kürzel nicht mehr direkt erkennbar |
| `display.time_mode` | `countdown` | `countdown` für Minuten bis Abfahrt oder `departure_time` für die Uhrzeit im Dashboard und in den Daten für Home Assistant und ESP32; `/display` zeigt immer die absolute Abfahrtszeit |
| `display.minute_unit` | `min` | Countdown-Einheit `min`, `m` oder `none`; bei `departure_time` nicht relevant |

</details>

### Nachtmodus-Defaults

<details>
<summary>Felder, Standardwerte und Beispiele anzeigen</summary>

| Feld | Default | Bedeutung und Grenze |
|---|---:|---|
| `night_shutdown.enabled` | `false` | aktiviert den Nachtmodus |
| `night_shutdown.start` | `"21:00"` | Beginn in lokaler Hamburger Zeit als `HH:MM` |
| `night_shutdown.end` | `"06:30"` | Ende als `HH:MM`; muss vom Beginn abweichen |

Der Nachtmodus ist standardmäßig ausgeschaltet. Bei Aktivierung ist der Beginn
eingeschlossen und das Ende ausgeschlossen. Zeiträume über Mitternacht und
innerhalb desselben Tages werden unterstützt.

```json
"night_shutdown": {
  "enabled": true,
  "start": "21:00",
  "end": "06:30"
}
```

Im Nachtfenster liefern `/api/smart-home` und `/api/esphome` den Zustand
`night` ohne Abfahrten und ohne Geofox-Abfrage. ESP32-Anzeigen, die ihre Daten
vom Backend beziehen, bleiben in diesem Zustand schwarz. Weboberfläche und
`/api/display` rufen weiterhin ab, wenn sie jemand öffnet.

</details>

### Haltestellen und Verbindungen

Die Bedienung im Browser steht unter [Werte in der Weboberfläche](#werte-in-der-weboberfläche).

<details>
<summary>Felder, Standardwerte und Beispiele anzeigen</summary>

| Feld | Default | Bedeutung und Grenze |
|---|---|---|
| `stations` | Pflichtfeld | mindestens eine Haltestelle |
| `stations[].name` | Pflichtfeld | Geofox-Haltestellenname |
| `stations[].city` | `"Hamburg"` | Stadt für die Haltestellensuche |
| `stations[].id` | kein Default | optionale eindeutige Geofox-ID |
| `stations[].label` | erste freie 1–3 Buchstaben des Namens | eindeutiges Anzeige-Kürzel |
| `stations[].routes` | Pflichtfeld | mindestens eine erlaubte Linie-Ziel-Kombination |
| `stations[].routes[].line` | Pflichtfeld | Linienbezeichnung, zum Beispiel `"21"` |
| `stations[].routes[].destination` | Pflichtfeld, außer bei `line_id` | erwartetes Fahrtziel oder gespeicherter Filtername |
| `stations[].routes[].line_id` | optional | Geofox-Linienkennung für multimodale Linien, zum Beispiel `"line:U2"` |
| `stations[].routes[].product` | optional | von Geofox gelieferte Verkehrsart, zum Beispiel `"UBAHN"` |
| `stations[].routes[].filter_mode` | optional | `direction` für eine Richtung oder `destination` für eine Zielstation |
| `stations[].routes[].filter_station_ids` | optional | Geofox-IDs der erlaubten Richtungs- oder Zielstationen |

Beispiel:

```json
{
  "name": "Recknitzstraße",
  "city": "Hamburg",
  "id": "Master:82015",
  "label": "R",
  "routes": [
    {
      "line": "21",
      "destination": "U Niendorf Nord"
    }
  ]
}
```

Fehlt `stations[].id`, sucht das Backend die Haltestelle bei Geofox und
speichert die gefundene ID in `stations.json`, im Container unter
`/data/stations.json`. Bei mehreren gleichnamigen Treffern muss die gewünschte
ID ausdrücklich in `config.json` eingetragen werden.

Linien und Ziele werden tolerant gegenüber Groß- und Kleinschreibung, Umlauten
und Schreibweisen wie `Straße` und `Strasse` verglichen. Ein zusätzliches
Verkehrsmittel-Präfix im Geofox-Ziel, beispielsweise `S Elbgaustraße`, wird
ebenfalls berücksichtigt.

</details>

## Fehlerverhalten und Diagnose

Die Tabelle gilt für das Backend. Wie sich ein ESP32 bei WLAN-, Zeit- und
Datenausfall verhält, steht unter
[Fehlerverhalten und Prüfung](docs/esp32-setup.md#fehlerverhalten-und-prüfung).

| Situation | Anzeige | Automatische Reaktion |
|---|---|---|
| Geofox vorübergehend nicht erreichbar | Hinweis auf veraltete Daten mit Datenalter und letztem erfolgreichen Abruf; letzter Stand bleibt sichtbar | wachsender Abstand bis maximal fünf Minuten |
| Daten älter als `api.max_stale_age_minutes` | Abfahrten verschwinden; Fehlerstatus, Datenalter und nächster Versuch bleiben sichtbar | weitere Abrufversuche |
| Geofox-Anfragelimit erreicht | veraltete Daten mit nächstem Versuch | `Retry-After` wird bis maximal eine Stunde berücksichtigt |
| Geofox lehnt die Anmeldung ab oder Zugangsdaten fehlen | Fehlerhinweis; Status `unavailable` | Abrufversuche mit wachsendem Abstand |
| Konfiguration fehlt oder ist ungültig | Fehlerhinweis; die Einstellungsseite nennt die Ursache und verweist auf die Sicherungen | keine Geofox-Abfrage |
| Nachtmodus aktiv | Daten für Home Assistant und ESP32 melden `night` | keine Geofox-Abfrage für diese Daten |
| Niemand fordert Abfahrten an | – | keine Geofox-Abfrage |

Erster Diagnoseweg:

```sh
docker compose ps
docker compose logs --tail=100 hvv
```

### Gesundheit, Monitoring und Support-Diagnose

Im Webinterface öffnet **Gesundheit & Diagnose** den Bereich `/diagnostics`. Er
zeigt den Status des Backends als lesbare Werte und als JSON, zum Beispiel
den letzten erfolgreichen Geofox-Abruf, das Datenalter und eine laufende
Wartefrist. Die vollständige Liste der Felder steht weiter unten.
**Aktualisieren** liest einen neuen Status, ohne eine Geofox-Anfrage
auszulösen.

![Gesundheit und Diagnose des Backends](docs/health-diagnostics.png)

| Zustand | JSON `status` | HTTP `/api/health` |
|---|---|---:|
| Gesund | `healthy` | 200 |
| Eingeschränkt: außerhalb der Nachtruhe fragt jemand Abfahrten ab, und die Daten sind veraltet, das Anfragelimit greift oder der letzte Abruf schlug fehl | `degraded` | 503 |
| Nicht funktionsfähig: Konfiguration ungültig, Zugangsdaten fehlen oder Geofox lehnt die Anmeldung ab | `unavailable` | 500 |

Das Backend ruft Geofox nur ab, solange jemand Abfahrten anfordert. Leerlauf
ist deshalb kein Fehler: Hat in den letzten
`max(90, 3 × api.refresh_seconds)` Sekunden niemand Abfahrten angefordert,
zählt ein alter Datenstand nicht als Einschränkung. Die geplante Nachtruhe ist
ebenfalls kein Ausfall.

`/api/health` und `/api/diagnostics` liefern dieselben festen Schlüssel mit
`schema_version: 2`: `version`, `status`, `uptime_seconds`,
`configuration_valid`, `credentials_configured`, `night_shutdown`,
`consumer_idle_seconds`, `last_successful_fetch`, `data_age_seconds`, `stale`,
`consecutive_failures`, `error_kind`, `retry_in_seconds`, `rate_limit_active`
und `rate_limit_remaining_seconds`. `/api/diagnostics` antwortet immer mit
HTTP 200, `/api/health` mit dem Statuscode aus der Tabelle. Zeitstempel sind
UTC, Dauern ganze Sekunden; unbekannte Werte sind `null`.

Diagnose und Health-API erfordern die Web-Anmeldung, bei Zugriffen aus dem
Netz zusätzlich HTTPS. Eine enge Ausnahme ist `/_healthz`: Der Pfad liefert
ausschließlich HTTP 204 und nur für Loopback-Clients; auf anderen Adressen
greift die normale Anmeldung. Damit prüft `hvv-anzeiger healthcheck` im
Container den Webprozess, ohne Statusdaten offenzulegen.

Die Statusdaten enthalten keine Zugangsdaten, Passwort-Hashes, API-Antworten,
Haltestellen-/Personendaten, Fehlertexte oder internen Pfade. Statusabfragen
sind auf insgesamt 20 pro Sekunde begrenzt (danach HTTP 429 mit
`Retry-After: 1`), haben ein Schreibtimeout von zwei Sekunden und erzeugen
keine Zugriffslogs. Es werden keine Diagnoseberichte automatisch übertragen.

Beispiele für die Überwachung stehen unter
[Health-Check und Monitoring](docs/health-monitoring.md).

### Diagnose in Home Assistant

Das [Home-Assistant-Paket](home-assistant/hvv.yaml) liest `/api/diagnostics`.
`hvv_health_url` in `/config/secrets.yaml` muss auf
`<Adresse des Backends>/api/diagnostics` zeigen, zum Beispiel
`https://hvv.example.com/api/diagnostics`. Es gilt dasselbe Webpasswort wie
für die Abfahrten.

- `sensor.hvv_diagnostics` zeigt den Status des Backends (`healthy`,
  `degraded` oder `unavailable`); die übrigen Statusfelder stehen in seinen
  Attributen.
- `binary_sensor.hvv_backend_problem` ist an, solange das Backend nicht
  `healthy` meldet oder nicht erreichbar ist. Er eignet sich für eine
  Benachrichtigungsautomation.

Die Diagnoseabfrage liest nur den Status des Backends und löst keine
Geofox-Abfrage aus. Nach einem Update Paket und Secrets abgleichen, die
HA-Konfiguration prüfen und Home Assistant neu starten; siehe
[Home-Assistant-Paket aktualisieren](docs/home-assistant.md#home-assistant-paket-aktualisieren).

## Ressourcen- und Stromverbrauch

### Backend im Container

Das Image ist rund 11 MB groß, und der Container belegte in einem Probelauf
mit Podman 12 bis 17 MB Arbeitsspeicher. Das sind Einzelmessungen auf einem
Entwicklungsrechner, keine Zusage. Für
Geofox gilt: höchstens ein Abruf je `api.refresh_seconds`, beim Standardwert
also maximal 240 Abfragen pro Stunde, und nur solange jemand Abfahrten
anfordert. Die Linienliste für die Einstellungsseite wird erst bei Bedarf
geladen und nach 15 Minuten ohne Nutzung wieder aus dem Arbeitsspeicher
entfernt.

### ESP32 mit integriertem 2,8-Zoll-Display (CYD)

Für das CYD-Board (ESP32-2432S028) mit aktivem WLAN und eingeschalteter
Hintergrundbeleuchtung sind **etwa 0,5–1,0 W am USB-Eingang** ein grober
Planungswert. Die Schätzung setzt bei 5 V eine durchschnittliche Stromaufnahme
von 100–200 mA voraus. Displayhelligkeit, Boardvariante und WLAN-Aktivität
beeinflussen den tatsächlichen Verbrauch.

Im Dauerbetrieb entspricht das etwa **0,36–0,72 kWh pro Monat** (30 Tage)
oder **4,4–8,8 kWh pro Jahr**. Netzteilverluste kommen hinzu, bei einem
Datenweg über das Backend auch der Verbrauch seines Hosts. Ein
USB-Leistungsmessgerät zwischen Netzteil und Gerät liefert den verlässlichen
Wert für das eigene Gerät.

### Spart der Nachtmodus Strom?

Ein schwarzes TFT-Bild allein senkt den Displaystrom praktisch nicht, solange
die Hintergrundbeleuchtung leuchtet. Die ESPHome-Referenzprofile enthalten eine
Backlight-Steuerung; ihre Verdrahtung steht in der
[ESP32-Anleitung](docs/esp32-setup.md). Pausierte Geofox-Abfragen reduzieren
daneben nur CPU- und WLAN-Aktivität.

## Sicherheit und Datenschutz

- Weboberfläche und Schnittstellen des Backends verlangen für Zugriffe aus dem
  Netz Anmeldung und HTTPS. HTTPS stellt entweder das Backend selbst mit
  eigenem Zertifikat bereit oder ein Reverse-Proxy wie Traefik davor. Ohne
  Passwort-Hash startet der Dienst an einer Netzadresse nicht, ohne Zertifikat
  nur mit dem ausdrücklichen Schalter für den Betrieb hinter einem Proxy.
- Die mitgelieferten Compose-Dateien veröffentlichen den unverschlüsselten
  Port des Backends nie im Netz: entweder nur auf `127.0.0.1` oder gar nicht.
- Geofox-Abfragen verwenden ausschließlich HTTPS zu `gti.geofox.de` mit
  Zertifikatsprüfung; Weiterleitungen werden nicht verfolgt.
  Die zusätzlichen Verbindungen für Home Assistant und ESPHome sind in der
  [Home-Assistant-Anleitung](docs/home-assistant.md) und der
  [ESP32-Anleitung](docs/esp32-setup.md) beschrieben.
- Geofox-Zugangsdaten stehen weder im Repository noch in Prozessargumenten.
- Der Container läuft als UID 10001 ohne zusätzliche Rechte und mit
  schreibgeschütztem Root-Dateisystem. Beschreibbar ist nur `/data`.
- Das Image enthält nur das Programm und die CA-Zertifikate, keine Shell und
  keinen Paketmanager.
- Geofox-Antworten sind auf 1 MiB begrenzt, die Linienliste auf 16 MiB.
- Schreibende Formulare sind gegen Cross-Site-Requests geschützt.
- Go-Abhängigkeiten sind in `go.mod` festgelegt und über die Prüfsummen in
  `go.sum` abgesichert. Die Werkzeuge für den Python-Code sind in
  `requirements-dev.txt` mit Versionen und SHA-256-Prüfsummen festgelegt.
- GitHub Actions prüft die Go-Abhängigkeiten mit `govulncheck` auf bekannte
  Schwachstellen.
- GitHub Secret Scanning, Push Protection, Dependabot und CodeQL sind für das
  öffentliche Repository aktiviert.

Vermutete Sicherheitslücken nicht als öffentliches Issue melden. Der vertrauliche
Meldeweg und die unterstützten Versionen stehen in [SECURITY.md](SECURITY.md).

## Projektentwicklung

Das Backend ist in Go geschrieben und folgt den
[Go Best Practices von Google](https://google.github.io/styleguide/go/best-practices).
Python gibt es im Repository nur an zwei Stellen: in der
Home-Assistant-Integration unter `custom_components/`, weil Home Assistant nur
Python-Integrationen lädt, und in den beiden ESP32-Hilfsskripten
`scripts/check_cyd_secrets.py` und `scripts/update_esphome_stations.py`, die in
der Python-Umgebung von ESPHome laufen.

### Lokal prüfen

Die wiederkehrenden Aufgaben stehen im `Makefile`; `make` listet sie auf. Mit
Go 1.27:

```sh
make check        # Formatierung, go vet, Staticcheck, Tests, Coverage, govulncheck
make test         # nur die Tests
make build        # statisches Programm nach dist/hvv-anzeiger
make serve        # Backend ohne Container auf http://127.0.0.1:8080 starten
make image        # Container-Image bauen (Docker oder Podman)
```

`make check` verlangt mindestens 95 Prozent Abdeckung in den Kernpaketen und
85 Prozent insgesamt. `make serve` verwendet die Dateien unter `data/` wie der
Container; solange `data/web.env` keinen Passwort-Hash enthält, ist die
Oberfläche dort ohne Anmeldung offen. `PORT=<Port>` wählt einen anderen Port.

Weitere Prüfungen:

```sh
make browser      # Browser-Tests (Playwright), vorher: npm ci --prefix browser
make firmware     # ESP32-Anzeigelogik auf dem Host; braucht einen C++17-Compiler
                  # und HVV_ARDUINOJSON=<ArduinoJson>/src
make esphome      # ESPHome-Profile validieren; braucht esphome und openssl
make python       # Ruff und Tests für den Python-Code
make shell        # Shell-Syntax und ShellCheck
make smoke        # Installationstest; der Compose-Teil braucht Docker auf Linux
make golden       # Sollwerte der Web- und Konfigurationstests neu schreiben
make screens      # ESP32-Bilder dieser README aus den Zeichenbefehlen erzeugen
```

Die Werkzeuge für `make python` installierst du mit
`python -m pip install --require-hashes --requirement requirements-dev.txt` in
eine eigene Umgebung. Nach `make golden` gehört der Unterschied in den
Sollwerten durchgesehen wie jede andere Änderung.

Ein Test gegen das echte Geofox läuft nur auf ausdrücklichen Wunsch und nie in
GitHub Actions. Er liest die Zugangsdaten aus `data/credentials.env`:

```sh
make live
```

### Automatische Qualitätsprüfung

Bei Pull Requests und Pushes auf `main` prüft GitHub Actions:

- Go-Formatierung, `go vet`, Tests mit Race-Detektor und die
  Coverage-Schwellen, `staticcheck` und `govulncheck`
- Container-Image und die drei Compose-Kombinationen sowie einen
  Installationstest mit Anmeldung, Passwortwechsel und Neuerstellung des
  Containers, einmal mit lokalem Port und einmal im Host-Netzwerk mit TLS
- Browser-Tests der Weboberfläche einschließlich Accessibility
- die sechs ESPHome-Profile, die ESP32-Anzeigelogik auf dem Host und die
  Geofox-Anfragen der Firmware gegen die Anfragetabelle des Backends
- das Home-Assistant-Paket und seinen Feldvertrag mit den Daten des Backends
- Ruff und die Tests für den Python-Code
- Shell-Syntax und ShellCheck

Die Schritte rufen dieselben `make`-Ziele auf wie oben. Hardwarezugriff, ein
authentifizierter Geofox-Vertragstest und die Ausstellung eines Zertifikats
durch Traefik sind in GitHub Actions nicht möglich.

### Beitragen

Beiträge sind willkommen und werden ausschließlich über einen neuen Branch und
einen Pull Request eingereicht. Einrichtung, Prüfungen, Review-Anforderungen und
Lizenzhinweise stehen in [CONTRIBUTING.md](CONTRIBUTING.md).

`main` ist geschützt: erforderliche Reviews, Code-Owner-Freigabe, erfolgreiche
CI-Prüfungen und CodeQL müssen vor dem Merge erfüllt sein.

Fehler und Funktionswünsche können als
[GitHub-Issue](https://github.com/tboock/hvv-anzeiger-go/issues) gemeldet werden.
Dabei keine Geofox-Zugangsdaten, vollständigen Umgebungsdateien oder andere
Geheimnisse veröffentlichen.

## Grenzen

- Ein Geofox-Zugang ist erforderlich; es gibt keinen öffentlichen
  zugangsdatenfreien Fallback.
- Der ESP32 zeigt Abfahrten erst mit gültiger Gerätezeit. Das Backend verlässt
  sich auf die Uhr seines Hosts.
- Wegen der Displaygröße sind maximal fünf Abfahrten sichtbar.
- Unterstützt sind die in der [ESP32-Anleitung](docs/esp32-setup.md)
  dokumentierten Boards und Displayrevisionen. Ähnlich benannte Boards können
  einen anderen Displaycontroller haben.
- Das Backend ist ein eigenständiger Container, kein Add-on für Home
  Assistant OS.
- Hinter einem Reverse-Proxy gilt die Grenze von acht gleichzeitigen Anfragen
  je Client für alle Clients zusammen, weil das Backend nur die Adresse des
  Proxys sieht.
- Die erwartete Abfahrtszeit bleibt eine Prognose.
- Verbindliche Strom-, RAM- und CPU-Werte erfordern eine Messung am konkreten
  Gerät.
- Display-Hardware und authentifizierte Geofox-Produktivantworten können in
  GitHub Actions nicht geprüft werden.
- Was noch nicht am Gerät oder im Betrieb geprüft ist, steht in den
  [Release Notes](#release-notes).

## Release Notes

### Release v0.1.0 – eigenständiger Fork mit Backend im Container

v0.1.0 ist die erste Version dieses Forks; seine Nummerierung beginnt neu.
Das Projekt heißt `hvv-anzeiger-go`, das Programm darin weiterhin
`hvv-anzeiger`.
Sie geht von Version 3.0.1 des ursprünglichen Projekts aus, dessen Versionen
[seine Release-Seite](https://github.com/Ben1991/hvv-anzeiger/releases)
beschreibt. Die ESP32-Profile und ihre Firmware sind übernommen; neu sind das
Profil `hvv-jc3248w535`, die Linienfarben des Backends in der eigenständigen
Firmware sowie für das JC3248W535 ein skaliertes Layout, ein Zeitplan für das
Display und das Wecken per Berührung.

**Neu**

- Das Backend ist ein statisch gebautes Go-Programm, `hvv-anzeiger`, in einem
  Image ohne Shell und Paketmanager. Die Befehle heißen `serve`, `init`,
  `healthcheck`, `version`, `config-export`, `config-backups`, `config-backup`,
  `config-preview`, `config-apply`, `config-stations` und `config-convert`.
  Optionen schreiben sich mit Unterstrich, zum Beispiel `--tls_certfile`.
- Drei Compose-Dateien für Docker, Podman und colima: Port nur auf dem eigenen
  Rechner, HTTPS über Traefik mit einem Zertifikat von Let's Encrypt, oder
  Host-Netzwerk mit eigenem Zertifikat. Siehe
  [Backend im Container betreiben](docs/container.md).
- `serve --plain_http` erlaubt unverschlüsseltes HTTP an einer Netzadresse für
  den Betrieb hinter einem Reverse-Proxy. Die Ankündigung per mDNS gibt es nur
  noch auf Wunsch mit `--discovery`.
- `/api/health`, `/api/diagnostics` und `/diagnostics` beschreiben das Backend
  selbst (`schema_version: 2`). Die Felder stehen unter
  [Gesundheit, Monitoring und Support-Diagnose](#gesundheit-monitoring-und-support-diagnose).
  Im Home-Assistant-Paket ist der Zustand von `sensor.hvv_diagnostics` der
  Status des Backends, dazu kommt `binary_sensor.hvv_backend_problem`.
- Der Webserver spricht HTTP/1.1 mit Keep-Alive, beantwortet überzählige
  Anfragen mit 503 und `Retry-After` und beendet sich bei SIGTERM geordnet.
- Speichern in den Einstellungen prüft erst alles und schreibt dann. Ein
  abgelehntes Formular ändert weder Konfiguration noch Zugangsdaten noch
  Webpasswort.
- Ein `Makefile` fasst Build, lokalen Start, Tests und Prüfungen zusammen.
- Das Profil `hvv-jc3248w535` für das Guition JC3248W535, ein ESP32-S3 mit
  integriertem 3,5-Zoll-Display. Es fragt Geofox wie `hvv-cyd` direkt ab und
  zeichnet das Layout um 4/3 vergrößert auf 480 × 320 Pixel, mit dem vollen
  Haltestellennamen unter dem Ziel. Statt des Titels dreht sich in der
  Kopfzeile ein Zahnrad, solange eine Abfrage läuft, nach einem Fehlschlag in
  Rot, und ein dezenter Ladebalken am unteren Rand zeigt die Zeit bis zur
  nächsten. Das Display leuchtet an wählbaren Tagen und Uhrzeiten, vorgegeben
  täglich von 06:00 Uhr bis Mitternacht; außerhalb dieser Zeit ruhen die
  Geofox-Abfragen, und eine Berührung weckt das Display für drei Minuten.
- Profile, die Geofox selbst abfragen, färben Linienschilder nach denselben
  Regeln wie das Backend. Bisher erhielt dort jede Linie das rote Busschild.
- Diese Profile schicken die Geofox-Anfrage in einem eigenen Task; Anzeige und
  Touchscreen stehen währenddessen nicht mehr etwa eine Sekunde still. Nach
  dem Start wartet die erste Abfrage, bis das WLAN verbunden ist.
- Alle ESP32-Profile färben die Zeiten einer verspäteten Abfahrt: ab einer
  Minute gelb, ab fünf Minuten rot. Bisher waren sie immer weiß.
- AKN-Linien erscheinen in Weboberfläche, Home Assistant und Firmware im
  Orange des AKN-Logos, `#F68712`; die S7 behält `#E87511`.

**Nicht kompatibel zum ursprünglichen Projekt**

- Unterstützt sind das Backend im Container und die ESP32-Profile. Der
  Anzeigedienst für ein direkt angeschlossenes Display ist entfernt, mit
  Installer, Diensten, PNG-Vorschau sowie Hardwarestatus und Neustartknopf der
  Weboberfläche.
- Das Backend liest nur sein eigenes Konfigurationsformat: Schema 2 ohne die
  sieben Einstellungen `display.spi_port`, `display.spi_device`,
  `display.gpio_dc`, `display.gpio_reset`, `display.rotate`,
  `display.bus_speed_hz` und `display.bgr`. Unbekannte Felder lehnt es auch in
  der aktiven `config.json` ab. Eine Konfiguration oder exportierte Sicherung
  des ursprünglichen Projekts wandelt
  [`config-convert`](docs/container.md#konfiguration-des-ursprünglichen-projekts-übernehmen)
  um; dessen interne Sicherungen und dessen Abfahrtscache werden nicht
  gelesen.
- Die Statusdatei `health.json`, die Variablen `HVV_HEALTH_FILE`,
  `HVV_WIFI_INTERFACE` und `HVV_FONT_DIR` sowie die Prüfung der
  Zeitsynchronisierung entfallen; das Backend verlässt sich auf die Uhr seines
  Hosts.
- Im Home-Assistant-Paket entfallen `sensor.hvv_display_error` und
  `binary_sensor.hvv_display_problem`.

**Unverändert**

- Seiten und Routen der Weboberfläche sowie `/api/smart-home`, `/api/esphome`,
  `/api/departures` und `/api/display`; das Display-Datenmodell für ESP32
  bleibt Schema 1.
- `web.env`, `credentials.env` und das Datenverzeichnis.
- Die native Home-Assistant-Integration sowie Anschlüsse und Einstellungen der
  fünf übernommenen ESPHome-Profile.
- Der Nachtmodus pausiert die Daten für Home Assistant und ESP32.

**Noch nicht geprüft**

- die Ausstellung eines echten Zertifikats durch Traefik; die Weiterleitung
  selbst ist mit Podman geprüft
- die Erkennung durch eine echte Home-Assistant-Instanz
- ein ESP32 mit dem Profil `hvv-direct` gegen das Backend, mit eigenem
  Zertifikat oder über Traefik
- beim Profil `hvv-jc3248w535` OTA-Updates, Nachtabschaltung und Dauerbetrieb;
  an einem Board geprüft sind Anzeige, Abfahrten, das skalierte Layout mit
  Zahnrad und Ladebalken, die Verspätungsfarben sowie Zeitplan und Wecken per
  Berührung
- der Dauerbetrieb unter Linux sowie Docker Desktop und colima

## Haftungsausschluss

Dieses unabhängige Open-Source-Projekt wird ohne Zusicherung einer bestimmten
Eigenschaft oder dauerhaften Verfügbarkeit bereitgestellt. Fahrplandaten,
Echtzeitprognosen und Störungshinweise stammen von externen Anbietern und können
unvollständig, verspätet oder fehlerhaft sein. Die Anzeige ist deshalb nicht als
alleinige Grundlage für zeitkritische Reiseentscheidungen gedacht; im Zweifel
die offiziellen hvv-Auskünfte prüfen.

Installation, elektrische Verdrahtung und Betrieb erfolgen in eigener
Verantwortung. Vor Arbeiten an Board, Display und Verkabelung die
Stromversorgung trennen und die Vorgaben der jeweiligen Hardwarehersteller
beachten. Betreiber
sind selbst dafür verantwortlich, die für ihren Geofox-Zugang geltenden
Nutzungs-, Kennzeichnungs- und Datenschutzbedingungen einzuhalten.

Soweit gesetzlich zulässig, haften die Projektverantwortlichen nicht für Schäden
oder Folgeschäden aus Nutzung, Nichtverfügbarkeit oder Fehlfunktion der Software
und der angezeigten Daten. Zwingende gesetzliche Haftung, insbesondere für
Vorsatz, grobe Fahrlässigkeit sowie Schäden an Leben, Körper oder Gesundheit,
bleibt unberührt. Dieser Hinweis ist keine Rechtsberatung.



## Lizenz und Unterstützung

### Lizenz

Copyright © 2026 Benjamin Maier für das ursprüngliche Projekt.
Copyright © 2026 Thorsten Boock für die Änderungen in diesem Fork.

Dieses Projekt ist freie Open-Source-Software unter der
[GNU General Public License Version 3](LICENSE), ausschließlich Version 3
(`GPL-3.0-only`).

Die GPL erlaubt Nutzung, Kopieren, Veränderung, Weitergabe und kommerzielle
Nutzung. Bei einer Weitergabe müssen insbesondere korrespondierender Quellcode,
Änderungs-, Copyright- und Lizenzhinweise bereitgestellt beziehungsweise
erhalten werden. Weitergegebene abgeleitete Werke müssen ebenfalls unter
GPL-3.0 lizenziert werden.

Eine zusätzliche Zustimmung ist für Nutzungen innerhalb der GPL nicht
erforderlich. Abweichende Lizenzbedingungen benötigen eine separate schriftliche
Vereinbarung mit den jeweiligen Rechteinhabern. Die GPL enthält einen
Gewährleistungs- und Haftungsausschluss; ergänzend gilt der oben dokumentierte
Haftungsausschluss.

### Dank und Unterstützung

Der HVV-Anzeiger stammt von Benjamin Maier
([@Ben1991](https://github.com/Ben1991)). Anzeige, Weboberfläche,
ESP32-Firmware und Home-Assistant-Anbindung gehen auf seine Arbeit zurück.
Wer das Projekt unterstützen möchte, unterstützt ihn:

[Benjamin Maier auf Ko-fi unterstützen](https://ko-fi.com/bema1991)

Eine Unterstützung hat keinen Einfluss auf Geofox-Zugang, Funktionen oder
Updates. Die erteilten Geofox-Zugangs- und Nutzungsbedingungen haben Vorrang.
Ob eine öffentliche Finanzierung oder Spendeneinbindung damit vereinbar ist,
muss der Betreiber im Zweifel vorab mit dem Schnittstellenanbieter klären.
