# LeetOps CLI

Command-line client for [LeetOps](https://github.com/leetops): troubleshooting challenges for DevOps, SRE and security engineers. Each scenario is a broken system that runs in Docker on your own machine. You find the root cause and fix it, and the CLI checks the result.

> **Status:** beta. The first five scenarios are published. Commands and formats can still change.

## Install

It needs [Docker](https://docs.docker.com/get-docker/). All the files are on the [releases page](https://github.com/leetops/cli/releases).

Linux and macOS. Change `linux_amd64` to `linux_arm64`, `darwin_arm64` (Apple silicon) or `darwin_amd64` (Intel) if you need it:

```sh
curl -fsSL https://github.com/leetops/cli/releases/download/v0.1.0-beta.1/leetops_0.1.0-beta.1_linux_amd64.tar.gz | tar -xz leetops
sudo mkdir -p /usr/local/bin && sudo install leetops /usr/local/bin/
```

Windows, in PowerShell. Open a new window when it ends:

```powershell
curl.exe -fsSLo leetops.zip https://github.com/leetops/cli/releases/download/v0.1.0-beta.1/leetops_0.1.0-beta.1_windows_amd64.zip
Expand-Archive leetops.zip "$HOME\leetops" -Force
[Environment]::SetEnvironmentVariable("Path", [Environment]::GetEnvironmentVariable("Path", "User") + ";$HOME\leetops", "User")
```

With Go 1.27.4 or later:

```sh
go install github.com/leetops/cli/cmd/leetops@v0.1.0-beta.1
```

To check where a file comes from: `gh attestation verify <file> --repo leetops/cli`.

The scenarios are downloaded when you start them. To build them on your computer instead, follow the README of [`leetops/scenarios`](https://github.com/leetops/scenarios).

## Play

```sh
leetops list          # browse scenarios
leetops brief 0001    # read the mission of one before you open it
leetops start 0001    # open it, you land in a shell inside the broken system
leetops check         # check your fix, then choose the root cause
exit                  # leave the shell
leetops stop          # close it and clean up
```

| Command | Description |
|---|---|
| `leetops list` | List the scenarios. The solved ones are green |
| `leetops start <id>` | Start a scenario from a clean container |
| `leetops update` | Install the latest version, after checking its signature |
| `leetops brief [id]` | Read the mission of the open scenario, or of any other |
| `leetops check` | Check the fix. Exits with 1 while the scenario is broken |
| `leetops hint` | Show the hints, one at a time |
| `leetops shell` | Go back into the open scenario |
| `leetops stop` | Remove the container and its image |
| `leetops postmortem [id]` | Read what happened, once solved |
| `leetops new <slug>` | Create a scenario folder |
| `leetops test <folder>` | Check that a scenario starts broken and that its solution works |

`brief`, `check`, `hint` and `postmortem` also work inside the shell of the scenario, so one terminal is enough. All the commands work from a second terminal too.

Kubernetes scenarios start a real cluster in Docker, so you do not need one. They use up to 1.5 GB of memory, and they do not work with rootless Docker. The cluster runs in a privileged container that comes only from the signed LeetOps image; your shell and the files of the authors never get those privileges.

One scenario is open at a time. `leetops start ./folder` plays a scenario that is not published.

| Option | Variable | Description |
|---|---|---|
| `--catalog` | `LEETOPS_CATALOG` | Address or folder of the catalog |
| `--lang` | `LEETOPS_LANG` | Language, `en` or `es`. English by default |
| `--yes` | | Discard the open scenario without asking |
| | `LEETOPS_NO_UPDATE_CHECK` | Set it to stop looking for new versions, once a day at most |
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
