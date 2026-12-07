# alexa-cli

`alexa` is a command-line tool for the devices, rooms and routines on an Amazon Alexa account. It calls the same web API the Alexa app uses, signed in with cookies copied from your browser.

It is unofficial. Amazon does not document this API, so a change on their side can break any command without notice.

## What it does

- List smart-home endpoints, or Echo and Fire TV devices with `--alexa`, filtered by category, group, name or online state.
- Show each Echo's online state, volume, mute and Do Not Disturb in one table with `alexa devices status`.
- Read the current power, brightness, color, temperature, contact and motion state of smart-home devices with `alexa state` (experimental).
- List alarms, reminders and timers with `alexa notifications list` (experimental).
- Turn smart-home devices or whole rooms on and off, and set a light's brightness, color or color temperature, with `alexa on`, `alexa off` and `alexa light` (experimental).
- Send an Echo anything you could say to it with `alexa do`, make it speak with `alexa speak`, announce on one, several or all Echos with `alexa announce`, and set its volume with `alexa volume` (experimental).
- Read and set Do Not Disturb with `alexa dnd` (setting it is experimental).
- Run one of the account's Alexa routines with `alexa routines run` (experimental), or a routine stored in the config file with `alexa run`.
- List the account's skills and their invocation phrases with `alexa skills list`, and open one on an Echo with `alexa skills open` (experimental).
- Rename, forget or deregister devices, and start smart-home device discovery with `alexa devices discover`.
- Run many changes from a file with `alexa batch`, which plans every line before it changes anything.
- List, create, rename and delete groups (rooms), and add, remove or replace their members.
- List routines with their status and trigger phrases, and delete a routine. One request returns at most 1,000 routines; the tool warns when it gets a full page.
- Print a table, or a documented JSON schema, JSON lines, TSV or bare ids with `-o`. `--raw` prints Amazon's response unchanged.
- Show what a change would do with `--dry-run`, including the member diff for group changes.
- Cache the device and group lists for 10 minutes, so a command that takes a name usually sends only its change.
- Report the session's health with `alexa auth status`, and warn a week before the session cookies expire.
- Switch between accounts with profiles in `~/.config/alexa-cli/config.json`.
- Complete commands, flags, and device and group names in bash, zsh and fish.
- Run in read-only mode with `--read-only` or `ALEXA_READ_ONLY=1`, which refuses every command that can change the account.
- Print its version, commit and build date with `alexa version`.

## Install

Pick one of three routes. Each gives the same `alexa` binary, and `alexa version` names the release it came from.

### Go

Requires Go 1.23 or newer. The module has no dependencies outside the standard library. `go.mod` names Go 1.27.4 as its toolchain, so Go downloads that release for the build. It has fixes for security bugs in the HTTP and TLS packages of earlier 1.27 releases.

```sh
go install github.com/itsjeremyjohnson/alexa-cli/cmd/alexa@latest
```

`@latest` installs the newest release tag, or the newest commit on `main` while there is no tag. `@v0.1.0` installs one release.

### Homebrew

```sh
brew install itsjeremyjohnson/tap/alexa
```

The formula builds from the release's source tarball with Homebrew's Go. A binary built on your machine is never quarantined by Gatekeeper, so it needs no `xattr` step or signing. `brew upgrade alexa` moves to a new release once the tap has its formula.

### Release archives

Each release on GitHub has `alexa_<version>_<os>_<arch>.tar.gz` for macOS and Linux on arm64 and amd64, and `checksums.txt` with their SHA-256 sums. The binaries are static, built with `CGO_ENABLED=0`, `-trimpath` and stripped symbols. On macOS a downloaded binary is quarantined; run `xattr -d com.apple.quarantine alexa` once, or use Homebrew or Go instead.

```sh
shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf alexa_0.1.0_darwin_arm64.tar.gz alexa
```

