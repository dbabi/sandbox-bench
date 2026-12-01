### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| getppid | warm | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 1530 | 2127 | 2460 | 2460 | 0.99 |
| getppid | warm | 1 | crun +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 1815 | 2106 | 3567 | 3567 | 1.18 |
| getppid | warm | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 1544 | 1939 | 2315 | 2315 | 1.00 |
| getppid | warm | 1 | runc +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 1725 | 2343 | 2601 | 2601 | 1.12 |
| personality | warm | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 1439 | 1673 | 1691 | 1691 | 0.99 |
| personality | warm | 1 | crun +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 2149 | 2512 | 2746 | 2746 | 1.49 |
| personality | warm | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 1446 | 1634 | 1655 | 1655 | 1.00 |
| personality | warm | 1 | runc +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 1897 | 2030 | 2079 | 2079 | 1.31 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| getppid | warm | 1 | crun | create 6.6 → start 9.9 → ready 1530 | kill 3.8 → delete 6.3 |
| getppid | warm | 1 | crun +seccomp default | create 6.8 → start 9.9 → ready 1815 | kill 3.7 → delete 7.5 |
| getppid | warm | 1 | runc | create 19.0 → start 23.3 → ready 1544 | kill 4.5 → delete 8.9 |
| getppid | warm | 1 | runc +seccomp default | create 28.8 → start 34.4 → ready 1725 | kill 4.9 → delete 9.2 |
| personality | warm | 1 | crun | create 5.3 → start 7.6 → ready 1439 | kill 2.8 → delete 5.3 |
| personality | warm | 1 | crun +seccomp default | create 5.9 → start 8.9 → ready 2149 | kill 3.1 → delete 6.3 |
| personality | warm | 1 | runc | create 18.8 → start 23.5 → ready 1446 | kill 4.5 → delete 8.3 |
| personality | warm | 1 | runc +seccomp default | create 34.6 → start 40.1 → ready 1897 | kill 5.6 → delete 10.8 |

### Syscall loops (p50 ms of ready − start, 10000000 calls per start)

ns/call is the p50 difference from the same runtime and workload with no profile, divided by the calls.

| workload | runtime | n | ready − start p50 | ns/call over no profile |
|---|---|---|---|---|
| getppid | crun | 30 | 1518.2 | - |
| getppid | crun +seccomp default | 30 | 1800.1 | 28.2 |
| getppid | runc | 30 | 1507.4 | - |
| getppid | runc +seccomp default | 30 | 1682.4 | 17.5 |
| personality | crun | 30 | 1430.0 | - |
| personality | crun +seccomp default | 30 | 2141.4 | 71.1 |
| personality | runc | 30 | 1418.5 | - |
| personality | runc +seccomp default | 30 | 1871.6 | 45.3 |
