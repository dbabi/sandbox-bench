#!/bin/sh
# docs-lint.sh: check reader-facing docs against docs/STYLE.md. Prints file:line: rule for each problem.
# Usage: hack/docs-lint.sh [file.md ...]
# Adapted from agentbox's hack/docs-lint.sh (github.com/dbabi/agentbox, Apache-2.0).
# These are regression guards: they catch known jargon, private strings and broken links, not bad prose.
set -u

if [ $# -eq 0 ]; then
	cd "$(dirname "$0")/.." || exit 2
	set -- README.md SECURITY.md DECISIONS.md STATUS.md AGENTS.md mascot/README.md docs/*.md
fi

# name, grep flags (i = ignore case, - = exact case), POSIX ERE
rules=$(cat <<'R'
plan-version	i	(plan|design)[[:space:][:punct:]]+v[0-9]+([.][0-9]+)*
staffing	i	(^|[^[:alnum:]_])([0-9]+|one|two|three|four|five)[[:space:]-]+engineers?([^[:alnum:]_]|$)
author-path	-	/Users/[[:alnum:]_.-]+/|/home/[[:alnum:]_.-]+/|/Volumes/[[:alnum:]_.-]+/
private-key	-	-----BEGIN ([A-Z]+ )?PRIVATE KEY-----
R
)
tab=$(printf '\t')
bad=0
tmp=$(mktemp) || exit 2
trap 'rm -f "$tmp"' EXIT

for f do
	[ -f "$f" ] || continue
	while IFS=$tab read -r name flags re; do
		if [ "$flags" = i ]; then hits=$(LC_ALL=C grep -En -i -e "$re" "$f"); else hits=$(LC_ALL=C grep -En -e "$re" "$f"); fi
		for n in $(printf '%s\n' "$hits" | cut -d: -f1); do
			echo "$f:$n: $name"
			bad=1
		done
	done <<R
$rules
R
	# relative links and images must name a file that exists; fenced code is skipped
	awk '/^[[:space:]]*(```|~~~)/ { f = !f; next } f { next } {
		s = $0
		while (match(s, /\]\([^)[:space:]]+\)/)) { print NR "\t" substr(s, RSTART + 2, RLENGTH - 3); s = substr(s, RSTART + RLENGTH) }
	}' "$f" > "$tmp"
	dir=$(dirname "$f")
	while IFS=$tab read -r n target; do
		case $target in http://* | https://* | mailto:* | '#'*) continue ;; esac
		[ -e "$dir/${target%%#*}" ] && continue
		echo "$f:$n: broken-link $target"
		bad=1
	done < "$tmp"
done
exit $bad
