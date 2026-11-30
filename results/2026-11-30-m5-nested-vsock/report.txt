### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exec | warm | 1 | firecracker | exec | 20 | 0 | 0 | 0 | 0 | 1094 | 1304 | 1504 | 1504 | - |
| exec | warm | 1 | firecracker-vsock | exec | 20 | 0 | 0 | 0 | 0 | 1300 | 1505 | 1736 | 1736 | - |
| exec | warm | 1 | firecracker-vsock-noserial | exec | 24 | 0 | 0 | 0 | 0 | 1475 | 1923 | 3409 | 3409 | - |
| python | warm | 1 | firecracker | ready | 21 | 0 | 0 | 0 | 0 | 2142 | 2519 | 2689 | 2689 | - |
| python | warm | 1 | firecracker-vsock | ready | 20 | 0 | 0 | 0 | 0 | 2588 | 3627 | 3769 | 3769 | - |
| python | warm | 1 | firecracker-vsock-noserial | ready | 24 | 0 | 0 | 0 | 0 | 2629 | 3736 | 4887 | 4887 | - |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| exec | warm | 1 | firecracker | spawn 2.1 → configure 2.9 → start 8.3 → booted 1072 → exec 1094 | 5.0 |
| exec | warm | 1 | firecracker-vsock | spawn 2.4 → configure 3.6 → start 10.6 → booted 1234 → exec 1300 | 2.6 |
| exec | warm | 1 | firecracker-vsock-noserial | spawn 3.1 → configure 4.4 → start 15.8 → booted 1376 → exec 1475 | 5.8 |
| python | warm | 1 | firecracker | spawn 2.2 → configure 3.1 → start 11.9 → booted 1140 → ready 2142 | 6.0 |
| python | warm | 1 | firecracker-vsock | spawn 2.8 → configure 4.4 → start 11.5 → booted 1505 → ready 2588 | 6.4 |
| python | warm | 1 | firecracker-vsock-noserial | spawn 2.6 → configure 4.0 → start 11.7 → booted 1395 → ready 2629 | 6.2 |
