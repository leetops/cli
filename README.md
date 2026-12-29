# LeetOps CLI

Command-line client for [LeetOps](https://github.com/leetops): troubleshooting challenges for DevOps, SRE and security engineers. Each scenario is a broken system that runs in Docker on your own machine. You find the root cause and fix it, and the CLI checks the result.

> **Status:** pre-beta, under active development on the `beta` branch. The first five scenarios are published. There is no release yet, so install it with Go.

## Install

It needs [Docker](https://docs.docker.com/get-docker/) and Go 1.27.4 or later.

```sh
go install github.com/leetops/cli/cmd/leetops@beta
```

If the shell does not find `leetops`, add Go's folder to the path: `export PATH="$PATH:$(go env GOPATH)/bin"`.

The scenarios are downloaded when you start them. To build them on your computer instead, follow the README of [`leetops/scenarios`](https://github.com/leetops/scenarios).

## Play

```sh
leetops list          # browse scenarios
leetops start 0001    # open one, you land in a shell inside the broken system
leetops check         # check your fix, then choose the root cause
exit                  # leave the shell
leetops stop          # close it and clean up
```

| Command | Description |
|---|---|
| `leetops list` | List the scenarios. The solved ones are green |
| `leetops start <id>` | Start a scenario from a clean container |
| `leetops brief` | Read the mission again |
| `leetops check` | Check the fix. Exits with 1 while the scenario is broken |
| `leetops hint` | Show the hints, one at a time |
| `leetops shell` | Go back into the open scenario |
| `leetops stop` | Remove the container and its image |
| `leetops postmortem [id]` | Read what happened, once solved |
| `leetops new <slug>` | Create a scenario folder |
| `leetops test <folder>` | Check that a scenario starts broken and that its solution works |

`brief`, `check`, `hint` and `postmortem` also work inside the shell of the scenario, so one terminal is enough. All the commands work from a second terminal too.

One scenario is open at a time. `leetops start ./folder` plays a scenario that is not published.

| Option | Variable | Description |
|---|---|---|
| `--catalog` | `LEETOPS_CATALOG` | Address or folder of the catalog |
| `--lang` | `LEETOPS_LANG` | Language, `en` or `es`. English by default |
| `--yes` | | Discard the open scenario without asking |
| | `LEETOPS_HOME` | Folder of the local state, `~/.leetops` by default |

## Safety

Scenarios run without privileges, volumes or access to the Docker socket, with limited memory, CPU and processes, and their ports are open only on `127.0.0.1`. The manifest cannot change this. The `leetops` command inside a scenario only sends text to the CLI, which accepts those four commands and nothing else. Containers share the kernel of the host and can reach the internet, so Docker is not a perfect sandbox: start local folders only if you trust their author.

Published images must be signed by the publish workflow of [`leetops/scenarios`](https://github.com/leetops/scenarios). The CLI checks the signature with [Sigstore](https://www.sigstore.dev) before downloading, and refuses any other image. Images built on your computer are only accepted from a catalog on your computer.

## Development

```sh
go test ./...           # the tests that need Docker are skipped when it is not running
go test -short ./...    # without Docker
golangci-lint run
```

- The manifest schema is in [`manifest/scenario.schema.json`](manifest/scenario.schema.json).
- The texts of the interface are in [`locales/`](locales).

## Licence

[MIT](LICENSE)
