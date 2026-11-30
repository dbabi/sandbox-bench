# offcpu-fold.awk: the @ns map that hack/offcpu.bt prints, as folded stacks in microseconds for
# FlameGraph's flamegraph.pl. hack/flame.sh runs it as:
#   awk -f offcpu-fold.awk <bpftrace output> | LC_ALL=C sort
# bpftrace 0.20 prints each key's kernel stack leaf first, one frame per line, each indented by
# 4 spaces, then the thread name, then the sum in ns:
#   @ns[
#       __traceiter_sched_switch+56
#       __schedule+1536
#       schedule+72
#   , python3]: 2500
# A stack it could not look up prints as nothing, so that entry is one line: "@ns[, python3]: 2500".
# The folded line is the thread name, then the frames root first:
#   python3;schedule;__schedule;__traceiter_sched_switch 3
# Offsets are dropped, so one function is one frame, and an unresolved frame (a bare address), or a
# run of them, is [unknown]. Stacks that fold alike add up, and are rounded to us only then. Lines
# outside @ns entries, such as "Attaching 4 probes...", are skipped. A malformed entry fails the run.

# ";" separates frames in the folded format.
function clean(s) { gsub(/;/, "_", s); return s }

{
	line = $0
	if (!entry) {
		if (substr(line, 1, 4) != "@ns[") next
		entry = 1
		n = 0
		line = substr(line, 5)
		if (line == "") next
	} else if (line ~ /^[ \t]/) {
		f = line
		sub(/^[ \t]+/, "", f)
		sub(/[ \t]+$/, "", f)
		sub(/[+][0-9]+$/, "", f)
		if (f ~ /^0x[0-9a-f]+$/) f = "[unknown]"
		if (f != "" && !(f == "[unknown]" && n > 0 && frame[n] == f)) frame[++n] = f
		next
	}
	# The rest of the key and the value: ", <thread name>]: <ns>".
	entry = 0
	if (substr(line, 1, 2) != ", " || !match(line, /]: [0-9]+$/)) {
		print "offcpu-fold.awk: line " NR ": not the end of an @ns entry: " $0 > "/dev/stderr"
		bad = 1
		next
	}
	s = clean(substr(line, 3, RSTART - 3))
	if (n == 0) s = s ";[unknown]"
	for (i = n; i > 0; i--) s = s ";" clean(frame[i])
	ns[s] += substr(line, RSTART + 3)
}

END {
	if (entry) {
		print "offcpu-fold.awk: the output ends inside an @ns entry" > "/dev/stderr"
		bad = 1
	}
	if (bad) exit 1
	for (s in ns) {
		us = int(ns[s] / 1000 + 0.5)
		if (us > 0) print s, us
	}
}
