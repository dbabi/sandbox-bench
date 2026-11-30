# Security policy

sandbox-bench is a benchmark, not a sandbox. It starts sandboxes as root on the machine it runs on, so run it on a test VM or a spare machine.

## Reporting a vulnerability

Report security problems privately. Do not put any details in a public issue.

1. Open the repository's **Security** tab.
2. Choose **Report a vulnerability**, or go straight to `https://github.com/dbabi/sandbox-bench/security/advisories/new`.

In scope: the harness or scripts doing something unsafe on the host, such as a listener on a non-loopback address, a path that escapes its working directory, or a leaked process or mount. Bugs in runc, crun, gVisor or Firecracker themselves go to those projects.
