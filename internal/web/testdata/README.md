# Test data of internal/web

`TestScenarios` plays every scenario under `scenarios/` against a server in a
temporary directory and compares what the server answers with the
expectations under `golden/`. The clock is the one of `testing/synctest`,
Geofox is the stand-in of `geofoxtest`, and all credentials and tokens are
made up.

| Path | Content |
| --- | --- |
| `config.json` | The hand-written configuration most tests start from. |
| `configs/` | Further configurations of scenarios. |
| `geofox/` | Answers of the Geofox stand-in that several scenarios share. |
| `scenarios/<group>.json` | What happens: written by hand. |
| `golden/<group>/<id>.txt` | What the server answered: written by `-update`. |
| `golden/pages/` | Pages that the files above refer to: written by `-update`. |

## Scenarios

A scenario has an `id` that starts with the name of its file, a `description`,
a `setup` and `steps`.

`setup` describes the server before the first step:

- `clock`: the time, in RFC 3339.
- `config`: the file below this directory that becomes `config.json`; without
  it there is no configuration.
- `web_password` and `password_hash`: the web password and its hash; without
  them the web interface is open.
- `must_change_password`: the password has to be replaced first.
- `device_token`: the token of the feed for ESP32 boards; without it the feed
  is closed.
- `geofox_credentials`: `user` and `password` of `credentials.env`; without
  them there is no such file.

Every step is one of the following. A `note` says what it is about and is
copied to the expectations.

- `request`: a request to the server, with `method` and `path`. `password`
  sends HTTP Basic credentials (`user` replaces the user name), `bearer` a
  device token, `headers` further lines of the form `Name: value`. `remote` is
  the address of the client instead of the local machine. The body is either
  a `form`, whose fields are sent in the order given, or a `body` text
  (`latin1` sends one byte per character); `content_length` announces another
  length than the true one.
- `geofox`: how Geofox answers from now on, as a list. An entry names an
  `endpoint` and its answer: `status` (200 if omitted), `headers` and one of
  `body`, `json` and `file`. Several entries for one endpoint are given in
  turn, the last one repeats, and an endpoint keeps its answers until a later
  step names it again. `{"unreachable": true}` cuts the connection instead,
  until the next list. Next to a `request` the list applies before the request
  is sent. Without any script Geofox knows no departures and no other
  endpoint.
- `advance_clock`: lets that many seconds pass.
- `write_file`: writes `content` to the file `name` of the data directory,
  behind the back of the server.
- `repeat`: sends the previous request again, that many times. Only the
  statuses of the answers are compared.

A form value is a text, or an object: `{"json": …}` sends the value as compact
JSON (`"indent": true` indents it), `{"text": …, "pad_to": n}` fills the text
with spaces up to `n` bytes.

Paths, bodies and the texts of forms may contain placeholders:

| Placeholder | Stands for |
| --- | --- |
| `{{csrf}}` | the token of the forms of the server |
| `{{foreign csrf}}` | a token the server did not issue |
| `{{revision}}` | the revision of `config.json` as it is now |
| `{{token}}` | the token of the preview the server showed last |
| `{{backup N}}` | the name of the Nth private backup, oldest first |

## Expectations

For every request the file of the scenario holds the status, the headers that
differ between answers, the calls to Geofox the request caused, and the body:

- A page is described by its title, the class of its body, its notices and
  the error markers of its fields. The rest of its `main` element is an
  outline in a file under `golden/pages/`, which is named after the title and
  a digest of the content, so that equal pages share a file.
- A JSON document is shown indented, with its keys in the order they were
  sent. A board that the document carries as HTML follows as an outline.

After every request that is not a GET, `files:` shows `config.json`,
`credentials.env`, `web.env` and the private backups: `none`, `as at the
start`, `as after exchange N`, or the content.

Values that differ from run to run are replaced: the token of the forms
(`CSRF`), the tokens of previews (`TOKEN OF PREVIEW N`), the current revision
of the configuration (`REVISION OF CONFIG.JSON`), the random end of backup
names (`SUFFIX`), and the salt and digest of a password hash, which are
replaced with the password that the hash verifies. Scripts are named by the
file under `assets/` they come from.

## Changing the expectations

If an answer changes on purpose, write the expectations again and review the
difference like any other change:

    go test ./internal/web -run TestScenarios -update
    git diff -- internal/web/testdata/golden

`-update` writes what the server answers now, whatever that is, and removes
files that no scenario refers to any more. It is never used in CI.

Some rules are not recorded but written into the test, and hold for every
answer: the security headers, 401 with the right challenge for a request
without valid credentials, a `Location` for exactly the redirects, pages that
are pages and JSON that is JSON, and no secret and no path of the data
directory in any body. An answer that breaks one of them fails the test, and
`-update` does not write expectations for its scenario.
