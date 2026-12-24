# Security policy

reprobot runs programs that strangers send, and keeps reports about bugs that
nobody else knows yet. Please report security problems in it privately.

## How to report

Report it privately on GitHub:
https://github.com/DCchoudhury15/reprobot/security/advisories/new

Please include:

- what you did, what you expected, and what happened
- the version (`reprobot version`), and how you run it (CLI or service)
- a small example. Use a bug that is already fixed and public, never an open
  bug in somebody else's project

You will get a reply within 5 days. Fixes for confirmed problems are released
as soon as they are ready, and you will be credited unless you ask not to be.

## What counts

For example:

- a build or a proof of concept that gets out of its sandbox: it reads or
  changes files of the host, reaches the network, or sees another report
- a report that gets the verdict `REPRODUCED_AS_CLAIMED` or
  `REPRODUCED_DIFFERENT` although the program did not crash
- a way to read a report or a result without the right token
- a signed result that `reprobot verify` accepts although reprobot did not
  make it
- a request or a report that stops the service

A wrong verdict that nobody can use for an attack, like a real crash that
reprobot missed, is a normal issue:
https://github.com/DCchoudhury15/reprobot/issues

## Known limits

These are not security problems in reprobot itself:

- The sandboxes are Docker containers, and they share the kernel with the
  host. A hole in the Linux kernel or in Docker can let code out. Give the
  worker a machine of its own, and install gVisor: reprobot uses it when it is
  there.
- The worker can use the Docker socket, so whoever controls the worker
  controls its machine.
- Project files are written by you, not by reporters. Their build commands
  run as they are, in the sandbox.

## Which versions get fixes

The newest release. A check looks for known problems in Go and in all packages
every week.
