### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| python | warm | 1 | firecracker-restore | ready | 20 | 0 | 0 | 0 | 0 | 172 | 245 | 299 | 299 | - |
| python | warm | 1 | firecracker-restore-uffd | ready | 20 | 0 | 0 | 0 | 0 | 207 | 464 | 682 | 682 | - |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| python | warm | 1 | firecracker-restore | spawn 2.3 → restore 6.3 → ready 172 | 5.1 |
| python | warm | 1 | firecracker-restore-uffd | spawn 2.4 → restore 9.1 → ready 207 | 2.5 |
