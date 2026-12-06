// Package firmwaretest ties the ESP32 firmware to the backend: the display
// payload that the backend produces to the firmware that consumes it, and the
// Geofox requests of the firmware to those of the backend.
//
// The package holds tests only. They feed the C++ host tests under
// tests/firmware and come in two tiers.
//
// The first tier runs with every "go test ./..." and needs no compiler. It
// rebuilds the payloads with the producer of the backend from the inputs in
// testdata/inputs.json and compares them with the recorded files: the
// snapshot that tests/firmware/test_board.cpp reads and the input of each of
// every rendering case. It also checks that the recorded draw operations
// still say what the cases are meant to show, and that the fonts are the ones
// the frozen glyph advances in testdata/metrics.json were measured from.
//
// The second tier is built with the tag "firmware". It compiles the host
// programs of the firmware with a C++17 compiler and ArduinoJson, runs the
// protocol tests, renders every case with the firmware's own drawing code and
// compares the draw operations with testdata/cases/<name>.ops.json. It also
// runs the firmware's own Geofox client against the request table of the
// backend's client, internal/geofox/testdata/requests.json: the firmware must
// sign every request of the table like the backend, and build the same
// request text for those requests that it can express. The two clients are
// separate implementations; the shared table keeps them from drifting apart:
//
//	git clone --depth 1 --branch v7.4.3 https://github.com/bblanchon/ArduinoJson.git /tmp/arduinojson
//	HVV_ARDUINOJSON=/tmp/arduinojson/src go test -tags firmware ./internal/firmwaretest
//
// HVV_ARDUINOJSON names the src directory of ArduinoJson; without it the
// second tier is skipped. CXX names the compiler and defaults to g++. After an
// intended change of the firmware's drawing code, record the new operations
// with
//
//	HVV_ARDUINOJSON=/tmp/arduinojson/src go test -tags firmware ./internal/firmwaretest -update
//
// and review the difference like any other change. No pixels are compared:
// the recorded operations pin the layout.
//
// The first tier also draws the recorded operations of every case into a
// picture, with the circle and triangle algorithms of ESPHome's display
// component and the DejaVu fonts of esphome/fonts. The text is rasterized
// without FreeType's hinting, so its edges differ slightly from the device;
// positions and baselines are those of the firmware. The screens of README.md
// are drawn this way from the cases "readme" and "readme-large", in the
// colors their boards can show:
//
//	go test ./internal/firmwaretest -run TestReadmeScreens -readme
//
// "make screens" runs exactly this. Without -readme the test only checks
// that the pictures exist in the size of their screens.
//
// testdata/README.md describes every file and how to change it.
package firmwaretest
