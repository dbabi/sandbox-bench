### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exec | warm | 1 | crun | exec | 20 | 0 | 0 | 0 | 0 | 4.5 | 4.7 | 4.8 | 4.8 | 0.14 |
| exec | warm | 1 | runc | exec | 20 | 0 | 0 | 0 | 0 | 30.9 | 39.7 | 45.6 | 45.6 | 1.00 |
| exec | warm | 1 | runsc | exec | 20 | 0 | 0 | 0 | 0 | 21.8 | 28.8 | 28.8 | 28.8 | 0.71 |
| exec | warm | 10 | runc | exec | 20 | 0 | 0 | 0 | 0 | 70.8 | 89.3 | 92.3 | 92.3 | 1.00 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| exec | warm | 1 | crun | create 2.0 → start 3.0 → exec 4.5 | kill 1.0 → delete 2.0 |
| exec | warm | 1 | runc | create 13.4 → start 15.8 → exec 30.9 | kill 2.2 → delete 4.2 |
| exec | warm | 1 | runsc | create 4.6 → start 16.7 → exec 21.8 | kill 2.8 → delete 4.6 |
| exec | warm | 10 | runc | create 38.5 → start 50.2 → exec 70.8 | kill 4.5 → delete 7.4 |
