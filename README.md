# alexa-cli

`alexa` is a command-line tool for the devices, rooms and routines on an Amazon Alexa account. It calls the same web API the Alexa app uses, signed in with cookies copied from your browser.

It is unofficial. Amazon does not document this API, so a change on their side can break any command without notice.

## What it does

- List smart-home endpoints, or Echo and Fire TV devices with `--alexa`.
- Rename, forget or deregister devices, and start device discovery.
- List, create, rename and delete groups (rooms), and add, remove or replace their members.
- List routines with their status and trigger phrases, and delete a routine. One request returns at most 1,000 routines; the tool warns when it gets a full page.
- Print JSON with `--json` for scripting. The output is always valid JSON.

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

Run `alexa --help`, or `alexa help <group>` such as `alexa help groups`, for every command.

### Naming devices and groups

Wherever a command takes `<device>`, `<member>` or `<group>`, you can pass an id, an exact name in any case, or a part of a name that matches only one item. A device that matches no smart-home endpoint can also be an Echo or Fire TV, named by serial number or by its Alexa device name.

The destructive commands (`devices forget`, `devices deregister`, `groups replace` and `groups delete`) accept only an exact id or exact name for their target. `groups replace` applies the same rule to its members, because one wrong member removes every other device from the group. When you pass part of a name, these commands list the names that contain it and stop.

### Destructive commands need `--yes`

Without `--yes`, `devices forget`, `devices deregister`, `groups replace`, `groups delete` and `routines delete` print what they would do and exit with code 2. Run the command once without `--yes` to check the target, then again with it.

`devices deregister` is hard to undo, and its request shape has not been tested against a live account. Commands marked experimental in `--help` (`routines delete`, and renaming a non-Echo endpoint) have the same caveat.

### Global flags

Global flags can go before or after the command.

| Flag | Meaning |
| --- | --- |
| `--domain DOMAIN` | Amazon domain. Default `amazon.com`, or `ALEXA_DOMAIN`. |
| `--cookies FILE` | Cookie file. Default `ALEXA_COOKIES_FILE`, then `~/.config/alexa-cli/cookies.txt`. |
| `--cookie name=value` | Add one cookie. Repeatable. |
| `--base-url URL` | Send requests to this URL instead of `https://alexa.<domain>`. |
| `--reason TEXT` | `devices deregister`: send a deregistration reason. |
| `--user-agent UA` | Override the User-Agent header. |
| `--json` | Print JSON. Progress messages go to stderr so stdout stays parseable. |
| `--verbose` | Print each request's method, URL, status and body to stderr. |
| `--yes` | Confirm a destructive command. |

`--base-url` must be an https URL on the Amazon domain, or a loopback address such as `http://127.0.0.1:8080` for a local test server or proxy. Any other host is refused, because the tool would send it your Amazon cookies.

A flag that takes a value never takes a following `--flag` as that value. `--reason --yes` is an error, not a reason of "--yes". To pass a value that starts with `--`, write `--reason=--text`.

### csrf cookie

Amazon requires a csrf token on every POST and PUT. GraphQL queries are POSTs, so most commands need a `csrf` cookie, including `devices list` and `groups list`. Only `endpoints`, `session check`, `routines list` and `devices list --alexa` work without it. `cookies import` takes the token from a `csrf` cookie or a `csrf` request header, and warns when neither is present.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Request or API failure |
| 2 | Usage error, including a destructive command run without `--yes` |

## How it protects your session

- It refuses a `--base-url` outside the Amazon domain or this machine.
- It writes the cookie file to a temporary file and renames it into place, so an interrupted import leaves the old file whole.
- It never follows redirects. Amazon answers an expired session with a redirect, and the tool reports that as an expired session.
- It sends cookies only to the configured Amazon domain and drops expired ones.
- It replaces every cookie value of 8 bytes or more with `[redacted]` in all output, including errors, `--verbose` logs and JSON. This matching is exact. A value that Amazon echoes back in another encoding, or a cookie shorter than 8 bytes, can still appear.

## Development

```sh
go test ./...
go test -race ./...
go vet ./...
```

The tests run against a local fake of the Alexa API and need no Amazon account.

```
cmd/alexa/        entry point
internal/alexa/   HTTP client, cookie parsing, GraphQL and REST calls
internal/cli/     flag parsing, name resolution, confirmation prompts, output and redaction
```
