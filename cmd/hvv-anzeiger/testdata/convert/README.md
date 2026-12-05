# Documents of the original project

Inputs and expected outputs of `config-convert`, which turns a configuration
of the original project, Ben1991/hvv-anzeiger, into the current format.

| File | Content |
| --- | --- |
| `upstream-config.json` | Example configuration of its last release, 3.0.1 |
| `upstream-export.json` | The same settings as that release exported them |
| `upstream-minimal.json` | An exported backup with nothing but the required settings |
| `rotated.json` | A configuration file with changed settings of the wired display |
| `unknown-field.json` | An exported backup with a field outside the schema |
| `current.json` | A backup that this project exported, in schema 2 |
| `garbage.json` | No JSON |

`<name>.converted.json` is what `config-convert` must print for `<name>.json`:
the same settings without `spi_port`, `spi_device`, `gpio_dc`, `gpio_reset`,
`rotate`, `bus_speed_hz` and `bgr`, in schema 2 and with every optional
setting written out. Keep the inputs as the original project wrote them.