### From a clone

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
   alexa auth status
   ```

`cookies import` makes no network request. It writes `~/.config/alexa-cli/cookies.txt` with mode 0600, in a directory created with mode 0700. It prints the cookie names it saved, never their values. Use `--out FILE`, `ALEXA_COOKIES_FILE` or `--profile NAME` to write somewhere else.

That file holds your whole Amazon session. Anyone who reads it can act as you on Amazon until the session ends. Keep it out of Git, backups you share, and screenshots. When a command reports that the session expired, sign in again and repeat the import.

## Usage

```sh
alexa devices list
alexa devices list --category LIGHT
alexa devices list --alexa --offline
alexa groups list
alexa groups create "Living Room" lamp "tv"
alexa groups add "Living Room" "Floor Lamp" --dry-run
alexa devices rename "Kitchen Echo" "Kitchen"
alexa routines list --json
alexa devices list --group Kitchen -o ids
alexa devices status
alexa state --category TEMPERATURE_SENSOR
alexa notifications list --type alarm
alexa batch -f renames.txt --dry-run
alexa off "Floor Lamp" --verify
alexa light Desk --brightness 40
alexa do --on Kitchen "what time is it"
alexa announce --to Upstairs "dinner is ready"
alexa dnd on "Bedroom Echo"
alexa skills list
alexa run bedtime --dry-run
```

Run `alexa --help` for every command, `alexa <group> --help` such as `alexa groups --help` for one group, or `alexa <command> --help` such as `alexa devices forget --help` for one command's flags and examples. `alexa help <command>` works too. Four help topics hold the rules that apply everywhere: `alexa help names`, `alexa help auth`, `alexa help exit-codes` and `alexa help saved` (stored routines).

A mistyped command or flag prints one line with the closest match, such as `Did you mean "alexa devices list"?`, and exits 2.

### Tables and filters

Tables put NAME first and show the last 8 characters of each id. Any command that takes a name also accepts that short id, except the destructive commands. `-o wide` shows the full ids and more columns: KIND, REACHABILITY, SERIAL and GROUPS for endpoints, and MEMBER IDS for groups.

`devices list` hides the scene and activity trigger endpoints that Alexa creates for routines and scenes, and says how many it hid on stderr, such as `25 scene/activity triggers hidden; use --all`. `--all` or `--category` shows them.

| Flag | Command | Meaning |
| --- | --- | --- |
| `--category NAME` | `devices list` | Only endpoints with this display category, such as `LIGHT`, in any case. |
| `--group GROUP` | `devices list` | Only endpoints in this group. |
| `--name TEXT` | `devices list` | Only devices whose name contains TEXT, in any case. |
| `--offline` | `devices list --alexa` | Only Alexa devices that are offline. |
| `--all` | `devices list` | Include scene and activity trigger endpoints. |

`devices list --alexa` shows NAME, FAMILY, ONLINE and the short serial.

| Flag | Command | Meaning |
| --- | --- | --- |
| `--name TEXT`, `--offline` | `devices status` | Only Echos whose name contains TEXT, or that are offline. |
| `--category NAME` | `state` | Only endpoints with this display category. |
| `--type TYPE` | `notifications list` | Only `alarm` (including music alarms), `reminder` or `timer`. |
| `--device DEVICE` | `notifications list` | Only items on this Echo, by serial or name. |

On a terminal, the last column is cut with `…` to fit `$COLUMNS` (100 when unset), and true, false, ENABLED and DISABLED cells are green or red. Set `NO_COLOR` to turn the colors off. Piped output is never cut or colored.

### Output formats and the JSON schema

`-o FORMAT` picks the output:

| Format | Output |
| --- | --- |
| `table` | The default table. |
| `wide` | The table with every column and full ids. |
| `json` | The documented schema below, indented. `--json` is the same as `-o json`. |
| `jsonl` | One record per line, without the envelope. |
| `tsv` | A header of field names, then one tab-separated line per record, with every column. |
| `ids` | One full id per line, for `xargs`. |

`--fields name,id,online` picks the columns for `table`, `wide` and `tsv`, and the keys for `json` and `jsonl`. Each command's field names are the keys below, plus `count` and `member_ids` for groups.

A list prints `{"schema": 1, "<kind>": [...]}`. Fields that are not known are `null`, never left out. The schema number changes only when a field changes meaning or goes away.

| Kind | Record |
| --- | --- |
| `devices` | `{"id", "name", "kind", "categories", "enabled", "online", "reachability", "serial", "family", "groups"}`. `kind` is `endpoint` for `devices list` and `alexa` for `devices list --alexa`. Endpoints have no `online` or `family`; Alexa devices have no `categories`, `enabled`, `reachability` or `groups`. |
| `groups` | `{"id", "name", "members": [{"id", "name"}]}` |
| `routines` | `{"id", "name", "status", "triggers"}` |
| `statuses` | `{"id", "name", "family", "online", "volume", "muted", "dnd"}` from `devices status`. `id` is the serial number. |
| `dnd` | `{"id", "name", "dnd"}` from `dnd status`, one per device Amazon reports. `id` is the serial number. |
| `skills` | `{"id", "name", "stage", "types", "invocation", "enabled", "account_linked", "enabled_at"}` from `skills list`. `enabled` is false for a skill that is listed but not enabled. |
| `states` | `{"id", "name", "power", "brightness", "color", "kelvin", "temperature", "detection", "range", "toggle", "sampled_at"}` from `state`. `color` is `{"hue", "saturation", "brightness"}`, `temperature` is `{"value", "scale"}`, and `detection`, `range` and `toggle` map an instance such as `motion` to its value. `sampled_at` is the newest sample time. |
| `notifications` | `{"id", "type", "status", "time", "label", "device": {"id", "name"}, "recurrence"}`. `time` is RFC 3339 with a zone, or without one for an alarm or reminder Amazon gives in the device's local time. |
| `results` | `{"line", "action", "target": {"id", "name"}, "members", "ok", "dry_run"}`, one per line of `alexa batch` or step of `alexa run`. |

A write command prints `{"schema": 1, "action", "target": {"id", "name"}, "members", "ok", "dry_run"}`. `target` is what the command resolved, so a script can check which id changed. `members` appears for group commands that take members, and for a control or voice command with more than one target, whose `target` name is then a count such as `3 endpoints`. `dry_run` appears only for a dry run, whose `ok` is false. `auth status` prints `{"schema": 1, "ok", "profile", "domain", "cookie_file", "cookie_count", "csrf", "imported_at", "earliest_expiry", "read", "write_auth"}`, and `endpoints` prints `{"schema": 1, "website_api_url"}`.

**`--json` changed meaning.** It used to print Amazon's response body. That is now `--raw`, which prints the body unchanged (with cookie values redacted) and does not combine with `-o` or `--fields`. On a 76-endpoint account `devices list --json` is about 18 KB, where Amazon's body is about 330 KB.

With any format other than `table` and `wide`, progress and target lines go to stderr, so stdout holds only the data.

### Naming devices and groups

Wherever a command takes `<device>`, `<member>` or `<group>`, you can pass an id, the short id from a table, an exact name in any case, or a part of a name that matches only one item.

A device is a smart-home endpoint, an Alexa device (Echo, Fire TV), or both when the endpoint carries the Alexa device's serial number. It matches its endpoint id, appliance id or serial number, and its endpoint name or Alexa-device name. Every command uses the same rule: an exact id beats a short id, which beats an exact name, and an exact name anywhere beats a partial name anywhere. More than one match at that level is an error that lists the candidates. A name that matches nothing lists up to 3 close names. `devices rename` uses the Alexa app's REST call when the device has an Alexa-device half, and `SetEndpointFriendlyName` otherwise.

An `<echo>` argument, and `--on` and `--to`, take an Alexa device by the same rule, matched against the Alexa device list only.

An id-shaped argument (`amzn1.…` or a UUID) that no list shows is used as given. Except for `devices rename`, `--dry-run` and the destructive commands, which always check the lists, a command whose arguments are all id-shaped makes no list request first.

The destructive commands (`devices forget`, `devices deregister`, `groups replace` and `groups delete`) accept only an exact id or exact name for their target. `groups replace` applies the same rule to its members, because one wrong member removes every other device from the group. When you pass part of a name, these commands list the names that contain it and stop.

### Dry runs and confirmation

Every command that can change the account takes `--dry-run`. It resolves the targets, fetches the current lists, prints what would change, and exits 0 without sending a change. `groups add`, `groups remove` and `groups replace` print the members as a diff:

```
Group: "Kitchen" (amzn1.alexa.endpointGroup.…)
= "Kitchen Lamp" (amzn1.alexa.endpoint.…)
- "Old Speaker" (amzn1.alexa.endpoint.…)
+ "Coffee Plug" (amzn1.alexa.endpoint.…)
```

`+` is added, `-` is removed and `=` is kept. These lines print before every real change too. `--dry-run` also runs under read-only mode, because it holds every write.

`devices forget`, `devices deregister`, `groups replace`, `groups delete`, `routines delete` and `routines run` need confirmation. With `--yes` they go ahead. Without it, on a terminal, they ask: type the group or device name (the id for `routines delete`) for delete, replace and deregister, or answer `y` for forget and `routines run`. Off a terminal, or with machine-readable output, they print what they would do and exit 3.

`devices deregister` is hard to undo, and its request shape has not been tested against a live account. Commands marked experimental in `--help` (`routines delete`, renaming a non-Echo endpoint, and the control and voice commands) have the same caveat.

### Cache

Commands that take a device or group name read the lists from a cache file instead of asking Amazon every time. The file is `$XDG_CACHE_HOME/alexa-cli/<domain>-<hash>.json`, or `~/.cache/alexa-cli/` when `XDG_CACHE_HOME` is unset. The hash covers the cookie file path and the domain, so each account has its own file. It is written with mode 0600 in a 0700 directory, and holds names, ids, serial numbers and group members. It never holds cookies or Amazon's raw responses.

- Lists older than 10 minutes are fetched again.
- A name that matches nothing, or more than one thing, in the cached lists is looked up once more in freshly fetched lists before the command fails.
- The destructive commands always fetch fresh lists.
- List commands always fetch, and refresh the cache.
- A successful change updates the cached lists, so a rename is found by its new name.
- The target line says when the lists came from the cache, such as `Group: "Kitchen" (…) [cached 3m]`.
- `--refresh` skips reading the cache for one command. `ALEXA_CACHE=off` turns it off. `alexa cache clear` deletes the current account's file.

With a warm cache, a command such as `groups add --dry-run` sends no request at all; measured on a 76-endpoint account it takes about 40 ms against about 580 ms with `--refresh`. The cache is not used when cookies come only from `--cookie`.

### Global flags

Flags can go before or after the command.

| Flag | Meaning |
| --- | --- |
| `--profile NAME` | Use this profile from the config file. Default `ALEXA_PROFILE`, then the config's `default`. |
| `--domain DOMAIN` | Amazon domain. Default `ALEXA_DOMAIN`, then the profile's domain, then `amazon.com`. |
| `--cookies FILE` | Cookie file. Default `ALEXA_COOKIES_FILE`, then the profile's file, then `~/.config/alexa-cli/cookies.txt`. |
| `--cookie name=value` | Add one cookie. Repeatable. |
| `--base-url URL` | Send requests to this URL instead of `https://alexa.<domain>`. |
| `--user-agent UA` | Override the User-Agent header. |
| `--timeout DURATION` | Give up on one request attempt after this long, such as `10s`. Default `30s`. |
| `-o, --output FORMAT` | `table`, `wide`, `json`, `jsonl`, `tsv` or `ids`. |
| `--json` | Same as `-o json`. |
| `--fields LIST` | Comma-separated columns or JSON keys to print. |
| `--refresh` | Fetch every list from Amazon instead of using the cache. |
| `--verbose` | Print one line per request to stderr with method, path, status, protocol, connection reuse, connect time, time to first byte, total time, body size and attempt number, then the total wall time and request count. Cache hits print a `cache:` line. |
| `--read-only` | Refuse every command that can change the account. `ALEXA_READ_ONLY=1` does the same. |
| `--version` | Print the version and exit. |

