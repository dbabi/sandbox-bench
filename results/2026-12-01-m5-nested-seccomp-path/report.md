### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| getppid | warm | 1 | crun | ready | 100 | 0 | 0 | 0 | 0 | 1572 | 2149 | 2373 | 2503 | 0.98 |
| getppid | warm | 1 | crun +seccomp default | ready | 100 | 0 | 0 | 0 | 0 | 1807 | 2418 | 5566 | 5867 | 1.13 |
| getppid | warm | 1 | runc | ready | 100 | 0 | 0 | 0 | 0 | 1606 | 4248 | 5355 | 5737 | 1.00 |
| getppid | warm | 1 | runc +seccomp default | ready | 100 | 0 | 0 | 0 | 0 | 1803 | 2411 | 2725 | 3233 | 1.12 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| getppid | warm | 1 | crun | create 7.1 → start 10.5 → ready 1572 | kill 3.7 → delete 7.1 |
| getppid | warm | 1 | crun +seccomp default | create 6.9 → start 10.1 → ready 1807 | kill 3.7 → delete 7.3 |
| getppid | warm | 1 | runc | create 23.6 → start 29.3 → ready 1606 | kill 5.9 → delete 11.8 |
| getppid | warm | 1 | runc +seccomp default | create 35.2 → start 41.3 → ready 1803 | kill 6.0 → delete 11.1 |

### Syscall loops (p50 ms of ready − start, 10000000 calls per start)

ns/call is the p50 difference from the same runtime and workload with no profile, divided by the calls.

| workload | runtime | n | ready − start p50 | ns/call over no profile |
|---|---|---|---|---|
| getppid | crun | 100 | 1563.5 | - |
| getppid | crun +seccomp default | 100 | 1791.3 | 22.8 |
| getppid | runc | 100 | 1572.2 | - |
| getppid | runc +seccomp default | 100 | 1748.3 | 17.6 |
