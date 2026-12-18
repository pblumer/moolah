# Development

Status: M0.1. The program serves a start page and stores nothing. Do not enter or import real financial data.

## Requirements

To build: Go (version in `go.mod`), Node.js 24 or later with npm, and make. The race detector also needs a C compiler. The finished executable needs none of these.

## Commands

| Command | Effect |
| --- | --- |
| `make build` | Compile the frontend and build `bin/moolah` |
| `./bin/moolah` | Start on `http://127.0.0.1:7420/`; stop with Ctrl+C |
| `./bin/moolah serve --port 0` | Start on a free port and print the address |
| `./bin/moolah version` | Show version, commit and platform |
| `make check` | Formatting, static analysis, vulnerability scan, all tests and the smoke test |
| `make smoke` | Launch the built executable without PATH in an empty directory |
| `make release` | Cross-compile all targets into `bin/release/` |
| `npm --prefix web run format` | Format the frontend |

The server accepts loopback connections only, and there is no option to change that yet.

## Structure

- `cmd/moolah`: command line.
- `internal/branding`: the only definition of the product name. The executable name is also set in the Makefile and CI workflow.
- `internal/transport/httpserver`: UI delivery, Host validation and security headers.
- `web`: TypeScript, styles and the `en`/`de` catalogs. `web/dist` is generated and embedded.
- `test/smoke`: tests a finished executable.

Development-only npm packages are TypeScript, Biome (lint and format) and the Node.js type definitions. There is no bundler and no runtime dependency in Go or JavaScript.

## Platforms

CI builds Linux, macOS and Windows for amd64 and arm64. It launches linux/amd64, darwin/arm64 and windows/amd64. The other three targets are built but not launched, so they are not verified.

## Test data

See the [test data policy](../testdata/README.md).
