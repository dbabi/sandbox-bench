---
name: docs-review
description: Review a change to sandbox-bench's reader-facing docs (README.md, SECURITY.md, DECISIONS.md, STATUS.md, AGENTS.md, docs/*.md, mascot/README.md, results/README.md) against docs/STYLE.md. Use for any docs diff or PR, or when asked to check the README.
---

# Review a docs change

Adapted from agentbox's `.claude/skills/docs-review/SKILL.md` (github.com/dbabi/agentbox, Apache-2.0).

The standard is `docs/STYLE.md`. Read it first. The reader is a developer who builds or runs sandboxes and has never heard of sandbox-bench.

## Steps

1. Find the change: `git diff origin/main...HEAD -- '*.md'`, or the PR diff. Read each changed page in full, not just the diff.
2. Run `hack/docs-lint.sh`. Every line it prints is a finding. Fix the cause, not the pattern: drop planning jargon, redact the private string, fix the link.
3. Read the README top to bottom as a newcomer. Stop at every term, ID or reference you would not know. Each one is a finding unless the page explains it.
4. Go through the review checklist at the end of `docs/STYLE.md`, item by item.
5. Check every number and every claim:
   - A number matches a file under `results/`, the command in that run's `commands.txt`, and the commit in its `env.json` or its row in `results/README.md`. The row's state is published.
   - A claim that something is built, done, tested or works today matches the code (`cmd/`, `internal/`, `hack/`, `vm/`), `results/README.md`, or a closed issue with a proof comment.
   - If nothing backs it, it is a finding. Say what the code or the run shows.
6. Check that each command states its machine (the macOS host or the Linux VM) and whether it needs root, and that a command that restarts or deletes a VM carries a warning before it.

## Output

One finding per line, most important first:

```text
README.md:41: <what is wrong, in one short sentence>
  fix: <the full replacement line>
```

Use `DELETE` as the fix to remove a line. If a fix moves text to another page, name the page and give the line to add there.
End with one line: `lint: pass` or `lint: fail`, and the number of findings.
Do not rewrite pages you were not asked to change. Do not report style preferences that the standard does not cover.
