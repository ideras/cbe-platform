# Code quality: copies, long and complex functions, dead code

Two rules keep the code from growing harder to change:

1. **A change adds no new debt.** Before a pull request, `make quality` checks what the branch adds to `main` and fails on a new
   copy of code, a new function that is too long or too complex, or new dead code. What was there before does not fail it.
2. **The old debt is paid on purpose.** `make quality-report` lists all of it, with counts; it is paid in small pull requests of
   their own (below), never on the side of a feature.

| | Go (`.golangci.yml`, `scripts/quality.py`) | Frontends (`apps/*/frontend/.fallowrc.json`) |
|---|---|---|
| Copies | 75 tokens or more (about ten of our lines): `dupl` in a module (golangci-lint), and across modules | 50 tokens and 5 lines (fallow) |
| Long functions | more than 60 lines (comments not counted) or 40 statements (`funlen`) | not checked: fallow has no rule for length, so a long function fails only when it is also complex |
| Complex functions | cognitive complexity over 30 (`gocognit`) | cyclomatic over 20, cognitive over 15 |
| Dead code | unexported code nothing uses (`unused`); functions no program or test reaches (`deadcode`) | unused files, exports, class members, imports that do not resolve |
| Tests | checked for copies and unused code, not for length or complexity | the same |

## Before a pull request: `make quality`

```
make quality            # Go and both frontends; about a minute
python3 scripts/quality.py --only go          # or --only frontend
python3 scripts/quality.py --base origin/some-branch
```

It compares the working tree, committed or not, with the merge base of the branch and `origin/main`, and lists only what the
change adds:

- **Go, golangci-lint**, module by module: the findings on lines the change adds (`--new-from-rev`). A long or complex function is
  reported on its first line, so a new function is, and so is one whose signature changes.
- **Go, copies across modules** (`dupl`; golangci-lint sees one module at a time): copies where one side is in changed lines.
- **Go, dead functions** (`deadcode`, once across all modules, with tests counted as callers): those dead now and not in the
  merge base, which includes a function whose last caller the change removed. The merge base's list is cached in
  `~/.cache/cbe-quality`. It is worked out for this machine's OS and for Windows; macOS code needs cgo, so only a Mac checks it.
- **Frontends**, `fallow audit` in each: fallow works out from a snapshot of the merge base what the change introduced. A
  finding marked *(warning only)* does not fail the check.

A new finding is fixed, or kept on purpose with the reason next to it:

- Go: `//nolint:funlen // the steps of the installer, in order` on the line golangci-lint reports. A kept copy across modules is
  added to `KEPT_COPIES` in `scripts/quality.py`, with why.
- Frontends: `// fallow-ignore-next-line complexity -- why` on the line above (in a template, `<!-- fallow-ignore-next-line complexity -- why -->`).

The usual fix for a long function is to give its steps names: each step becomes a function, and the long one reads as the list
of them. For a copy, the shared part moves to one place (a function, a component, `shared/` for Go code two modules use).

## The tools: `make quality-tools`

| Tool | Version | Built |
|---|---|---|
| golangci-lint | v2.15.0 | `go install`, with the Go installed here |
| deadcode | golang.org/x/tools v0.53.0 | the same |
| dupl | github.com/mibk/dupl v1.1.0 | the same |
| fallow | 3.53.0 | none: `npx` fetches it |

The versions are in `scripts/quality.py`. The Go tools must be built with a Go at least as new as the one that runs them: a
golangci-lint built with Go 1.26 cannot read Go 1.27's standard library (it panics with *file requires newer Go version*). The
check stops with *run make quality-tools* when that happens, after a Go upgrade for instance. Our modules ask for Go 1.26.8, the
version CI uses; a newer local Go builds them too.

Two settings matter and are easy to lose:

- `issues.uniq-by-line: false`: golangci-lint shows one finding a line by default, and `funlen` and `gocognit` both report on a
  function's first line, so one of them hid the other.
- `run.build-tags: [bindings]`: the apps embed `frontend/dist`, which a checkout without built frontends does not have;
  `assets_bindings.go` stands in for it under that tag. `deadcode` gets the same tag.

fallow runs in each frontend's folder, not at the root (there is no `package.json` there). Its settings say what it cannot see:
the `$proctor-api`/`$student-api` alias of `vite.config.js` (its two targets are entry points), a component's exported instance
methods, class members called from a component's script (a warning only). A copy fails the check (fallow only warns by default);
a CRAP score is off (without a coverage file it is the cyclomatic complexity squared); a component's template counts as one
function, so its cognitive complexity is a warning only.

## The debt: `make quality-report`

Every finding, with counts at the end. On 2026-12-07 (`main` at a59ed7b):

| | Count |
|---|---|
| Go: copies in a module (`dupl`, both sides counted) | 38 |
| Go: functions over 60 lines or 40 statements | 99 |
| Go: functions over cognitive complexity 30 | 69 |
| Go: unused code | 10 |
| Go: copies across modules (and 3 kept on purpose) | 2 |
| Go: functions no program or test reaches | 4 |
| proctor frontend: copied blocks / complex functions and templates / dead code | 70 / 47 / 3 |
| student frontend: copied blocks / complex functions and templates / dead code | 0 / 12 / 9 |

A pull request that pays debt:

- does one thing: one package's copies, or one long function (one file at most), branched from `main`;
- changes the structure, never the behaviour: before the change, `go test -cover` shows which branches of the function the tests
  reach, and tests are added for the ones they do not;
- passes `go test -race` for the module and `make quality`, and lowers the counts above (the pull request says by how much).

The order: dead code first, then copies, then the complex functions of the exam (the student's monitor, the server's sessions),
one by one and not on an exam day, then the long functions that are a list of steps. The development tools (`internal/loadtest`,
`cmd/cbe-agent-cli`) and the test fakes come last.
