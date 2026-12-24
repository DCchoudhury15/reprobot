# How each run is sealed off

A report brings input from a stranger. reprobot runs it in a Docker container that can reach nothing and that is
thrown away at the end.

## The limits

| | Build | Run |
|---|---|---|
| Network | none | none |
| System files | read-only | read-only |
| Can write to | the source folder and `/tmp` (512 MB) | `/tmp` (64 MB) and one folder for the crash report |
| User | the user that started reprobot | `nobody` |
| CPU and memory | `limits` in the project file (2 CPUs, 2 GB) | the same |
| Time | `build_timeout_seconds` (15 minutes) | `timeout_seconds` in the report (30 seconds, at most 300) |
| Processes | 256 | 256 |
| Special rights | none | none |

Every run gets a new container. Runs cannot see each other.

The numbers in brackets are the defaults. A reporter can change only the time of a run and how often it runs, up to
a fixed maximum.

## What can the reporter's files do?

They are put into the folder `poc/`, read-only. The programs are in `bin/`, also read-only. So a run cannot change
the build for the next run.

If the report needs a [server](network-bugs.md), that server runs in its own small container. The program can reach
that server and nothing else.

## Some images have writable folders

An image can say that one of its folders is a *volume*. Docker then makes this folder writable, with no size limit,
even when the rest is read-only. reprobot finds such folders and makes them read-only too.

## What it does not protect against

A Docker container is not a virtual machine. The program in it uses the same Linux kernel as your computer. A bug in
the kernel could let it out.

So for reports from strangers:

- **Use a machine only for this,** with nothing important on it.
- **Keep Linux and Docker up to date.**
- **Keep the signing key somewhere else.** See [Sign every result](operations.md#sign-every-result).

??? note "gVisor"

    [gVisor](https://gvisor.dev) puts another layer between the container and the kernel. If Docker on your machine
    has the gVisor runtime (`runsc`), reprobot uses it for builds and runs without asking.

    The watcher has not been tested with gVisor. If every check ends with an error about the crash check, this can be
    the reason.
