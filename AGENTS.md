# Agent instructions

These rules apply to Codex, Claude and every other agent working in this repository.

## Docs

- Every change to `README.md`, `SECURITY.md`, `docs/*.md` or `docs/design/*.md` follows [docs/STYLE.md](docs/STYLE.md).
- A change to a component, an interface, a decision or a gate updates [docs/design/ARCHITECTURE.md](docs/design/ARCHITECTURE.md) or [docs/design/PLAN.md](docs/design/PLAN.md) in the same pull request. A change to a milestone's gate updates its GitHub milestone too.
- Run `hack/docs-lint.sh` before you push a docs change or a `results/` run. It must pass. CI runs it in the `lint` job.
- To review a docs change, follow [.claude/skills/docs-review/SKILL.md](.claude/skills/docs-review/SKILL.md).

## Numbers

- Every number in a doc comes from a file under `results/`, with the command that made it in that run's `commands.txt`.
- Never edit raw JSONL by hand. Rerun, or regenerate `report.md` with `sbbench report`.
- A pull request may add files under `results/`. It may change or delete only a `report.md`, `results/README.md`, or a file that `hack/testdata/results-allow.txt` lists with its reason. CI's `results-diff` step checks it.
- A run's `commands.txt` ends its last block with `# finished <UTC> status=0`, or `hack/testdata/results-unfinished.txt` says why not. Each `report.md` equals a fresh `sbbench report` of the inputs its `commands.txt` names. `hack/results_test.go` checks both.
- The pull request that adds a run directory adds its row to `results/README.md`. `hack/results_test.go` fails without it.
- Quote only runs whose `env.json` `commit` has no `-dirty` suffix. Cite a branch build as `<sha>, on the branch of PR #N`, and push the branch first, so the sha survives the squash merge.
- On a pull request, `bench.yml` builds GitHub's merge ref, so its `commit` is the merge sha. Cite the run ID and the head sha as well.

## Changes

1. Every change starts with a GitHub issue. `gh issue create --body` skips the issue forms, so write their fields yourself: Commit, Command, Machine and Evidence path for a bug or a run failure, and Commit, Command and Time for a task.
2. Branch from `main` as `issue-<n>-<slug>`. Never push to `main`.
3. Run `hack/check.sh`, plus the check in [Checks before merge](#checks-before-merge) for each path the change touches.
4. Open a pull request with `Closes #<n>`, or `Part of #<n>`, in the body.
5. Merge only when the `test` and `lint` jobs are green and the checks have run at the pull request's head. Squash merge.

## Checks before merge

The times are from real runs on the M5 Pro, at the time of writing (2026-11-30).

| Changed paths | Check | Time |
|---|---|---|
| any | `hack/check.sh` | 71 s with a cold test cache, 7 s with a warm one |
| docs only | `hack/docs-lint.sh`, a review against [docs/STYLE.md](docs/STYLE.md), and each command the change adds | 2 s for docs-lint |
| `internal/sandbox/` except `lima.go`, `internal/oci/`, `vm/sb-init`, `cmd/sbbench/runtimes_linux.go` | the VM integration test (README.md, Contributing) | 21 s of tests ([`integration.txt`](results/2026-11-30-m5-nested-vsock/integration.txt)), plus a VM start, which is not measured |
| `internal/sandbox/lima.go`, `hack/lima-baseline.sh` | `hack/lima-baseline.sh <new-run>` on the Mac. It restarts the VM five times, and the integration test never starts Lima | 171 s for 5 samples ([`lima.jsonl`](results/2026-11-29-m5-nested/lima.jsonl)) |
| `hack/provision.sh`, `vm/lima.yaml`, `hack/vm.sh` | provision again, then the VM integration test | not measured |
| `internal/bench/`, `internal/procmem/`, `internal/stats/` | a quick `bench.sh` run into a new run dir, plus the README.md and docs/RESULTS.md rows it changes | 8 min, from one local quick run |
| `internal/report/` | regenerate every committed `report.md` with the command in its `commands.txt`, and show the diff | under 1 s for all of them |
| `hack/bench.sh`, `hack/flame.sh`, `hack/hostload.sh` | `go test ./hack/`, then a quick run of the changed script in the VM | 57 s for `go test ./hack/`. A full `bench.sh` took 56 min ([`commands.txt`](results/2026-11-29-m5-nested/commands.txt), lines 1 and 234) |
| `hack/ci-bench.sh`, `.github/workflows/` | `go test ./hack/`, plus the pull request's `bench.yml` or `ci.yml` run ID | about 3 min for `bench.yml` (run 46528472828), about 1 min for `ci.yml` |

## Pull requests

- Write one line per check: '`<command>` at `<sha>` (this change on `<base>`), on `<machine>`: `<result>`, in `<time>`'. Name each check that did not run, and why. Cite a CI run by its ID, because artifacts expire after 90 days.
- Say that each new test fails on main and passes here: "fails on main (`<sha>`)". If a new test cannot build on main, name the seam it adds, or a change to the code that makes it fail.
- File each follow-up as an issue before the merge, and list it as "Follow-up: #N". A part of the issue that this pull request leaves out is "Not done: #N".
- Rebase onto `main`. Never merge `main` or another branch in. When `main` moves, rebase and push with `--force-with-lease`, because the ruleset requires an up-to-date branch. Then comment what `main` brought in, whether the patch changed, and what was run again.

## Commits

- One fix per commit. The subject is `<area>: <what is now true> (#n)`.
- The body says what was wrong and what it broke, then what the change does and why. It ends with a `Test:` or `Run:` line that names the test or the `results/<run>/`.
- Name a follow-up commit for what it does, never "address review" or "wip".
- Commit with the identity in this repository's git config, and never change it.
