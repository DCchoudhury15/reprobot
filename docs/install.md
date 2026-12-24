# Install

reprobot is one file. It has no other parts to install.

Do you only want to run the service? Then you can skip this page and [set it up with Docker](docker.md).

## What you need

| What | Why |
|---|---|
| Linux on amd64 (Intel or AMD) | The crash check reads the state of the processor, and it only knows this type. |
| Docker | Every build and every run happens in a container. |
| git | To download the code of the project. |

Your user must be allowed to use Docker. Test it with `docker ps`.

## Download the release

```sh
curl -fsSLO https://github.com/DCchoudhury15/reprobot/releases/latest/download/reprobot_linux_amd64.tar.gz
curl -fsSLO https://github.com/DCchoudhury15/reprobot/releases/latest/download/checksums.txt
sha256sum -c checksums.txt
tar -xzf reprobot_linux_amd64.tar.gz reprobot
sudo mv reprobot /usr/local/bin/
```

`sha256sum` must say `OK`. Then check that it runs:

```sh
reprobot version
```

## Or build it with Go

You need Go 1.26 or newer:

```sh
CGO_ENABLED=0 go install github.com/DCchoudhury15/reprobot/cmd/reprobot@latest
```

!!! warning "Do not leave out `CGO_ENABLED=0`"

    reprobot puts a copy of itself into every run container, where it watches the program. That only works
    in every image when the file needs no system libraries. Without `CGO_ENABLED=0`, `reprobot run` stops
    with an error.

## Where it keeps files

`reprobot run` and `reprobot init` keep downloaded code and builds in `~/.cache/reprobot`. If
`XDG_CACHE_HOME` is set, they use `$XDG_CACHE_HOME/reprobot`. Use `--cache DIR` to pick another folder.

You can delete this folder at any time when no check is running. The next check then downloads and builds
again. To remove only old builds, see [Clean up old builds](faster-builds.md#clean-up-old-builds).

## If you use MemorySanitizer

MemorySanitizer is one of the three [sanitizers](sanitizers.md). On newer Linux kernels it often fails to
start inside Docker. reprobot then tries again, up to 30 times. To avoid this, change one setting on the
computer that runs Docker:

```sh
sudo sysctl vm.mmap_rnd_bits=28
```

This makes memory addresses a little easier to guess for all programs on that computer. It is lost at the
next restart.
