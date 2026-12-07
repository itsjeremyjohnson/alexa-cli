# alexa-cli

`alexa` is a command-line tool for the devices, rooms and routines on an Amazon Alexa account. It calls the same web API the Alexa app uses, signed in with cookies copied from your browser.

It is unofficial. Amazon does not document this API, so a change on their side can break any command without notice.

## What it does

- List smart-home endpoints, or Echo and Fire TV devices with `--alexa`.
- Rename, forget or deregister devices, and start device discovery.
- List, create, rename and delete groups (rooms), and add, remove or replace their members.
- List routines with their status and trigger phrases, and delete a routine. One request returns at most 1,000 routines; the tool warns when it gets a full page.
- Print JSON with `--json` for scripting. The output is always valid JSON.
- Run in read-only mode with `--read-only` or `ALEXA_READ_ONLY=1`, which refuses every command that can change the account.
- Print its version, commit and build date with `alexa version`.

## Install

Requires Go 1.23 or newer. The module has no dependencies outside the standard library. `go.mod` names Go 1.27.4 as its toolchain, so Go downloads that release for the build. It has fixes for security bugs in the HTTP and TLS packages of earlier 1.27 releases.

```sh
go install github.com/itsjeremyjohnson/alexa-cli/cmd/alexa@latest
```

Or build from a clone:

```sh
git clone https://github.com/itsjeremyjohnson/alexa-cli.git
cd alexa-cli
go build -o alexa ./cmd/alexa
```

## Sign in

The tool has no login of its own. It reuses a browser session.

1. Sign in at https://alexa.amazon.com, or `https://alexa.<your domain>` such as `alexa.amazon.co.uk`.
2. Open DevTools, go to the Network tab and reload the page. Right-click a request to the Alexa site and choose **Copy as cURL (bash)**.
3. Pipe the copied request into the tool:

   ```sh
   pbpaste | alexa cookies import                        # macOS
   xclip -selection clipboard -o | alexa cookies import  # Linux
   ```

4. Check that the session works:

   ```sh
   alexa session check
   ```

`cookies import` makes no network request. It writes `~/.config/alexa-cli/cookies.txt` with mode 0600, in a directory created with mode 0700. It prints the cookie names it saved, never their values. Use `--out FILE` or `ALEXA_COOKIES_FILE` to write somewhere else.

That file holds your whole Amazon session. Anyone who reads it can act as you on Amazon until the session ends. Keep it out of Git, backups you share, and screenshots. When a command reports that the session expired, sign in again and repeat the import.

## Usage

```sh
alexa devices list
alexa devices list --alexa
alexa groups list
alexa groups create "Living Room" lamp "tv"
alexa groups add "Living Room" "Floor Lamp"
alexa devices rename "Kitchen Echo" "Kitchen"
alexa routines list --json
```

Run `alexa --help` for every command, `alexa help <group>` such as `alexa help groups` for one group, or `alexa help <command>` such as `alexa help devices forget` for one command's flags and examples. `alexa <command> --help` works too.

### Naming devices and groups

Wherever a command takes `<device>`, `<member>` or `<group>`, you can pass an id, an exact name in any case, or a part of a name that matches only one item.

A device is a smart-home endpoint, an Alexa device (Echo, Fire TV), or both when the endpoint carries the Alexa device's serial number. It matches its endpoint id, appliance id or serial number, and its endpoint name or Alexa-device name. Every command uses the same rule: an exact id beats an exact name, and an exact name anywhere beats a partial name anywhere. More than one match at that level is an error that lists the candidates. `devices rename` uses the Alexa app's REST call when the device has an Alexa-device half, and `SetEndpointFriendlyName` otherwise.

An id-shaped argument (`amzn1.…` or a UUID) that no list shows is used as given. Except for `devices rename` and the destructive commands, which always check the lists, a command whose arguments are all id-shaped makes no list request first.

The destructive commands (`devices forget`, `devices deregister`, `groups replace` and `groups delete`) accept only an exact id or exact name for their target. `groups replace` applies the same rule to its members, because one wrong member removes every other device from the group. When you pass part of a name, these commands list the names that contain it and stop.

### Destructive commands need `--yes`

Without `--yes`, `devices forget`, `devices deregister`, `groups replace`, `groups delete` and `routines delete` print what they would do and exit with code 2. Run the command once without `--yes` to check the target, then again with it.

`devices deregister` is hard to undo, and its request shape has not been tested against a live account. Commands marked experimental in `--help` (`routines delete`, and renaming a non-Echo endpoint) have the same caveat.

### Global flags

Flags can go before or after the command.

| Flag | Meaning |
| --- | --- |
| `--domain DOMAIN` | Amazon domain. Default `amazon.com`, or `ALEXA_DOMAIN`. |
| `--cookies FILE` | Cookie file. Default `ALEXA_COOKIES_FILE`, then `~/.config/alexa-cli/cookies.txt`. |
| `--cookie name=value` | Add one cookie. Repeatable. |
| `--base-url URL` | Send requests to this URL instead of `https://alexa.<domain>`. |
| `--user-agent UA` | Override the User-Agent header. |
| `--timeout DURATION` | Give up on one request attempt after this long, such as `10s`. Default `30s`. |
| `--json` | Print JSON. Progress messages go to stderr so stdout stays parseable. |
| `--verbose` | Print one line per request to stderr with method, path, status, protocol, connection reuse, connect time, time to first byte, total time, body size and attempt number, then the total wall time and request count. |
| `--read-only` | Refuse every command that can change the account. `ALEXA_READ_ONLY=1` does the same. |
| `--version` | Print the version and exit. |

