# Agent instructions

These rules apply to Codex, Claude and every other agent working in this repository.

## Docs

- Every change to `README.md`, `SECURITY.md` or `docs/*.md` follows [docs/STYLE.md](docs/STYLE.md).
- Run `hack/docs-lint.sh` before you push a docs change or a `results/` run. It must pass. CI runs it in the `lint` job.

## Numbers

- Every number in a doc comes from a file under `results/`, with the command that made it in that run's `commands.txt`.
- Never edit raw JSONL by hand. Rerun, or regenerate `report.md` with `sbbench report`.
- The pull request that adds a run directory adds its row to `results/README.md`. `hack/results_test.go` fails without it.
- Quote only runs whose `env.json` `commit` has no `-dirty` suffix. Cite a branch build as `<sha>, on the branch of PR #N`, and push the branch first, so the sha survives the squash merge.
- On a pull request, `bench.yml` builds GitHub's merge ref, so its `commit` is the merge sha. Cite the run ID and the head sha as well.

## Changes

1. Every change starts with a GitHub issue.
2. Branch from `main` as `issue-<n>-<slug>`. Never push to `main`.
3. Run `hack/check.sh`. For a change to a runtime driver, also run the integration test in the VM (README.md, Development).
4. Open a pull request with `Closes #<n>` in the body.
5. Merge only when the `test` and `lint` jobs are green. Squash merge.
