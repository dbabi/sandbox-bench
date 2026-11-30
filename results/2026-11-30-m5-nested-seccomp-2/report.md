### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exec | warm | 1 | crun | exec | 30 | 0 | 0 | 0 | 0 | 12.3 | 21.8 | 23.8 | 23.8 | 0.26 |
| exec | warm | 1 | crun +seccomp default | exec | 30 | 0 | 0 | 0 | 0 | 12.7 | 21.6 | 50.7 | 50.7 | 0.27 |
| exec | warm | 1 | runc | exec | 30 | 0 | 0 | 0 | 0 | 47.0 | 139 | 219 | 219 | 1.00 |
| exec | warm | 1 | runc +seccomp default | exec | 30 | 0 | 0 | 0 | 0 | 55.8 | 129 | 142 | 142 | 1.19 |
| python | warm | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 97.9 | 126 | 130 | 130 | 0.98 |
| python | warm | 1 | crun +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 103 | 148 | 197 | 197 | 1.04 |
| python | warm | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 99.4 | 123 | 143 | 143 | 1.00 |
| python | warm | 1 | runc +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 103 | 228 | 248 | 248 | 1.04 |
| syscalls | warm | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 298 | 405 | 441 | 441 | 0.99 |
| syscalls | warm | 1 | crun +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 309 | 577 | 740 | 740 | 1.02 |
| syscalls | warm | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 302 | 374 | 506 | 506 | 1.00 |
| syscalls | warm | 1 | runc +seccomp default | ready | 30 | 0 | 0 | 0 | 0 | 325 | 443 | 473 | 473 | 1.08 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| exec | warm | 1 | crun | create 4.9 → start 7.7 → exec 12.3 | kill 2.7 → delete 5.2 |
| exec | warm | 1 | crun +seccomp default | create 5.2 → start 7.7 → exec 12.7 | kill 2.6 → delete 5.3 |
| exec | warm | 1 | runc | create 21.9 → start 26.6 → exec 47.0 | kill 4.5 → delete 9.3 |
| exec | warm | 1 | runc +seccomp default | create 26.4 → start 30.9 → exec 55.8 | kill 4.2 → delete 8.4 |
| python | warm | 1 | crun | create 4.6 → start 7.0 → ready 97.9 | kill 2.9 → delete 5.2 |
| python | warm | 1 | crun +seccomp default | create 5.3 → start 8.1 → ready 103 | kill 3.5 → delete 6.3 |
| python | warm | 1 | runc | create 17.4 → start 20.8 → ready 99.4 | kill 4.3 → delete 7.8 |
| python | warm | 1 | runc +seccomp default | create 23.5 → start 27.5 → ready 103 | kill 4.2 → delete 8.3 |
| syscalls | warm | 1 | crun | create 5.1 → start 7.8 → ready 298 | kill 3.2 → delete 5.8 |
| syscalls | warm | 1 | crun +seccomp default | create 4.5 → start 6.8 → ready 309 | kill 2.8 → delete 5.4 |
| syscalls | warm | 1 | runc | create 18.4 → start 23.0 → ready 302 | kill 4.9 → delete 9.2 |
| syscalls | warm | 1 | runc +seccomp default | create 25.3 → start 29.9 → ready 325 | kill 4.0 → delete 7.4 |
