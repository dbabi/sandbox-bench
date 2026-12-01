# sandbox-bench: Build Plan

**What we're building:** a benchmark of how fast a sandbox starts, and what an idle one costs in memory. It runs on your own machine, for runc, crun, gVisor, Firecracker and a full VM. It drives each runtime directly, with no daemon in the way. A sandbox counts as ready only when a REPL inside it has answered. Every number comes with its raw data and the exact commands, so anyone can rerun it and compare. The first release (v1) installs on a Linux machine or an Apple silicon Mac in minutes. It ships with measured results from a nested Mac and a bare-metal x86 PC.

**Where the details live:** the components, decisions, security model and failure modes are in [ARCHITECTURE.md](ARCHITECTURE.md). Each decision's reason is in [DECISIONS.md](../../DECISIONS.md). This file covers the order of work, its gates, and what only the owner can decide.

## Defaults (already decided; change any time)

| Item | Default |
|---|---|
| Name | `sandbox-bench`; the binary is `sbbench` |
| License | Apache-2.0 |
| Language | Go, 1.26.11 or later by `go.mod`, plus bash scripts; one dependency, `golang.org/x/sys`. CI and the runs use 1.26.11, and `env.json` records the version. |
| Platforms for v1 | Linux on amd64 and arm64, as root (#90); macOS on Apple silicon M3 or later, through a Lima VM with nested virtualization |
| Runtimes | runc, crun, runsc on systrap and KVM, Firecracker cold boot, restore (file and userfaultfd) and vsock, and a full Lima VM; Kata (#15) and the jailer (#30) planned |
| Dev machine | Apple M5 Pro, macOS 26, one Lima VM of 4 vCPUs and 6 GiB |
| Bare metal | A spare x86 PC (#12) |
| CI | GitHub-hosted ubuntu-26.04 runners: amd64, which has `/dev/kvm`, and arm64, which has none |
| Results | Committed under `results/` as raw JSONL, `commands.txt`, `env.json` and `report.md`, one row each in [`results/README.md`](../../results/README.md) |
| Release | A signed tarball of `sbbench` and its helpers for linux/amd64 and arm64, on GitHub Releases (#94, #100) |
| Team and time | One maintainer working with coding agents. About 5 weeks of work to v1, after the VM crash (#32) is fixed and the PC is set up. |
| Process | [AGENTS.md](../../AGENTS.md): an issue first, a branch per issue, a pull request with its checks and runs, a squash merge |

## Where we are (2026-12-01)

Milestone 1 is in progress. Every number so far is from one machine: an Apple M5 Pro, inside a Lima VM with nested virtualization.

**Built and measured:**

| Piece | Evidence |
|---|---|
| The full matrix: time to first exec and to a ready Python or Node REPL, warm, cold and 10 at once, for runc, crun, runsc on both platforms, Firecracker boot and restore, and a full VM | [`2026-11-29-m5-nested`](../../results/2026-11-29-m5-nested/report.md) |
| Memory per idle sandbox, four ways, with a fit estimate | [`2026-11-29-m5-nested`](../../results/2026-11-29-m5-nested/report.md) |
| Firecracker's first exec as a real process, against runc and crun | [`2026-11-30-m5-nested-fc-exec`](../../results/2026-11-30-m5-nested-fc-exec/report.md) |
| Teardown as kill then delete, for every OCI runtime | [`2026-11-30-m5-nested-lane-11-10`](../../results/2026-11-30-m5-nested-lane-11-10/C-teardown-report.md) |
| Docker's default seccomp profile: start cost, cost per call, filter sizes and paths | [`seccomp-2`](../../results/2026-11-30-m5-nested-seccomp-2/report.md), [`seccomp-cost`](../../results/2026-12-01-m5-nested-seccomp-cost/report.md), [`seccomp-filter`](../../results/2026-12-01-m5-nested-seccomp-filter/report.md), [`seccomp-path`](../../results/2026-12-01-m5-nested-seccomp-path/report.md) |
| Snapshot restore from a file mapping against userfaultfd | [`2026-11-30-m5-nested-uffd-2`](../../results/2026-11-30-m5-nested-uffd-2/report.md) |
| KSM page merging across idle sandboxes | [`2026-11-30-m5-nested-ksm`](../../results/2026-11-30-m5-nested-ksm/report.md) |
| Firecracker over vsock, with and without a serial console | [`2026-11-30-m5-nested-vsock`](../../results/2026-11-30-m5-nested-vsock/report.md) |
| On-CPU and off-CPU flame graphs | [`2026-11-29-m5-nested/flame`](../../results/2026-11-29-m5-nested/flame/), [`2026-11-30-m5-nested-offcpu/flame`](../../results/2026-11-30-m5-nested-offcpu/flame/) |
| The safety checks behind the security model | [`2026-12-01-m5-safety-checks`](../../results/2026-12-01-m5-safety-checks/) |
| Process and CI: results checks, skip list, integration tests on the runners, a weekly container benchmark | [ci.yml](../../.github/workflows/ci.yml), [bench.yml](../../.github/workflows/bench.yml) |

**Not yet:** the full matrix at one commit, which a VM crash on this Mac blocks (#32, #40). Also not yet: any machine but this one, an install path for Linux hosts (#90), and a release.

## Milestones (each gate must pass before the next milestone starts)

The gates are copied from the [GitHub milestones](https://github.com/dbabi/sandbox-bench/milestones), where each issue sits in its milestone with a "Done when" line.

| Milestone | Gate | Issues | State |
|---|---|---|---|
| 1. Harness and nested-M5 results | The full matrix (`hack/bench.sh`, full mode) runs at one main commit on the nested M5 (#40). Its `commands.txt` ends its last block with `# finished <UTC> status=0`. It may resume through `hack/bench-resume.sh`, with partial lines moved to `*.crashed.jsonl`. The userfaultfd rows in bursts and density (#17) are in that run, or have a "Not run (#N)" line. So is Firecracker with KSM (#18). Every number in README.md and docs/RESULTS.md comes from that run, or names its run and commit. TestRunsFinished, TestReportsCurrent and `results-diff` pass on it. Evidence: `results/<run>/` and its row in `results/README.md`. | #40, #32, #17, #18, #102, #89 | in progress |
| 2. Install and run anywhere | On clean ubuntu-26.04 runners, amd64 and arm64, the README quickstart reaches a `report.md` with runc and crun rows. It takes 5 min or less, timed by a CI job whose log is kept under `results/` (#92). From a Mac with no VM, it takes 15 min or less, timed once under `results/` (#93). `sbbench doctor` names each missing prerequisite: root, cgroup v2, `/dev/kvm`, each runtime and image, free memory and disk. A test removes each in turn (#91). `provision.sh` pins every amd64 and arm64 download, and a wrong checksum stops it before any install (#90). Two builds of one commit on different runners give identical checksums (#94). The Firecracker and runsc-kvm rows run in CI on the amd64 runner (#64). Nothing the harness starts listens outside 127.0.0.1 or a Unix socket, by #90's listener check. Scripts that run on the Mac live outside `results/`, and `hack/check.sh` runs no Go file there (#103). Evidence: `results/<run>/` for each timed run, and the CI run IDs. | #90, #91, #92, #93, #94, #64, #103 | next |
| 3. Bare metal and more runtimes | The full matrix runs at one main commit on the bare-metal x86 PC, and ends with status=0 (#12, #41). It has a Kata row (#15) and a Firecracker-with-jailer row (#30). Each is timed to the same ready point as the others. A table in docs/RESULTS.md compares each row's p50 ratio on bare metal with the nested M5's, from those two runs. The seccomp loops of #83 run there too. Evidence: `results/<run>/` and its row in `results/README.md`. | #12, #41, #15, #30, #83 | planned |
| 4. Results others can compare and trust | Every JSONL record kind has a versioned schema in `docs/` (#95). `sbbench validate` rejects each bad record in a test corpus, and accepts every committed run. `sbbench compare` prints each row's p50 ratio with a bootstrap interval, 95% unless `-confidence` sets another (#96). Two full-matrix runs at one commit on one machine form a pair under `results/` (#97). Every row with 30 or more samples has a run-to-run ratio interval that holds 1.0. Its confidence is 1 − 0.05/N for N such rows (Bonferroni). Each row that fails has its own issue, and the gate waits for it. A run from another machine lands through a documented pull request path, and passes the results checks (#98). The Caveats in docs/RESULTS.md answer or bound the nested cost, from a run (#13). The off-CPU critical path for runc sums to within 20% of its p50 time to ready (#50). Evidence: each run's `results/<run>/` and its row in `results/README.md`. | #95, #96, #97, #98, #13, #50 | planned |
| 5. Benchmark and first release | The quickstart works on a clean machine. Fresh amd64 and arm64 runners and a Mac with no VM reach a first report within milestone 2's times. They use the release's signed artifacts, not a checkout build (#100, #104). The benchmarks are measured: the full matrix runs at the release commit on the nested M5 and the bare-metal PC. Both end with status=0. Every number in README.md and docs/RESULTS.md comes from them, or names its run and commit (#104). An outside review of the method and the security model is done (#99). Each finding is fixed, or recorded in DECISIONS.md. The release is signed: its tarball and checksums verify with the documented command (#100). A CI job rebuilds the same checksums from the tag. CodeQL, Dependabot alerts and private vulnerability reporting are on, with no open alert (#47). Evidence: the release, each run's `results/<run>/`, and the CI run IDs. | #104, #99, #100, #47 | planned |

## Needs you

Decisions and steps that only the owner can take. Each has a recommendation, and the default that holds until you answer.

1. **The VM crash on this Mac** (#32, about 5 min). File an Apple Feedback report with one crash file, `com.apple.Virtualization.VirtualMachine-2026-11-30-165235.ips`, then restart the Mac. **Recommendation:** do both; the restart tells us whether the crash rate drops. Until then, milestone 1's matrix waits.
2. **The bare-metal PC** (#12, #41, about 1 h). Install Ubuntu Server 26.04 on the spare x86 PC. Give the agent an SSH key for one account on it. **Recommendation:** use the PC rather than a cloud bare-metal instance, which would cost money by the hour. Milestone 3 waits for it.
3. **Repo settings** (#47, about 5 min). Turn on CodeQL, Dependabot alerts and private vulnerability reporting, and set the squash message. SECURITY.md sends reporters to private reporting, which is off today. **Recommendation:** turn all four on now. Milestone 5's gate needs them, with no open alert. **Default:** the settings stay off, and milestone 5 waits.
4. **Record runs beside other VMs** (D31, asked in #45, about 1 min). May a record run start while other VMs run on the Mac? **Recommendation and default:** yes; `hostload.txt` logs their count, so the contention is on record.
5. **The signing key** (#100). Choose how releases are signed. **Recommendation:** a minisign key that you make once and keep offline, as agentbox does. The private key never reaches the repo or CI. The alternative is Sigstore signing from CI, which needs no key but ties trust to GitHub's identity. **Default:** no key, so no release.
6. **The outside reviewer** (#99). Choose who reviews the method and the security model before the release. **Recommendation:** someone who has used gVisor or Firecracker in production, asked directly; no payment unless you decide otherwise.
7. **Publishing the first release** (#100). Your yes for the `v0.1.0` tag and the GitHub release, after milestone 5's other gates pass. **Recommendation:** publish then; nothing is released before your yes.

## Kill test

- **Repeatability:** stop publishing single-run ratios if two full-matrix runs at one commit disagree beyond their intervals on most rows (#97). Fix the method first: more samples, or a quieter machine.
- **Nested numbers:** stop treating nested numbers as guidance if most bare-metal ratios differ from the nested M5's by over 2× (#12). Publish bare-metal numbers only, and keep the nested ones as a caveat.
- **Use:** stop the portability work if no one outside the project has run it 8 weeks after the first release. That means no outside run through #98, and no issue from a user. Keep it as a personal tool, with its results public.
