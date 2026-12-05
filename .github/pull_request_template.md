## Ticket / Referenz

<!-- Jira-Ticket, GitHub-Issue oder andere Referenz verlinken. -->

- Referenz:

## Kontext

<!-- Welches Problem oder welcher Bedarf wird adressiert? Warum ist die Änderung nötig? -->

## Änderungen

<!-- Die wichtigsten fachlichen und technischen Änderungen als kurze Liste. -->

-

## Produktwirkung

<!-- Was ändert sich für Nutzer, Betreiber oder Mitwirkende?
Bei keiner sichtbaren Wirkung ausdrücklich angeben. -->

## Risiken und Grenzen

<!-- Bekannte Risiken, Einschränkungen, Kompatibilität, Datenschutz,
Sicherheit und bewusst ausgeschlossene Punkte. -->

## Verifikation

<!-- Nur tatsächlich ausgeführte Prüfungen markieren. Nicht anwendbare Punkte entfernen oder erklären. -->

- [ ] `gofmt -l .` und `go vet ./...`
- [ ] Tests (`go test -race ./...`)
- [ ] Coverage (`scripts/check-coverage.sh`)
- [ ] `staticcheck` und `govulncheck`
- [ ] ShellCheck beziehungsweise Shell-Syntax
- [ ] Container-Build
- [ ] Browsertests (`npm test --prefix browser`)
- [ ] ESPHome-Profile (`scripts/check-esphome.sh`) und Firmware-Host-Tests
- [ ] Ruff und Python-Tests (nur HA-Integration und ESP32-Hilfsskripte)
- [ ] Manuelle Prüfung
- [ ] Test am Gerät (ESP32, Home Assistant); Gerät und Profil nennen

Ausgeführte Befehle und Ergebnisse:

```text

```

## Screenshots oder Beispiele

<!-- Bei sichtbaren Änderungen Vorher-/Nachher-Bilder oder ein nachvollziehbares
Beispiel ergänzen. Andernfalls „Nicht erforderlich“. -->

## Offene Punkte

<!-- Bekannte Folgearbeiten oder „Keine“. -->

## Review-Hinweise

<!-- Worauf sollen Reviewer besonders achten? -->
