# Gesundheit und Monitoring des Backends

Das Backend beschreibt seinen eigenen Zustand: ob Konfiguration und
Geofox-Zugangsdaten vorhanden sind, wann der letzte Abruf gelang und ob ein
Anfragelimit greift. Die Abfrage des Status löst keinen Geofox-Abruf aus.
Dieselben Werte zeigt die Weboberfläche unter **Gesundheit & Diagnose**
(`/diagnostics`).

## Healthcheck des Containers

`compose.yaml` prüft den Dienst mit `hvv-anzeiger healthcheck`. Der Befehl
fragt `/_healthz` auf `127.0.0.1` ab und endet nur bei HTTP 204 mit Status 0.
Mit konfiguriertem TLS spricht er HTTPS und akzeptiert genau das Zertifikat aus
`HVV_WEB_TLS_CERTFILE`. `/_healthz` antwortet nur Clients auf demselben Rechner
ohne Anmeldung; für alle anderen gilt die normale Anmeldung.

```sh
docker compose ps
docker inspect --format '{{.State.Health.Status}}' "$(docker compose ps -q hvv)"
docker compose exec hvv /hvv-anzeiger healthcheck; echo "Status: $?"
```

Der Healthcheck zeigt, dass der Webdienst antwortet. Ob Abfahrten abgerufen
werden können, zeigt er nicht; dafür ist `/api/health` da.

## Status über HTTPS abfragen

`/api/health` verlangt die Anmeldung der Weboberfläche und antwortet je nach
Status mit einem anderen HTTP-Code. `/api/diagnostics` liefert denselben Inhalt
immer mit HTTP 200, damit Home Assistant die Felder auch bei einem Problem
auswerten kann.

```sh
curl --silent --show-error --user hvv-anzeiger \
  --cacert /pfad/zur/ca.pem \
  --write-out '\nHTTP %{http_code}\n' \
  https://<Zertifikats-Hostname>:8080/api/health
```

`curl` fragt das Webpasswort ab. Das Passwort nicht in der Befehlszeile oder in
Skripten ablegen; für ein Monitoring-System dessen Mechanismus für Geheimnisse
verwenden. `--cacert` entfällt, wenn das System der ausstellenden CA bereits
vertraut. Die TLS-Prüfung nicht abschalten.

| `status` | HTTP-Code von `/api/health` | Bedeutung |
|---|---|---|
| `healthy` | 200 | Das Backend arbeitet. Auch ohne Abnehmer ist es `healthy`: Es ruft Geofox nur ab, wenn jemand die Abfahrten anfordert. |
| `degraded` | 503 | Außerhalb der Nachtruhe fragt jemand die Abfahrten ab, und die Daten sind veraltet, der letzte Abruf schlug fehl oder Geofox hat eine Pause verlangt. |
| `unavailable` | 500 | Die Konfiguration ist ungültig, die Geofox-Zugangsdaten fehlen oder Geofox lehnt die Anmeldung ab. Das Backend kann erst nach einer Korrektur wieder arbeiten. |

Die drei Statusrouten nehmen zusammen höchstens 20 Anfragen pro Sekunde an.
Darüber antworten sie mit HTTP 429 und `Retry-After: 1`.

## Felder

Die Antwort ist ein JSON-Objekt mit `schema_version` 2.

| Feld | Inhalt |
|---|---|
| `version` | Version des Backends |
| `status` | `healthy`, `degraded` oder `unavailable` |
| `uptime_seconds` | Laufzeit des Dienstes in Sekunden |
| `configuration_valid` | `config.json` ist lesbar und gültig |
| `credentials_configured` | Geofox-Anwendungs-ID und -Passwort sind hinterlegt. Ob Geofox sie annimmt, zeigt `error_kind`. |
| `night_shutdown` | Die konfigurierte Nachtruhe ist gerade aktiv |
| `consumer_idle_seconds` | Sekunden seit der letzten Abfrage der Abfahrten; `null`, wenn seit dem Start niemand gefragt hat |
| `last_successful_fetch` | Zeitpunkt des letzten erfolgreichen Geofox-Abrufs in UTC, sonst `null` |
| `data_age_seconds` | Alter der Abfahrtsdaten in Sekunden, sonst `null` |
| `stale` | Es gibt keine Daten, sie sind älter als zwei Abfrageintervalle oder der letzte Abruf schlug fehl |
| `consecutive_failures` | Anzahl der Fehlversuche in Folge |
| `error_kind` | Art des letzten Fehlers: `none`, `technical`, `temporary`, `rate_limit` oder `authentication` |
| `retry_in_seconds` | Sekunden bis zum nächsten möglichen Abruf |
| `rate_limit_active` | Geofox hat eine Pause verlangt, die noch läuft |
| `rate_limit_remaining_seconds` | Restdauer dieser Pause in Sekunden |

Die Antwort enthält keine Zugangsdaten, Dateipfade oder Antworten von Geofox.

Eine Besonderheit nach einem Neustart: Eine von Geofox verlangte Pause bleibt
über den Neustart hinweg wirksam. `rate_limit_active` zeigt sie aber erst an,
nachdem der erste Abruf deshalb zurückgestellt wurde.

## Home Assistant

Das REST-Paket `home-assistant/hvv.yaml` liest `/api/diagnostics` und stellt
den Status als `sensor.hvv_diagnostics` und
`binary_sensor.hvv_backend_problem` bereit. Einrichtung und Hinweise zum Update
stehen in der [Home-Assistant-Anleitung](home-assistant.md#alternative-yaml-paket-und-rest-sensor).

## Prüfstand

Statusregeln, HTTP-Codes und das Anfragelimit sind durch Tests des Backends
abgedeckt. Der Healthcheck im laufenden Container wurde mit Podman ausgeführt,
ohne Zertifikat und hinter Traefik; mit Docker und mit eigenem Zertifikat
prüft ihn der Installationstest der CI.
