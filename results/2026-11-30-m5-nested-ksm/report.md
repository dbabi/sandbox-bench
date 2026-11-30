### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|

### Density (idle sandboxes; KiB = 1024 bytes, shown as MiB)

host = drop in MemAvailable per sandbox; free = drop in MemFree; page cache = growth of the file page cache, a part of free; est. fit uses max(host, mean PSS).
Each run drops the page cache before its first start, so free and page cache count the page cache that its sandboxes pull in.
They read "reclaimed" when the kernel reclaimed memory during the run, because reclaim turns page cache back into free memory.
A page cache of "-" marks an older run that did not drop it, so its free leaves out pages that were already cached.

| workload | runtime | sandboxes | stop reason | host MiB/sb | free MiB/sb | page cache MiB/sb | PSS MiB p50 | RSS MiB p50 | cgroup MiB p50 | est. fit |
|---|---|---|---|---|---|---|---|---|---|---|
| python | crun | 40 | reached max 40 | 10.7 | 10.9 | 0.3 | 10.8 | 16.5 | 10.9 | 408 |
| python | crun +ksm | 40 | reached max 40 | 11.3 | 11.5 | 0.4 | 10.5 | 16.5 | 10.6 | 395 |
| python | runc | 40 | reached max 40 | 11.0 | 11.3 | 0.5 | 10.8 | 16.5 | 11.0 | 401 |
| python | runc +ksm | 40 | reached max 40 | 11.0 | 11.3 | 0.6 | 10.5 | 16.5 | 10.7 | 404 |
| python | runsc | 40 | reached max 40 | 21.2 | 21.9 | 1.3 | 28.4 | 78.1 | 19.9 | 156 |
| python | runsc +ksm | 40 | reached max 40 | 20.1 | 20.8 | 1.3 | 27.0 | 78.2 | 18.5 | 164 |

### KSM (density runs with -ksm)

pages sharing = further mappings of merged pages, so the memory saved; profit is net of ksmd's own bookkeeping.

| workload | runtime | sandboxes | pages sharing (MiB) | MiB saved per sandbox | profit (MiB) | full scans in the wait | wait s |
|---|---|---|---|---|---|---|---|
| python | crun +ksm | 40 | 12.1 | 0.3 | 5.4 | 3 | 0 |
| python | runc +ksm | 40 | 12.1 | 0.3 | 5.4 | 3 | 0 |
| python | runsc +ksm | 40 | 59.4 | 1.5 | 54.8 | 3 | 0 |
