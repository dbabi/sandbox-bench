### Time to ready (ms from zero; p50 ratio vs runc)

Timed-out starts count as slower than every finished start; "> T" marks a percentile that fell on one.
Other failed starts are left out.
Stop failed counts finished starts whose teardown then failed. Overlapped counts finished starts that ran while a failed start of the same burst was torn down.

| workload | cache | parallel | runtime | ready at | n | timed out | failed | stop failed | overlapped | p50 | p95 | p99 | max | x runc |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| exec | warm | 1 | crun | exec | 100 | 0 | 0 | 0 | 0 | 12.3 | 23.5 | 39.5 | 58.8 | 0.27 |
| exec | warm | 1 | firecracker | exec | 10 | 0 | 0 | 0 | 0 | 1837 | 2602 | 2602 | 2602 | 41.07 |
| exec | warm | 1 | lima-vz | exec | 5 | 0 | 0 | 0 | 0 | 31658 | 35960 | 35960 | 35960 | 707.77 |
| exec | warm | 1 | runc | exec | 100 | 0 | 0 | 0 | 0 | 44.7 | 69.4 | 127 | 129 | 1.00 |
| exec | warm | 1 | runsc | exec | 100 | 0 | 0 | 0 | 0 | 46.5 | 194 | 296 | 303 | 1.04 |
| exec | warm | 1 | runsc-kvm | exec | 100 | 0 | 0 | 0 | 0 | 120 | 177 | 241 | 379 | 2.69 |
| exec | warm | 10 | crun | exec | 60 | 0 | 0 | 0 | 0 | 41.4 | 100 | 107 | 107 | 0.25 |
| exec | warm | 10 | runc | exec | 60 | 0 | 0 | 0 | 0 | 163 | 1086 | 1105 | 1105 | 1.00 |
| exec | warm | 10 | runsc | exec | 60 | 0 | 0 | 0 | 0 | 239 | 773 | 808 | 808 | 1.47 |
| exec | warm | 10 | runsc-kvm | exec | 60 | 0 | 0 | 0 | 0 | 3601 | 4176 | 4211 | 4211 | 22.15 |
| exec | cold | 1 | crun | exec | 30 | 0 | 0 | 0 | 0 | 38.8 | 96.6 | 147 | 147 | 0.50 |
| exec | cold | 1 | runc | exec | 30 | 0 | 0 | 0 | 0 | 78.2 | 159 | 172 | 172 | 1.00 |
| exec | cold | 1 | runsc | exec | 30 | 0 | 0 | 0 | 0 | 125 | 300 | 355 | 355 | 1.60 |
| exec | cold | 1 | runsc-kvm | exec | 30 | 0 | 0 | 0 | 0 | 205 | 457 | 782 | 782 | 2.63 |
| node | warm | 1 | crun | ready | 100 | 0 | 0 | 0 | 0 | 32.8 | 45.6 | 54.7 | 86.6 | 0.68 |
| node | warm | 1 | runc | ready | 100 | 0 | 0 | 0 | 0 | 48.4 | 62.0 | 66.6 | 68.4 | 1.00 |
| node | warm | 1 | runsc | ready | 100 | 0 | 0 | 0 | 0 | 135 | 348 | 598 | 631 | 2.79 |
| node | warm | 1 | runsc-kvm | ready | 100 | 0 | 0 | 0 | 0 | 1391 | 4245 | 7440 | 10440 | 28.74 |
| node | cold | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 141 | 352 | 411 | 411 | 0.74 |
| node | cold | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 191 | 605 | 940 | 940 | 1.00 |
| node | cold | 1 | runsc | ready | 30 | 0 | 0 | 0 | 0 | 367 | 709 | 1321 | 1321 | 1.92 |
| node | cold | 1 | runsc-kvm | ready | 30 | 0 | 0 | 0 | 0 | 1968 | 3236 | 3339 | 3339 | 10.29 |
| python | warm | 1 | crun | ready | 100 | 0 | 0 | 0 | 0 | 91.6 | 145 | 245 | 246 | 0.83 |
| python | warm | 1 | firecracker | ready | 10 | 0 | 0 | 0 | 0 | 3648 | 5786 | 5786 | 5786 | 33.16 |
| python | warm | 1 | firecracker-restore | ready | 100 | 0 | 0 | 0 | 0 | 150 | 460 | 632 | 1066 | 1.36 |
| python | warm | 1 | runc | ready | 100 | 0 | 0 | 0 | 0 | 110 | 212 | 267 | 277 | 1.00 |
| python | warm | 1 | runsc | ready | 100 | 0 | 0 | 0 | 0 | 226 | 588 | 1032 | 1153 | 2.05 |
| python | warm | 1 | runsc-kvm | ready | 100 | 0 | 0 | 0 | 0 | 975 | 1218 | 1308 | 1318 | 8.86 |
| python | warm | 10 | crun | ready | 60 | 0 | 0 | 0 | 0 | 329 | 435 | 456 | 456 | 0.97 |
| python | warm | 10 | firecracker-restore | ready | 60 | 0 | 0 | 0 | 0 | 11822 | 14631 | 14727 | 14727 | 34.81 |
| python | warm | 10 | runc | ready | 60 | 0 | 0 | 0 | 0 | 340 | 746 | 779 | 779 | 1.00 |
| python | warm | 10 | runsc | ready | 60 | 0 | 0 | 0 | 0 | 859 | 1307 | 1327 | 1327 | 2.53 |
| python | warm | 10 | runsc-kvm | ready | 60 | 59 | 0 | 0 | 0 | timeout | timeout | timeout | timeout | - |
| python | cold | 1 | crun | ready | 30 | 0 | 0 | 0 | 0 | 162 | 306 | 536 | 536 | 0.80 |
| python | cold | 1 | firecracker-restore | ready | 30 | 0 | 0 | 0 | 0 | 264 | 655 | 902 | 902 | 1.29 |
| python | cold | 1 | runc | ready | 30 | 0 | 0 | 0 | 0 | 204 | 298 | 340 | 340 | 1.00 |
| python | cold | 1 | runsc | ready | 30 | 0 | 0 | 0 | 0 | 452 | 833 | 1074 | 1074 | 2.22 |
| python | cold | 1 | runsc-kvm | ready | 30 | 0 | 0 | 0 | 0 | 1121 | 1634 | 1689 | 1689 | 5.50 |

