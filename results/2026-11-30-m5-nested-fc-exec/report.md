### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exec | warm | 1 | crun | exec | 30 | 0 | 0 | 0 | 0 | 12.9 | 22.1 | 22.7 | 22.7 | 0.28 |
| exec | warm | 1 | firecracker | exec | 30 | 0 | 0 | 0 | 0 | 1720 | 1879 | 2031 | 2031 | 37.80 |
| exec | warm | 1 | runc | exec | 30 | 0 | 0 | 0 | 0 | 45.5 | 54.4 | 87.0 | 87.0 | 1.00 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| exec | warm | 1 | crun | create 5.7 → start 8.5 → exec 12.9 | 13.3 |
| exec | warm | 1 | firecracker | spawn 2.2 → configure 3.9 → start 12.6 → booted 1700 → exec 1720 | 5.3 |
| exec | warm | 1 | runc | create 21.2 → start 26.8 → exec 45.5 | 108 |