### Command flags

These flags belong to one command. Passing one to another command is a usage error (exit 2).

| Flag | Command | Meaning |
| --- | --- | --- |
| `--alexa` | `devices list` | List Echo, Fire TV and other Alexa devices instead of smart-home endpoints. |
| `--all`, `--category`, `--group`, `--name`, `--offline` | `devices list` | Filters; see [Tables and filters](#tables-and-filters). |
| `--raw` | the commands that show it in `--help` | Print Amazon's response body unchanged. |
| `-f FILE`, `--file FILE` | `batch` | Read the commands from FILE; `-` or no `-f` reads standard input. |
| `--allow-dms` | `devices forget` | Allow forgetting a DMS-backed device (Echo, Fire TV). |
| `--reason TEXT` | `devices deregister` | Send a deregistration reason. |
| `--dry-run` | every command that can change the account | Print what would change and exit 0 without changing anything. |
| `--yes` | `devices forget`, `devices deregister`, `groups replace`, `groups delete`, `routines delete`, `routines run` | Confirm a destructive command. |
| `--verify` | `on`, `off`, `light` | After the change, wait 2 seconds, read the state back and exit 1 unless power (and brightness) match. |
| `--brightness 1-100`, `--color NAME\|H,S,B`, `--kelvin K` | `light` | What to set. Color names are red, orange, yellow, green, cyan, blue, purple, magenta, pink and white; `H,S,B` is hue 0 to 360 and saturation and brightness 0 to 1. `--color` and `--kelvin` cannot be combined. |
| `--on ECHO` | `do`, `routines run`, `skills open` | The Echo to use; the default is `echo` in the config file. |
| `--to ECHO\|GROUP`, `--all`, `--ssml` | `announce` | Where to announce (repeatable; an Echo, a multi-room speaker group or a room), every device, and SSML text. |
| `--volume 0-100` | `speak`, `announce` | Set the volume first, in the same sequence. |
| `--all` | `dnd on`, `dnd off` | Every device that reports Do Not Disturb. |
| `--voice` | `skills open` | Send `open <invocation phrase>` as a voice command instead of launching the skill by id. |
| `--out FILE` | `cookies import` | File to write. |

`--base-url` must be an https URL on the Amazon domain, or a loopback address such as `http://127.0.0.1:8080` for a local test server or proxy. Any other host is refused, because the tool would send it your Amazon cookies.

A flag that takes a value never takes a following `--flag` as that value. `--reason --yes` is an error, not a reason of "--yes". To pass a value that starts with `--`, write `--reason=--text`.

### Read-only mode

`--read-only`, or `ALEXA_READ_ONLY` set to `1` or `true`, refuses with exit 2, before any request, every command except `endpoints`, `auth status`, `session check`, `devices list`, `devices status`, `state`, `notifications list`, `dnd status` (and bare `dnd`, its alias), `groups list`, `routines list`, `routines saved`, `skills list`, `cache clear`, `completion`, `version` and any command run with `--dry-run`. The HTTP client is read-only too: it refuses any REST call other than GET and any GraphQL document other than a query before sending it. Use it for scripts and agents that must never change the account.

### Device status, state and notifications

These three commands only read. Amazon documents none of the endpoints they use, so treat their output as best effort.

`alexa devices status` sends three GETs at once: the Alexa device list (`/api/devices-v2/device`), the speaker volumes (`/api/devices/deviceType/dsn/audio/v1/allDeviceVolumes`) and Do Not Disturb (`/api/dnd/device-status-list`). It joins them on serial number and prints NAME, FAMILY, ONLINE, VOLUME, MUTED and DND. The VOLUME, MUTED and DND columns are experimental. If the volume or DND list fails, its cells show `-`, a warning names the error, and the command still exits 0. Offline devices are missing from the volume list, so their VOLUME and MUTED show `-`. Checked live on 2026-12-07: both lists answered HTTP 200 in about 200 ms.

`alexa state` (experimental) sends alexapy's `getEndpointFeatures` GraphQL query, 20 endpoints per request, and prints power, brightness, color, color temperature, temperature and contact or motion detection, with the age of the newest sample. Arguments are devices or groups; with none it reads every endpoint except scene and activity triggers. The query is a POST, so it needs a csrf cookie, but it changes nothing and runs under `--read-only`. If Amazon throttles a request, the command prints what it read so far and exits 1. Checked live on 2026-12-07: 51 endpoints in 3 requests in about 0.75 s with the endpoint list from the cache. Some sensors report a temperature of `null`, which shows as `-`.

`alexa notifications list` (experimental) sends `GET /api/notifications` to the regional host that `alexa endpoints` prints, as the Alexa app does, and shows each item's Echo by name. It sends the cookies only to an https host under the Amazon domain. It cannot create or change alarms or reminders: Amazon's API for that needs an OAuth token that browser cookies do not provide. Checked live on 2026-12-07: HTTP 200 from the regional host.

### Control and voice (experimental)

Amazon documents none of these requests. They come from two maintained open-source clients, alexapy and alexa-remote2, and each command's `--help` says which call it sends. `--dry-run` prints the request body and sends nothing.

`alexa on`, `alexa off` and `alexa light` send alexapy's `setEndpointFeatures` GraphQL mutation. An argument that is exactly a group's name or id means every member of the group. The command succeeds only when Amazon answers SUCCESS for every request; otherwise it names each endpoint that failed and exits 1. `light` always sends power turnOn first and then the brightness, color or color temperature, as alexapy does, so dimming a light that is off also turns it on. `--verify` reads the state back with the `state` query. Checked live on 2026-12-07 on one switch: `off --verify` and `on --verify` each took about 2.6 s with the 2-second wait, and `alexa state` agreed afterwards.

`alexa do`, `alexa speak`, `alexa announce` and `alexa volume` build a sequence and post it to `/api/behaviors/preview`, the call the Alexa app's routine editor uses for a preview. `do` sends the text as if spoken (`Alexa.TextCommand`), so it reaches anything Alexa does by voice: reminders, timers, lists, thermostats, voice routines (`alexa do "<routine phrase>"`) and skills (`alexa do "open <skill>"` or `alexa do "ask <skill> to ..."`). `speak` uses `Alexa.Speak`, which takes at most 250 characters and does not work on a multi-room speaker group. `announce` uses `AlexaAnnouncement`, with a chime; `--to` takes an Echo, a speaker group (its member Echos) or a room (the Echos among its members), and `--all` announces on every device that takes announcements. The output says the sequence was accepted: Amazon's answer does not confirm that the Echo carried it out. The locale is the device's language, or the domain's default (`en-US` on amazon.com) when the device reports none, which every device did live. The default Echo is `echo` in the config file (see Profiles). These commands make the Echo talk, so the first live run of each waits for someone to listen; as of 2026-12-07 only their dry runs were checked live.

`alexa dnd status` reads `GET /api/dnd/device-status-list`. `alexa dnd on|off <echo>...` or `--all` sends `PUT /api/dnd/status` per device, as alexapy does, and succeeds only when Amazon echoes the request back. Checked live on 2026-12-07: on, read back, off, read back, on one Echo.

`alexa routines run <routine>` fetches the routines, picks the one whose id, name or voice phrase matches exactly, replaces the `ALEXA_CURRENT_*` placeholders with the chosen Echo, and posts the stored sequence as alexapy's `run_routine` does. It prints the routine's actions and asks before it runs (`--yes` skips the question). It has been tested only against a test server: the account it was built on has no routines.

`alexa skills list` sends `GET https://skills-store.<domain>/app/secure/your-skills-page?deviceType=app` with the `application/vnd+amazon.uitoolkit+json;ns=1;fl=0` Accept header that alexapy and alexa-remote2 send; with a plain JSON Accept header the page answers HTTP 400. The page carries a csrf token, which is redacted from every output, `--raw` included. Checked live on 2026-12-07: 10 skills in about 2.1 s. `alexa skills open <skill>` launches an enabled skill with `Alexa.Operation.SkillConnections.Launch` (alexapy's `run_skill`), or with `--voice` sends `open <invocation phrase>`; its first live run waits for approval. Enabling and disabling skills is not supported: no cookie-based request for it is known, and Amazon's skill enablement API needs an OAuth token.

### Stored routines

The config file's `routines` section holds named step lists that `alexa run <name>` carries out. A step is a command line as you would type it after `alexa`, as a JSON string or an array of words, and may use that command's own flags:

```json
{
  "echo": "Office Echo",
  "routines": {
    "bedtime": ["dnd on \"Bedroom Echo\"", "off \"Floor Lamp\" Kitchen", ["announce", "--to", "Upstairs", "Good night"]],
    "focus": ["light Desk --brightness 80 --kelvin 4000", "dnd on --all"]
  }
}
```

A step can be any command `alexa batch` takes. Global flags and `--dry-run` are not allowed in a step. `alexa run` resolves every step before it sends anything and prints the plan, then runs the steps in order and stops at the first failure, naming the steps it applied. `alexa run bedtime --dry-run` prints the resolved steps, including each request body, and sends nothing. `alexa routines saved` lists the stored routines without a request.

### Batch

`alexa batch -f FILE` reads one command per line, written as you would type it after `alexa`, with the same quoting. It takes `devices rename`, `groups create`, `groups rename`, `groups add`, `groups remove`, `on`, `off`, `light`, `do`, `speak`, `announce`, `volume`, `dnd on`, `dnd off` and `skills open`. Blank lines and lines starting with `#` are skipped, and lines take no flags.

```text
# renames.txt
devices rename "Kitchen Echo" Kitchen
groups create Office "Desk Lamp"
groups add "Living Room" "Floor Lamp"
```

The batch loads the device and group lists once, resolves every line, and prints the whole plan before it sends anything. A name that matches nothing on any line stops the batch with no change sent. Every line is resolved against the lists as they were before the batch, so a line cannot name a group created, or a device renamed, earlier in the same batch. The changes then go one at a time, and the first failure stops the batch with exit 1 and a message naming the lines that were applied and the lines that were not sent. `--dry-run` prints the plan and sends nothing. Amazon throttles at about 50 requests a minute, so split a longer batch. A plan of 10 renames resolved in about 0.45 s with the lists fetched, and with no request from the cache.

### Speed and reliability

`devices list` and name resolution request a trimmed `CustomerSmartHome` selection, about 58 KB instead of 330 KB on a 76-endpoint account. `devices list --raw` prints Amazon's full response. If Amazon rejects the trimmed selection, the tool retries once with the full one and says so under `--verbose`.

A command that needs several lists, such as `devices rename` or `groups add`, fetches them at the same time.

Read requests (GETs and GraphQL queries) are retried up to 3 times on HTTP 429, 502, 503 or 504, on a GraphQL "Too many requests" error, and when a connection fails or resets. The wait is random up to 0.3 s and then 1.2 s, or the server's `Retry-After` up to 10 s. Writes are never retried, and 3xx, 401 and 403 responses never are. Each attempt ends after `--timeout`; connecting and the TLS handshake time out after 10 s, and waiting for response headers after 20 s.

Ctrl-C stops the command with exit code 130. If a write was in flight, the tool says the change may or may not have reached Amazon and, when one exists, names the read command to check.

### csrf cookie

Amazon requires a csrf token on every POST and PUT. GraphQL queries are POSTs, so most commands need a `csrf` cookie, including `devices list` and `groups list`. Only `endpoints`, `auth status`, `routines list`, `devices list --alexa`, `devices status`, `dnd status`, `skills list` and `notifications list` work without it. `cookies import` takes the token from a `csrf` cookie or a `csrf` request header, and warns when neither is present.

### Session status

`alexa auth status` prints the profile, domain, cookie file, cookie count, whether a csrf cookie is present, when the cookie file was written, and the earliest expiry among the `session-id`, `at-*` and `csrf` cookies. A cookie without an expiry shows as `no fixed expiry`. It then sends `GET /api/endpoints` (read) and, with a csrf cookie, the smallest `listDeviceGroups` query with the csrf header (write-auth), and prints `ok` or `failed` for each. It changes nothing. It exits 0 when both pass and 4 when the session expired or has no csrf cookie. `alexa session check` is the same command, kept for older scripts.

Every command that contacts Amazon prints one warning on stderr when an auth cookie expires within 7 days. The warning is advisory: Amazon may end a session before or after its cookies expire. It also warns, as ssh does, when the cookie file is readable by other users, and names the `chmod 600` that fixes it.

### Profiles

`~/.config/alexa-cli/config.json` can name several accounts:

```json
{
  "default": "home",
  "profiles": {
    "home": {"domain": "amazon.com", "cookies": "~/.config/alexa-cli/cookies.txt", "echo": "Kitchen Echo"},
    "uk": {"domain": "amazon.co.uk"}
  }
}
```

`--profile NAME` or `ALEXA_PROFILE` picks a profile; otherwise `default` does. Each setting comes from the first of these that sets it: the flag (`--domain`, `--cookies`), the environment (`ALEXA_DOMAIN`, `ALEXA_COOKIES_FILE`), the profile, then the built-in default (`amazon.com`, `~/.config/alexa-cli/cookies.txt`). A profile without `cookies` uses `~/.config/alexa-cli/cookies-<name>.txt`; a relative path is relative to the config directory. `alexa cookies import --profile uk` writes that profile's file. Without a config file, everything works as before. A profile, or the top level of the file, can set `echo`, the default Echo for `do`, `announce`, `routines run` and `skills open`; the profile's wins. The `routines` key holds stored routines (see [Stored routines](#stored-routines)).

### Shell completion

```sh
source <(alexa completion bash)                                   # bash
alexa completion zsh > "${fpath[1]}/_alexa"                       # zsh
alexa completion fish > ~/.config/fish/completions/alexa.fish     # fish
```

The scripts complete commands, flags, `-o` formats, profile names, and device and group names. Names come from the cache file only: completion sends no request and never reads the cookie file. Run a list command once to fill the cache.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success, including `--dry-run` |
| 1 | Request or API failure |
| 2 | Usage error: an unknown command or flag, bad arguments, a flag the command does not take, a name that matches nothing or several things, or a command refused by read-only mode |
| 3 | Refused or cancelled: a destructive command without `--yes` off a terminal, or a declined confirmation |
| 4 | Authentication: the session expired (a redirect or HTTP 401), or the cookies or csrf cookie a command needs are missing. The message prints the steps to sign in again. |
| 130 | Interrupted with Ctrl-C |

## How it protects your session

- It refuses a `--base-url` outside the Amazon domain or this machine.
- It writes the cookie file to a temporary file and renames it into place, so an interrupted import leaves the old file whole.
- It never follows redirects. Amazon answers an expired session with a redirect, and the tool reports that as an expired session.
- It sends cookies only to the configured Amazon domain and drops expired ones.
- It replaces every cookie value of 8 bytes or more, and the csrf token on the skills page, with `[redacted]` in all output, including errors, `--verbose` logs and JSON. This matching is exact. A value that Amazon echoes back in another encoding, or a cookie shorter than 8 bytes, can still appear.

## Version

`alexa version` (or `--version`) prints the version, short commit, commit date, `+dirty` for a build from a modified tree, the Go version and the platform. `--json` prints the same fields as an object. Release builds set the version with:

```sh
go build -ldflags "-X main.version=v0.1.0" -o alexa ./cmd/alexa
```

Without it, the version comes from the Go build information. A `go install` of a tag reports that tag. A Homebrew build reports the tag but no commit or date, because its source tarball has no Git data.

## Development

```sh
test -z "$(gofmt -l .)"
go vet ./...
go test -race -count=1 ./...
```

GitHub Actions runs these checks on Linux and macOS for every pull request and push to `main`, plus `govulncheck` on Linux, and again weekly so a newly published Go vulnerability fails the build.

The tests run against a local fake of the Alexa API and need no Amazon account. `internal/alexa/testdata` holds live responses from one account with every name, id and serial number replaced by `internal/tools/anonymize`:

```sh
alexa devices list --raw > /tmp/dump/endpoints_full.json
alexa devices list --alexa --raw > /tmp/dump/alexa_devices.json
alexa groups list --raw > /tmp/dump/groups.json
go run ./internal/tools/anonymize -out internal/alexa/testdata /tmp/dump/*.json
go test ./internal/alexa -run TestSummaryFixture -update
ALEXA_ANON_SOURCE=/tmp/dump go test ./internal/alexa -run TestFixturesHoldNoSourceString
```

The last command checks that no name, id or serial from the dump survived. Delete the dump afterwards.

`internal/cli/testdata/golden` holds every list command's output in every `-o` format, rendered from those fixtures. After a deliberate output change, review the diff and rewrite them with `go test ./internal/cli -run Golden -update`.

### Live smoke test

```sh
scripts/smoke.sh
```

It builds the tool to a temporary directory and runs `auth status`, `endpoints`, `devices list`, `devices list --alexa`, `groups list`, `routines list`, `dnd status` and `skills list` against your account with `ALEXA_READ_ONLY=1`, so it cannot change anything. Each must exit 0 and print valid JSON with an id and a name on every record, and a list that had records last time must not come back empty. It prints only counts and timings, never a name or id, and keeps the counts in `~/.cache/alexa-cli/smoke.json`. A run takes about 4 to 5 seconds, 2 of them for `skills list`. Run it locally or from launchd; it never runs in CI, because it needs your cookies.

### Releases

A pushed tag such as `v0.1.0` starts `.github/workflows/release.yml`. It runs vet and the tests, then GoReleaser v2.20.3 with `.goreleaser.yaml`: four archives for darwin and linux on arm64 and amd64, `checksums.txt`, and a changelog, all on a GitHub release for the tag. Its last step runs `scripts/formula.sh` on the tag's source tarball and attaches the result to the release as `alexa.rb`. Copy that file to `Formula/alexa.rb` in `itsjeremyjohnson/homebrew-tap` to publish the release to Homebrew.

Check a release locally before tagging:

```sh
goreleaser release --snapshot --clean   # writes dist/, which Git ignores
scripts/formula-check.sh v0.1.0
```

`scripts/formula-check.sh` builds a tarball of `HEAD`, installs the formula from a throwaway local tap, runs `brew style` and `brew test`, prints `alexa version`, then uninstalls it and removes the tap. It sets `HOMEBREW_NO_AUTOREMOVE`, so the uninstall leaves your other formulae alone, and it refuses to run while an `alexa` formula is installed.

### Layout

```
cmd/alexa/              entry point
internal/alexa/         HTTP client, cookie parsing, GraphQL and REST calls, inventory loader, name resolution
internal/cli/           command table, flags, config and profiles, cache file, confirmation, rendering, help, completion and redaction
internal/tools/anonymize/  turns --raw dumps into test fixtures
internal/tools/smokecheck/ read-only live smoke test, run by scripts/smoke.sh
scripts/formula.sh      prints the Homebrew formula for a tag
scripts/formula-check.sh  installs that formula from a local tap and tests it
.goreleaser.yaml        release archives and checksums
```