### Phase breakdown (p50 ms from zero at the end of each phase, finished starts only)

Teardown has its own zero and leaves out failed stops. Its kill phase ends once the init process has exited.

| workload | cache | parallel | runtime | phases | teardown p50 |
|---|---|---|---|---|---|
| exec | warm | 1 | crun | create 5.4 → start 8.1 → exec 12.3 | 13.3 |
| exec | warm | 1 | firecracker | spawn 2.7 → configure 4.3 → start 20.6 → booted 1835 → exec 1837 | 5.9 |
| exec | warm | 1 | lima-vz | start 31154 → exec 31658 | 2840 |
| exec | warm | 1 | runc | create 20.5 → start 24.9 → exec 44.7 | 107 |
| exec | warm | 1 | runsc | create 9.7 → start 33.0 → exec 46.5 | 7.3 |
| exec | warm | 1 | runsc-kvm | create 10.1 → start 62.3 → exec 120 | 7.8 |
| exec | warm | 10 | crun | create 23.1 → start 31.0 → exec 41.4 | 16.6 |
| exec | warm | 10 | runc | create 92.3 → start 114 → exec 163 | 113 |
| exec | warm | 10 | runsc | create 62.0 → start 209 → exec 239 | 23.6 |
| exec | warm | 10 | runsc-kvm | create 55.5 → start 430 → exec 3601 | 27.8 |
| exec | cold | 1 | crun | create 26.0 → start 31.0 → exec 38.8 | 13.8 |
| exec | cold | 1 | runc | create 51.0 → start 57.0 → exec 78.2 | 107 |
| exec | cold | 1 | runsc | create 36.0 → start 110 → exec 125 | 8.0 |
| exec | cold | 1 | runsc-kvm | create 34.0 → start 141 → exec 205 | 8.0 |
| node | warm | 1 | crun | create 5.1 → start 7.8 → ready 32.8 | 13.4 |
| node | warm | 1 | runc | create 19.3 → start 23.9 → ready 48.4 | 107 |
| node | warm | 1 | runsc | create 9.9 → start 34.4 → ready 135 | 8.9 |
| node | warm | 1 | runsc-kvm | create 11.3 → start 73.6 → ready 1391 | 12.2 |
| node | cold | 1 | crun | create 20.9 → start 23.4 → ready 141 | 13.7 |
| node | cold | 1 | runc | create 54.9 → start 60.0 → ready 191 | 108 |
| node | cold | 1 | runsc | create 34.7 → start 111 → ready 367 | 10.7 |
| node | cold | 1 | runsc-kvm | create 37.9 → start 160 → ready 1968 | 13.0 |
| python | warm | 1 | crun | create 4.7 → start 7.0 → ready 91.6 | 13.1 |
| python | warm | 1 | firecracker | spawn 4.1 → configure 6.2 → start 35.7 → booted 1968 → ready 3648 | 8.8 |
| python | warm | 1 | firecracker-restore | spawn 2.6 → restore 5.4 → ready 150 | 5.5 |
| python | warm | 1 | runc | create 19.6 → start 24.9 → ready 110 | 107 |
| python | warm | 1 | runsc | create 9.8 → start 34.8 → ready 226 | 8.9 |
| python | warm | 1 | runsc-kvm | create 10.6 → start 71.0 → ready 975 | 9.8 |
| python | warm | 10 | crun | create 16.5 → start 24.8 → ready 329 | 18.8 |
| python | warm | 10 | firecracker-restore | spawn 6.5 → restore 26.3 → ready 11822 | 12.5 |
| python | warm | 10 | runc | create 75.2 → start 91.7 → ready 340 | 118 |
| python | warm | 10 | runsc | create 58.3 → start 193 → ready 859 | 32.3 |
| python | warm | 10 | runsc-kvm | create 31.5 → start 475 → ready 122445 | 13.4 |
| python | cold | 1 | crun | create 23.2 → start 26.3 → ready 162 | 13.8 |
| python | cold | 1 | firecracker-restore | spawn 7.2 → restore 15.7 → ready 264 | 2.7 |
| python | cold | 1 | runc | create 61.9 → start 67.2 → ready 204 | 108 |
| python | cold | 1 | runsc | create 42.3 → start 145 → ready 452 | 11.2 |
| python | cold | 1 | runsc-kvm | create 37.5 → start 160 → ready 1121 | 11.5 |

