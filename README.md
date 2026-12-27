# Saguaro

Cactus Saguaro Management System (CSMS)

The ways to work with [Cactus](https://github.com/cactus-platform/cactus), the platform that runs functions.

| Part | Where | State |
|---|---|---|
| **SDK**, the API client that the others are built on | [`sdk/go`](sdk/go) | Go |
| **CLI**, the `cactus` command line | [`cli`](cli) | ready |
| **TUI**, a terminal interface | `cactus ui`, in [`cli`](cli) | ready |
| **Web**, the web platform | `web` | planned |

The [documentation](https://docs.cactus.bluepelicansoft.com/saguaro) has guides for all of them, from [`docs`](docs/SUMMARY.md).

To declare functions, see [cactuskit](https://github.com/qerdinger/cactuskit) instead.

## CLI

It is installed by [Graft](https://github.com/cactus-platform/graft), which keeps its versions side by side. On
macOS and Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/cactus-platform/graft/main/install.sh | sh
```

On Windows, download Graft from its [releases](https://github.com/cactus-platform/graft/releases/latest), put
`cactus.exe` on your `PATH` and run `cactus update`.

If you have `cactus` 1.0.0 in another folder, such as `/usr/local/bin`, remove it there. Your profiles stay.

```sh
cactus login --api https://api.example.com   # asks for your token
cactus deploy                                # uploads this directory and follows the build
cactus invoke prod 'hello?name=ada'
cactus logs -f
cactus calls --outcome error --since 1h      # then: cactus trace <invocation>
```

`cactus deploy` leaves out `.env` files, since they usually hold secrets: use `cactus env set`. A `.cactusignore`
file, written like `.gitignore`, names what else to leave out, and its line `!.env` sends that file anyway.
`cactus deploy --dry-run` lists what would be sent. Only files that changed are uploaded, and only functions that use them are
built again; `--rebuild` builds all of them.

`cactus --help` lists every command, and `cactus completion --help` tells how to complete them with Tab.

### One place for everything

```sh
cactus project use shop --env staging        # the project to work on, from any directory
cactus overview                              # the platform on one page
cactus overview shop                         # one project: build, environments, traffic, settings
cactus environment list                      # also: show, retire
cactus domain add api.example.com            # also: list, verify, remove
cactus status --fetch                        # the build, and the Git state of this directory
cactus env import .env --env staging         # and: cactus env diff staging prod
```

A command works on the project of `--project`, which takes a name or an id, else on the one that the first deploy
remembered in the `.cactus-project` file of the directory, else on the one of `cactus project use`. It says so when it
uses the last one. The selected environment only goes with the selected project, and `--env` comes before it.
`deploy`, `env retire`, `settings`, `limit` and `project delete` never use the selection. It is kept per platform.

### Deployments and stages

```sh
cactus deployments                           # who deployed what, and how it went; then: deployments show 48
cactus runs --state failed                   # what schedules, queues and workflows run; then: runs show, send, restart, cancel, start
cactus rollback 41 --env staging             # an earlier deployment again, without building
cactus deploy --env dev                      # to an environment that cactus.yaml declares
cactus promote dev                           # dev to the next of its "stages", without building
cactus function show orders                  # what a call goes through, from the request to the response
cactus invoke prod orders --by-name          # a function whatever its routes are
cactus stack                                 # whether the services that Cactus runs on work
```

These need a platform that knows them. On an older one, they say that it must be upgraded.

### Terminal interface

```sh
cactus ui                                    # it asks where to go
cactus ui shop --env staging
```

The platform and every project on one screen: functions and what a call goes through, stages, deployments, the map of who
calls whom, graphs, traces, logs, access and settings. `?` shows the keys of a page, and `:` runs any action by its name.
A dialog that changes something shows the command that does the same. Promoting to `prod`, rolling it back, retiring and
deleting ask for the name first.

It needs 80 x 24 characters. `--no-mouse` leaves the mouse to the terminal, to select text. `NO_COLOR` works.

### Platforms

`cactus login` keeps one profile per platform; `cactus profile list|use|delete` manages them, and `--profile`
or `$CACTUS_PROFILE` chooses one for a command. What comes first wins:

1. `--api`, `--token` and `--profile`
2. `$CACTUS_API` and `$CACTUS_TOKEN`
3. the profile
4. `http://localhost:8080`

The token of a profile is only sent to the platform of that profile. Tokens are kept as plain text in
`~/.config/cactus/config.json` (or below `$XDG_CONFIG_HOME`), which only you can read.

`.cactus-project` holds the project id of a directory, which belongs to one platform: give `--project` when you use
another.

### Versions

```sh
cactus version                               # of the CLI, the SDK, Graft and the platform
cactus versions                              # the installed ones; --remote lists the released ones
cactus update 1.0.0                          # another one; cactus use switches between installed ones
cactus update --from-api --profile staging   # what a platform recommends, only for that platform
```

[Graft](https://github.com/cactus-platform/graft#using-it-with-cactus) describes them all.

### Scripts

Commands that read take `--json`. Without a terminal, tables have no header and no colour. Results go to stdout
and remarks to stderr. The exit code is 0, 1 when a command fails, and 2 when it is used wrongly.

## Development

```sh
(cd sdk/go && go test ./...)
(cd cli && go test ./...)
```

The CLI uses the SDK next to it, so both can change together. semantic-release publishes both from `main`. It reads
[conventional commits](https://www.conventionalcommits.org) such as `feat(cli): …`: the scope `sdk` releases the SDK and
the CLI, which contains it, the scope `cli` only the CLI, and the
others nothing.

The screens of the TUI are stored in `cli/internal/tui/testdata`. After changing one, run
`go test ./internal/tui -update` and look at the difference.

To build the CLI: `cd cli && go build ./cmd/cactus`. It needs Go 1.26.8, which Go downloads by itself. To change it together with Graft, write a `go.work` file with
`go 1.26.8`, `use ./cli`, `use ./sdk/go` and `replace github.com/cactus-platform/graft => ../graft`; git ignores it.

[MIT](LICENSE)
