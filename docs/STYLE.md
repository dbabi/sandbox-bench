# Docs standard

This standard covers every page a reader sees: `README.md`, `SECURITY.md`, `DECISIONS.md`, `STATUS.md`, `docs/*.md` and `docs/design/*.md`.
It is adapted from the agentbox docs standard (github.com/dbabi/agentbox, `docs/STYLE.md`, Apache-2.0).

## Who the reader is

A developer who builds or runs sandboxes and has never heard of sandbox-bench.
They want to know, in this order: what it measures, what the numbers are, whether they can trust them, and how to rerun them.

## Rules

1. **Measured, not claimed.**
   Every number links to, or sits next to a link to, the `results/` run it came from.
   "Fast", "slow" and "better" need a number beside them.
   A number that will change, such as a time or a count, says "at the time of writing" or names its run.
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

Keep this order: What is sandbox-bench, Status (Works today, Not yet), Why, Quickstart (first success in 5 minutes), Features (Built, then Designed, not built), Architecture, Security model, Roadmap (the milestones), Contributing, License.
The result tables and the caveats live in `docs/RESULTS.md`; the README keeps one headline table that links to them.
The architecture, the plan, the gates and the "Needs you" list live in `docs/design/ARCHITECTURE.md` and `docs/design/PLAN.md`.

The roadmap is an ordered list. Each item has one status: done, in progress, next or planned. No dates.

## How it is checked

`hack/docs-lint.sh` runs in CI. It fails on planning jargon, private paths and keys, and relative links and images that do not resolve.
It runs the private rules over every tracked file under `results/` as well, with `.gz` files decompressed.
It is a regression guard, not a judge of prose.

## Review checklist

The docs-review skill (`.claude/skills/docs-review/SKILL.md`) walks through these, in order.

1. Each number links to its `results/` run, and that run's row in `results/README.md` says published.
2. A number that will change says "at the time of writing" or names its run.
3. Works today and Not yet have five bullets or fewer each, and each bullet matches the code.
4. Each roadmap line has one status and an issue link.
5. Each command names its machine and whether it needs root. A command that restarts or deletes a VM has a warning before it.
6. Each limit of the method is stated once, in Caveats.
7. Nothing private: no local paths, user names, employer names, internal hosts or credentials.
8. Plain words: one idea per sentence, active voice, about 20 words or fewer.
