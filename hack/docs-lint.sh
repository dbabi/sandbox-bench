#!/bin/sh
# docs-lint.sh: check reader-facing docs against docs/STYLE.md, and result files for private strings.
# Prints file:line: rule for each problem.
# Usage: hack/docs-lint.sh [file ...]
# With no files it checks the pages STYLE.md covers, plus every tracked file under results/.
# A file under results/ gets only the private rules, except the index, results/README.md.
# A .gz file is checked decompressed.
# Adapted from agentbox's hack/docs-lint.sh (github.com/dbabi/agentbox, Apache-2.0).
# These are regression guards: they catch known jargon, private strings and broken links, not bad prose.
set -u

if [ $# -eq 0 ]; then
	cd "$(dirname "$0")/.." || exit 2
	# shortcut: the file list splits on whitespace; no name under results/ has any
	# shellcheck disable=SC2046
	set -- README.md SECURITY.md DECISIONS.md STATUS.md AGENTS.md mascot/README.md docs/*.md docs/design/*.md $(git ls-files results)
fi

# name, grep flags (i = ignore case, - = exact case), scope (all = docs only, private = docs and results), POSIX ERE.
# The private rules match a shape, never a real name: this file is public too.
rules=$(cat <<'R'
plan-version	i	all	(plan|design)[[:space:][:punct:]]+v[0-9]+([.][0-9]+)*
staffing	i	all	(^|[^[:alnum:]_])([0-9]+|one|two|three|four|five)[[:space:]-]+engineers?([^[:alnum:]_]|$)
author-path	-	private	/Users/[[:alnum:]_.-]+/|/home/[[:alnum:]_.-]+/|/Volumes/[[:alnum:]_.-]+/
private-key	-	private	-----BEGIN ([A-Z]+ )?PRIVATE KEY-----
search-domains	i	private	search domains:[[:space:]]*(\[[^]]|[^[<[:space:]])
R
)
tab=$(printf '\t')
bad=0
tmp=$(mktemp) || exit 2
trap 'rm -f "$tmp" "$tmp.in" "$tmp.links" "$tmp.all" "$tmp.private"' EXIT
# one pattern per line, for a quick first pass: most files match none
printf '%s\n' "$rules" | cut -f4 > "$tmp.all"
printf '%s\n' "$rules" | awk -F "$tab" '$3 == "private" { print $4 }' > "$tmp.private"

# check <file> <all|private>: run the rules for docs (all) or for result files (private)
check() {
	in=$1
	case $1 in *.gz)
		if ! gzip -dc "$1" > "$tmp.in"; then
			echo "$1:0: unreadable-gzip"
			bad=1
			return
		fi
		in=$tmp.in ;;
	esac
	# case-insensitive, so it finds a superset of what the rules below find
	LC_ALL=C grep -Eqai -f "$tmp.$2" "$in" || return 0
	while IFS=$tab read -r name flags scope re; do
		[ "$2" = all ] || [ "$scope" = private ] || continue
		if [ "$flags" = i ]; then hits=$(LC_ALL=C grep -Ena -i -e "$re" "$in"); else hits=$(LC_ALL=C grep -Ena -e "$re" "$in"); fi
		for n in $(printf '%s\n' "$hits" | cut -d: -f1); do
			echo "$1:$n: $name"
			bad=1
		done
	done <<R
$rules
R
}

# links <file>: every relative link, image and reference definition outside fenced code must name a file that exists
links() {
	dir=$(dirname "$1")
	# blank fenced code, so line numbers stay right
	awk '/^[[:space:]]*(```|~~~)/ { f = !f; print ""; next } { print (f ? "" : $0) }' "$1" > "$tmp"
	awk '{
		s = $0
		while (match(s, /\]\([^)[:space:]]+\)/)) { print NR "\t" substr(s, RSTART + 2, RLENGTH - 3); s = substr(s, RSTART + RLENGTH) }
		s = $0
		while (match(s, /(src|href)="[^"]+"/)) { t = substr(s, RSTART, RLENGTH); sub(/^[a-z]+="/, "", t); sub(/"$/, "", t); print NR "\t" t; s = substr(s, RSTART + RLENGTH) }
		if (match($0, /^\[[^]]+\]:[[:space:]]+[^[:space:]]+/)) { t = $0; sub(/^\[[^]]+\]:[[:space:]]+/, "", t); sub(/[[:space:]].*/, "", t); print NR "\t" t }
	}' "$tmp" > "$tmp.links"
	while IFS=$tab read -r n target; do
		case $target in http://* | https://* | mailto:* | '#'*) continue ;; esac
		[ -e "$dir/${target%%#*}" ] && continue
		echo "$1:$n: broken-link $target"
		bad=1
	done < "$tmp.links"
}

for f do
	[ -f "$f" ] || continue
	case $f in
	results/README.md | */results/README.md) check "$f" all; links "$f" ;; # the index is a doc
	results/* | */results/*) check "$f" private ;;
	*) check "$f" all; links "$f" ;;
	esac
done
exit $bad
