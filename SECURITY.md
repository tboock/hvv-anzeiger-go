# Sicherheitsrichtlinie

## Unterstützte Version

| Version | Unterstützt |
|---|---|
| `v0.1.x` (noch nicht veröffentlicht) | Ja, ab Veröffentlichung |
| `main` (Entwicklungsstand) | Ja, sofern nicht anders angegeben |

Dieses Repository ist ein Fork mit eigener Versionszählung. Die Versionen
`V1` bis `V3.0.1` stammen aus dem Ursprungsprojekt
[Ben1991/hvv-anzeiger](https://github.com/Ben1991/hvv-anzeiger/releases) und
werden hier nicht unterstützt.
Sicherheitskorrekturen werden für die in der Tabelle unterstützten Versionen und
den aktuellen Stand von `main` bereitgestellt, soweit die jeweilige Korrektur auf
diese Versionen anwendbar ist.
Ältere Commits, Forks und lokal veränderte Installationen werden nicht separat
unterstützt.

## Abgedeckte Systeme

Die Richtlinie umfasst das Backend im Container, die ESPHome-Firmware für CYD
und externe Displays sowie die mitgelieferte HVV-Integration und das
REST-Paket für Home Assistant.

- Der Webdienst des Backends schützt Konfiguration und Verwaltungszugriffe mit
  Authentifizierung. Aus dem Netz ist er nur über HTTPS erreichbar: entweder
  spricht das Backend selbst TLS mit eigenem Zertifikat, oder ein
  Reverse-Proxy davor übernimmt TLS. Unverschlüsselt spricht das Backend an
  einer Netzadresse nur mit dem ausdrücklichen Schalter `--plain_http`, der
  für die Strecke zwischen Proxy und Backend gedacht ist. Die mitgelieferten
  Compose-Dateien veröffentlichen diesen Port nie im Netz. Home Assistant
  prüft das Zertifikat.
- Das eigenständige CYD ruft Geofox per HTTPS mit Zertifikatsprüfung ab. Die
  lokale ESPHome-API und OTA-Updates verwenden die konfigurierte Verschlüsselung.
- Geofox- und WLAN-Zugangsdaten, API-Schlüssel und TLS-Privatschlüssel gehören
  ausschließlich in die dafür vorgesehenen lokalen Dateien. Fehler, durch die
  Geheimnisse offengelegt oder Authentifizierung, TLS-Prüfung oder
  Firmware-Update-Schutz umgangen werden können, bitte vertraulich melden.

## Sicherheitslücke vertraulich melden

Eine vermutete Sicherheitslücke bitte nicht in einem öffentlichen Issue, einer
Diskussion oder einem Pull Request veröffentlichen. Stattdessen auf der
GitHub-Seite dieses Repositorys unter **Security → Advisories → Report a
vulnerability** einen privaten Bericht erstellen:

<https://github.com/tboock/hvv-anzeiger-go/security/advisories/new>

Der Bericht sollte enthalten:

- betroffene Version oder Commit-ID,
- verständliche Beschreibung und mögliche Auswirkungen,
- reproduzierbare Schritte oder einen kleinen Proof of Concept,
- bekannte Voraussetzungen und mögliche Abhilfen,
- eine Kontaktmöglichkeit für Rückfragen.

Keine echten Geofox-Zugangsdaten, WLAN-Passwörter oder andere Geheimnisse
übermitteln. Wurde ein Geheimnis offengelegt, muss es beim zuständigen Anbieter
widerrufen oder geändert werden; das Entfernen aus Git allein macht es nicht
wieder sicher.

Der Eingang soll nach Möglichkeit innerhalb von sieben Tagen bestätigt werden.
Zeitpunkt und Umfang einer Korrektur hängen von Schweregrad, Reproduzierbarkeit
und verfügbarer Wartungskapazität ab. Dies ist keine garantierte Reaktionszeit
und kein Bug-Bounty-Programm.

## Koordinierte Veröffentlichung

Details erst veröffentlichen, nachdem eine Korrektur oder eine abgestimmte
Abhilfe verfügbar ist. Der Melder erhält, soweit praktikabel, Gelegenheit zur
Prüfung und kann auf Wunsch in der Veröffentlichung genannt werden.

Untersuchungen in gutem Glauben sollten ausschließlich eigene Systeme und
Testzugänge verwenden, keine Fahrgast- oder Drittdaten abrufen, den Geofox-Dienst
nicht belasten und keine Verfügbarkeit beeinträchtigen. Maßgeblich bleiben die
Nutzungsbedingungen der betroffenen Dienste.

## Abgrenzung

Fehler in Geofox, HVV-Daten oder fremder Hardware liegen außerhalb der Kontrolle
dieses Projekts. Sicherheitsprobleme dieser Anbieter bitte zusätzlich über deren
offizielle Meldewege melden. Normale Programmfehler ohne Sicherheitsauswirkung
gehören in ein öffentliches
[GitHub-Issue](https://github.com/tboock/hvv-anzeiger-go/issues/new).
