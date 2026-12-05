# Test data of the firmware host tests

`../doc.go` describes the two test tiers that read these files.

One input of the second tier lives elsewhere: the request table of the
backend's Geofox client, `../../geofox/testdata/requests.json`.
`tests/firmware/test_geofox.cpp` checks the firmware's signatures and request
texts against it, so a change of that table is also a statement about the
firmware.

- `inputs.json`: what the producer of the backend is given for the snapshot and for every rendering case (`visual.cases`), the changes applied to each payload afterwards (`payload_overrides`) and the state of the device. `assertions` states in words the rules that `../operations_test.go` checks on the draw operations; no test reads that list. Edit the file by hand.
- `snapshot.json`: the display payload that `tests/firmware/test_board.cpp` reads. It is byte for byte what the producer builds from `snapshot` in `inputs.json`.
- `cases/<name>.input.json`: what `tests/firmware/render_board.cpp` is given for a case, without the glyph metrics. The test merges `metrics.json` under the key `metrics` before it runs the program.
- `cases/<name>.ops.json`: the draw operations `Board::draw` produces for that input, one per line.
- `metrics.json`: glyph advances per `<bold 0|1>:<size 8..25>` of the fonts pinned in `fonts.json`, as ESPHome renders them (FreeType, whole pixels, no kerning).
- `fonts.json`: SHA-256 and size in bytes of the font files the advances were measured from.

## Changing the files

- After an intended change of the display payload, `go test ./internal/firmwaretest` reports how `snapshot.json` and `cases/<name>.input.json` differ from what the producer builds. Bring the files in line with the reported payload and adapt `tests/firmware/test_board.cpp` if it expects other departures.
- After an intended change of the firmware's drawing code, record the draw operations again in the repository root and review the difference:

  ```sh
  HVV_ARDUINOJSON=<ArduinoJson>/src go test -tags firmware ./internal/firmwaretest -update
  ```

- A new case needs an entry in `visual.cases` of `inputs.json`, its `cases/<name>.input.json` and operations recorded with `-update`.
- After a change of a font, measure the advance of every glyph listed in `metrics.json` again, update `metrics.json` and `fonts.json`, and record the draw operations again.
