### Prerequisites

- Go 1.26.11 or later (`go.mod` is the source of truth for the minimum)
- `make`, `git` command

### Install tools for development

Firstly, you need to install the following tools for development. So, you clone the repository and install the tools.

```shell
git clone git@github.com:nao1215/sqly.git
cd sqly
```

If you execute the following command, the tools are installed.  The tools are used for linting, formatting, and testing.

```shell
make tools
```

| Tool | Description |
| :--- | :--- |
| [Songmu/ghch](https://github.com/Songmu/ghch) | Generate changelog from git history, tags and merged pull requests |
| [charmbracelet/vhs](https://github.com/charmbracelet/vhs) | Write terminal GIFs as code for integration testing and demoing your CLI tools. |
| [golangci/golangci-lint](https://github.com/golangci/golangci-lint) | Linters Runner for Go |
| [mock/mockgen](https://github.com/uber-go/mock) | Mocking framework for the Go programming language |
| [fe3dback/go-arch-lint](https://github.com/fe3dback/go-arch-lint) | GoLang architecture linter |

`make tools` installs exactly the table above. It does not install
[atago](https://github.com/nao1215/atago), the end-to-end runner, because the
E2E suite runs the built `sqly` binary rather than linking a library; install it
separately with the version CONTRIBUTING.md pins, which is the one CI uses:

```shell
$ go install github.com/nao1215/atago@v0.31.0
```

### Build & Test
```shell
$ make build
$ make test
```

`make test` runs the unit tests with coverage. The end-to-end suite is separate:

`make test-e2e` runs the atago specs in `e2e/atago/` against the built binary,
and `make smoke` runs the pure-Go binary smoke tests, which are portable to
Windows:

```shell
$ make test-e2e
$ make smoke
```

CI also runs the unit tests under the race detector, and as `GOARCH=386`, where
`int` is 32 bits. The 386 job leaves out the packages that import
github.com/moov-io/ach, which does not compile for 386; the release ships only
64-bit binaries.

```shell
$ go test -race ./...
$ GOARCH=386 go test ./config ./domain/... ./infrastructure ./infrastructure/memory ./infrastructure/persistence
```

`make coverage` measures the unit and E2E tests together. The Coverage workflow
fails a pull request that lowers the total or takes it below 94%.

### Generated inputs

The property-based, metamorphic and differential tests draw their inputs with
[rapid](https://pkg.go.dev/pgregory.net/rapid), a hundred per test in `make test`.
`main_property_test.go` writes one generated table as CSV, TSV, LTSV and
gzip-compressed CSV and checks that sqly answers the same query the same way
from each (metamorphic), and that what sqly prints is what the database filesql
loads from the file answers through `database/sql` (differential). Draw more, or
replay a failure from the seed it prints:

```shell
$ go test . -run '^Test(Metamorphic|Differential)_' -rapid.checks=5000
$ go test . -run '^TestMetamorphic_' -rapid.seed=<seed>
```

The fuzz targets (`FuzzQuoteRoundTrip` and the others under `shell/` and
`infrastructure/`) run their seed corpus in `make test`. The Fuzz workflow
searches each one for 15 seconds on every pull request that changes Go code
or a fuzz corpus, and for five minutes every night:

```shell
$ go test ./shell -run '^$' -fuzz '^FuzzSplitSQLStatements$' -fuzztime 1m
```

### Generated code

`make generate` runs `go generate ./...`, which today means one generator: the
`//go:generate mockgen` lines in `domain/repository/` and `usecase/` that produce
the gomock doubles under `infrastructure/mock/` and `interactor/mock/`. Run it
after changing one of those interfaces and commit the regenerated files; the
CheckAutoGenerateFiles workflow fails when they are out of date.

Application wiring is not generated. `di/di.go` is a hand-written composition
root; see CONTRIBUTING.md for what to do when you add a constructor.

### Finding code nothing reaches

Removing a feature tends to leave a function whose last caller went with it, and
tests keep such a function compiling and covered, so nothing else notices:

```shell
$ go run golang.org/x/tools/cmd/deadcode@latest ./...
```

Findings under `testutil/` are expected, because deadcode does not see test
binaries. A finding anywhere else is a function to delete or a caller to
restore. It is not part of `make lint`, since it is a whole-program analysis run
occasionally rather than a gate on every change.

### Demo GIFs

The README and GitHub Pages embed demo GIFs under `doc/img/`, each rendered from a
matching `doc/vhs/*.tape` by [vhs](https://github.com/charmbracelet/vhs). Rerun
`make demo` after you change a tape, add a new demo, or change a documented
workflow whose GIF should reflect it:

```shell
$ make demo
```

`make demo` needs vhs, ttyd, and ffmpeg, so it is not run in CI. Instead, the
`TestDemoAssetsInSync` docs-sync test guards against drift without rendering: it
fails when a tape declares an `Output` GIF that does not exist (a tape changed or
added without `make demo`), or when the README embeds a GIF that no tape produces.
Commit the regenerated GIF together with the tape change so this check stays green.

Not every workflow has its own GIF. The `--sql-file --output` workflow is
intentionally not given one: its result goes to a file rather than the terminal,
so there is nothing visually distinct to capture beyond the existing `--sql-file`
and `--output` demos. Add a tape only when a workflow has a meaningful on-screen
result.

### Mutation testing

[gomagi](https://github.com/nao1215/gomagi) changes one comparison, bound,
arithmetic or logical operator at a time and runs the tests that reach it; a
mutant no test notices is a line the tests execute without checking it. The
Mutation workflow mutates every package on each pull request and once a week:

```shell
$ go install github.com/nao1215/gomagi/cmd/gomagi@latest
$ gomagi run ./...
$ gomagi run --diff origin/main ./...   # only the lines changed since origin/main
```

The full run took 4m10s on 2026-12-01 with `--workers 4` on a 32-CPU machine.
Score (killed / (killed + lived)) of that run; a timed-out mutant is one whose
tests no longer finish, counted apart from both:

| Package | Killed | Lived | Not covered | Timed out | Score |
|---|---|---|---|---|---|
| `shell` | 1025 | 186 | 25 | 9 | 84.64% |
| `domain/model` | 195 | 32 | 0 | 0 | 85.90% |
| `domain/sqltext` | 160 | 7 | 0 | 18 | 95.81% |
| `config` | 125 | 17 | 5 | 0 | 88.03% |
| `infrastructure/persistence` | 67 | 8 | 2 | 0 | 89.33% |
| `infrastructure/filesql` | 48 | 10 | 3 | 0 | 82.76% |
| `infrastructure/memory` | 37 | 2 | 6 | 1 | 94.87% |
| `testutil` | 33 | 5 | 3 | 0 | 86.84% |
| all | 1730 | 268 | 44 | 28 | 86.59% |

The root package, `di`, `domain/cleanup`, `infrastructure`, `interactor` and
`internal/sqlname` hold fewer than twenty mutants each. gomagi also inverts
`&&` and `||`, `break` and `continue`, and assignments, which gremlins left
out, so these scores are lower than the gremlins ones recorded before. The
workflow fails a run below 85%, one point under the score above. Most of the
mutants still alive are equivalent: a bound that cannot be reached, or a guard
whose other branch gives the same result.