### Command flags

These flags belong to one command. Passing one to another command is a usage error (exit 2).

| Flag | Command | Meaning |
| --- | --- | --- |
| `--alexa` | `devices list` | List Echo, Fire TV and other Alexa devices instead of smart-home endpoints. |
| `--allow-dms` | `devices forget` | Allow forgetting a DMS-backed device (Echo, Fire TV). |
| `--reason TEXT` | `devices deregister` | Send a deregistration reason. |
| `--yes` | `devices forget`, `devices deregister`, `groups replace`, `groups delete`, `routines delete` | Confirm a destructive command. |
| `--out FILE` | `cookies import` | File to write. |

`--base-url` must be an https URL on the Amazon domain, or a loopback address such as `http://127.0.0.1:8080` for a local test server or proxy. Any other host is refused, because the tool would send it your Amazon cookies.

A flag that takes a value never takes a following `--flag` as that value. `--reason --yes` is an error, not a reason of "--yes". To pass a value that starts with `--`, write `--reason=--text`.

### Read-only mode

`--read-only`, or `ALEXA_READ_ONLY` set to `1` or `true`, refuses with exit 2, before any request, every command except `endpoints`, `session check`, `devices list`, `groups list`, `routines list` and `version`. The HTTP client is read-only too: it refuses any REST call other than GET and any GraphQL document other than a query before sending it. Use it for scripts and agents that must never change the account.

### Speed and reliability

`devices list` and name resolution request a trimmed `CustomerSmartHome` selection, about 58 KB instead of 330 KB on a 76-endpoint account. `devices list --json` still prints Amazon's full response. If Amazon rejects the trimmed selection, the tool retries once with the full one and says so under `--verbose`.

A command that needs several lists, such as `devices rename` or `groups add`, fetches them at the same time.

Read requests (GETs and GraphQL queries) are retried up to 3 times on HTTP 429, 502, 503 or 504, on a GraphQL "Too many requests" error, and when a connection fails or resets. The wait is random up to 0.3 s and then 1.2 s, or the server's `Retry-After` up to 10 s. Writes are never retried, and 3xx, 401 and 403 responses never are. Each attempt ends after `--timeout`; connecting and the TLS handshake time out after 10 s, and waiting for response headers after 20 s.

Ctrl-C stops the command with exit code 130. If a write was in flight, the tool says the change may or may not have reached Amazon and names the list command to check.

### csrf cookie

Amazon requires a csrf token on every POST and PUT. GraphQL queries are POSTs, so most commands need a `csrf` cookie, including `devices list` and `groups list`. Only `endpoints`, `session check`, `routines list` and `devices list --alexa` work without it. `cookies import` takes the token from a `csrf` cookie or a `csrf` request header, and warns when neither is present.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Request or API failure |
| 2 | Usage error, including a destructive command run without `--yes`, a flag the command does not take, and a command refused by read-only mode |
| 130 | Interrupted with Ctrl-C |

## How it protects your session

- It refuses a `--base-url` outside the Amazon domain or this machine.
- It writes the cookie file to a temporary file and renames it into place, so an interrupted import leaves the old file whole.
- It never follows redirects. Amazon answers an expired session with a redirect, and the tool reports that as an expired session.
- It sends cookies only to the configured Amazon domain and drops expired ones.
- It replaces every cookie value of 8 bytes or more with `[redacted]` in all output, including errors, `--verbose` logs and JSON. This matching is exact. A value that Amazon echoes back in another encoding, or a cookie shorter than 8 bytes, can still appear.

## Version

`alexa version` (or `--version`) prints the version, short commit, commit date, `+dirty` for a build from a modified tree, the Go version and the platform. `--json` prints the same fields as an object. Release builds set the version with:

```sh
go build -ldflags "-X main.version=v0.1.0" -o alexa ./cmd/alexa
```

Without it, the version comes from the Go build information.

## Development

```sh
test -z "$(gofmt -l .)"
go vet ./...
go test -race -count=1 ./...
```

GitHub Actions runs these checks on Linux and macOS for every pull request and push to `main`, plus `govulncheck` on Linux, and again weekly so a newly published Go vulnerability fails the build.

The tests run against a local fake of the Alexa API and need no Amazon account. `internal/alexa/testdata` holds live responses from one account with every name, id and serial number replaced by `internal/tools/anonymize`:

```sh
alexa devices list --json > /tmp/dump/endpoints_full.json
alexa devices list --alexa --json > /tmp/dump/alexa_devices.json
alexa groups list --json > /tmp/dump/groups.json
go run ./internal/tools/anonymize -out internal/alexa/testdata /tmp/dump/*.json
go test ./internal/alexa -run TestSummaryFixture -update
ALEXA_ANON_SOURCE=/tmp/dump go test ./internal/alexa -run TestFixturesHoldNoSourceString
```

The last command checks that no name, id or serial from the dump survived. Delete the dump afterwards.

```
cmd/alexa/              entry point
internal/alexa/         HTTP client, cookie parsing, GraphQL and REST calls, inventory loader, name resolution
internal/cli/           command table, flag parsing, confirmation prompts, output and redaction
internal/tools/anonymize/  turns --json dumps into test fixtures
```
