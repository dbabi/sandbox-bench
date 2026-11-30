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
| python | firecracker-restore | 5 | reached max 5 | -2.2 | 0.5 | 5.4 | 4.6 | 18.2 | 1.8 | 914 |
| python | runsc | 5 | reached max 5 | 24.0 | 28.3 | 9.9 | 36.0 | 77.9 | 19.8 | 123 |
| python | runsc-kvm | 10 | reached max 10 | 29.0 | 32.4 | 6.1 | 22.5 | 57.0 | 20.2 | 149 |
