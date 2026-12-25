# LeetOps CLI

Command-line client for [LeetOps](https://github.com/leetops): troubleshooting challenges for DevOps, SRE and security engineers. Each scenario is a broken system that runs in Docker on your own machine. You find the root cause and fix it, and the CLI checks the result.

> **Status:** pre-beta, under active development on the `beta` branch. No release is available yet.

## Planned commands (v0.1.0-beta.1)

| Command | Description |
|---|---|
| `leetops list` | List the available scenarios |
| `leetops start <id>` | Start a scenario |
| `leetops check` | Check whether the running scenario is fixed |
| `leetops stop` | Stop the scenario and clean up its containers |

## Requirements

- Docker
- Go 1.27 or later, to build from source

## Design

- Scenarios run locally. There is no hosted sandbox and no account is needed to play.
- Progress is stored locally in `~/.leetops/`.
- The scenario manifest schema lives in [`manifest/scenario.schema.json`](manifest/scenario.schema.json).

## Related repositories

- [`leetops/scenarios`](https://github.com/leetops/scenarios): scenarios and base images

## Licence

[MIT](LICENSE)
