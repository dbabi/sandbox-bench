### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| getppid | warm | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 1607 | 2009 | 2017 | 2017 | 1.06 |
| getppid | warm | 1 | crun +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 1834 | 2353 | 2366 | 2366 | 1.21 |
| getppid | warm | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 1520 | 2678 | 4004 | 4004 | 1.00 |
| getppid | warm | 1 | runc +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 1955 | 4342 | 4571 | 4571 | 1.29 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| getppid | warm | 1 | crun | create 7.2 → start 10.3 → ready 1607 | kill 4.1 → delete 8.2 |
| getppid | warm | 1 | crun +seccomp default | create 7.7 → start 10.8 → ready 1834 | kill 4.0 → delete 7.8 |
| getppid | warm | 1 | runc | create 25.5 → start 30.6 → ready 1520 | kill 5.4 → delete 10.6 |
| getppid | warm | 1 | runc +seccomp default | create 43.1 → start 49.4 → ready 1955 | kill 8.2 → delete 15.1 |

### Syscall loops (p50 ms of ready − start, 10000000 calls per start)

ns/call is the p50 difference from the same runtime and workload with no profile, divided by the calls.

| workload | runtime | n | ready − start p50 | ns/call over no profile |
|---|---|---|---|---|
| getppid | crun | 30 | 1593.0 | - |
| getppid | crun +seccomp default | 30 | 1823.1 | 23.0 |
| getppid | runc | 30 | 1483.5 | - |
| getppid | runc +seccomp default | 30 | 1905.1 | 42.2 |
