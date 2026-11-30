# Docs standard

This standard covers every page a reader sees: `README.md`, `SECURITY.md`, `DECISIONS.md`, `STATUS.md` and `docs/*.md`.
It is adapted from the agentbox docs standard (github.com/dbabi/agentbox, `docs/STYLE.md`, Apache-2.0).

## Who the reader is

A developer who builds or runs sandboxes and has never heard of sandbox-bench.
They want to know, in this order: what it measures, what the numbers are, whether they can trust them, and how to rerun them.

## Rules

1. **Measured, not claimed.**
   Every number links to, or sits next to a link to, the `results/` run it came from.
   "Fast", "slow" and "better" need a number beside them.
2. **Status is a promise.**
   "Works today" says what a reader can run now, and where. "Not yet" says what is missing.
   At most five bullets in each.
3. **Caveats once, plainly.**
   State each limit of the method once, in Caveats. Do not hedge every line.
4. **Plain words.**
   One idea per sentence, active voice, about 20 words or fewer. No hype, superlatives or emoji.
   If a sentence explains how to read our own table, fix the table instead.
5. **Nothing private.**
   No secrets, real credentials, private personal data, employer names or URLs, internal hostnames, or author-specific local paths, in any page, result file or commit.
   Generic paths in the VM (such as `/var/lib/sandbox-bench`) are fine.
6. **Commands and links work.**
   State the machine (macOS host or the Linux VM) and whether a command needs root.
   Warn before a command that restarts or deletes a VM.
   Every relative link points to a file that exists.

## README shape

Keep this order: one-line pitch, Status (Works today, Not yet), Results, Why, Quickstart, Method, Caveats, Closest projects, Roadmap, Development, License.

The roadmap is an ordered list. Each item has one status: done, in progress, next or planned. No dates.

## How it is checked

`hack/docs-lint.sh` runs in CI. It fails on planning jargon, private paths and keys, and relative links and images that do not resolve.
It runs the private rules over every tracked file under `results/` as well, with `.gz` files decompressed.
It is a regression guard, not a judge of prose.
