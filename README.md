# Saguaro

Cactus Saguaro Management System (CSMS)

The ways to work with [Cactus](https://github.com/cactus-platform/cactus), the platform that runs functions.

| Part | Where | State |
|---|---|---|
| **SDK**, the API client that the others are built on | [`sdk/go`](sdk/go) | Go |
| **CLI**, the `cactus` command line | [`cli`](cli) | ready |
| **TUI**, a terminal interface | `tui` | planned |
| **Web**, the web platform | `web` | planned |

To declare functions, see [cactuskit](https://github.com/qerdinger/cactuskit) instead.

## CLI

Download it from the [releases](https://github.com/cactus-platform/saguaro/releases?q=cli), or build it with Go 1.25 or later:

```sh
cd cli && go build -o cactus ./cmd/cactus
```

```sh
cactus login --api https://api.example.com   # asks for your token
cactus deploy                                # uploads this directory and follows the build
cactus invoke prod 'hello?name=ada'
cactus logs -f
cactus calls --outcome error --since 1h      # then: cactus trace <invocation>
```

`cactus --help` lists every command, and `cactus completion --help` tells how to complete them with Tab.

### Platforms

`cactus login` keeps one profile per platform; `cactus profile list|use|delete` manages them, and `--profile`
or `$CACTUS_PROFILE` chooses one for a command. What comes first wins:

1. `--api`, `--token` and `--profile`
2. `$CACTUS_API` and `$CACTUS_TOKEN`
3. the profile
4. `http://localhost:8080`

The token of a profile is only sent to the platform of that profile. Tokens are kept as plain text in
`~/.config/cactus/config.json` (or below `$XDG_CONFIG_HOME`), which only you can read.

`.cactus-project` holds the project id of a directory. An id belongs to one platform: give `--project` when you
use another.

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
the CLI, which contains it, the scope `cli` only the CLI, and the others
nothing. Releases of the CLI are paused until it has the commands of its version manager.

[MIT](LICENSE)