### Density (idle sandboxes; KiB = 1024 bytes, shown as MiB)

host = drop in MemAvailable per sandbox; free = drop in MemFree; page cache = growth of the file page cache, a part of free; est. fit uses max(host, mean PSS).
Each run drops the page cache before its first start, so free and page cache count the page cache that its sandboxes pull in.
They read "reclaimed" when the kernel reclaimed memory during the run, because reclaim turns page cache back into free memory.
A page cache of "-" marks an older run that did not drop it, so its free leaves out pages that were already cached.

| workload | runtime | sandboxes | stop reason | host MiB/sb | free MiB/sb | page cache MiB/sb | PSS MiB p50 | RSS MiB p50 | cgroup MiB p50 | est. fit |
|---|---|---|---|---|---|---|---|---|---|---|
| python | crun | 150 | reached max 150 | 11.2 | 11.2 | - | 10.7 | 16.5 | 10.9 | 389 |
| python | firecracker | 57 | start failed: waiting for "SB_OK": context deadline exceeded… | 48.1 | 48.7 | - | 47.6 | 49.9 | 48.1 | 90 |
| python | firecracker-restore | 60 | reached max 60 | 1.8 | 1.9 | - | 1.6 | 19.6 | 1.8 | 2366 |
| python | runc | 150 | reached max 150 | 11.3 | 11.4 | - | 10.7 | 16.5 | 11.0 | 386 |
| python | runsc | 150 | reached max 150 | 20.6 | 20.6 | - | 27.6 | 78.3 | 19.9 | 158 |
| python | runsc-kvm | 150 | reached max 150 | 21.0 | 21.1 | - | 19.1 | 57.5 | 20.4 | 207 |
