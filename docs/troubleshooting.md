# Common problems

Look for the message that you see.

## reprobot does not start a check

### failed to connect to the docker API

Docker is not running, or your user may not use it. Test it with `docker ps`. On most systems, this gives your user the
right to use Docker. Log out and in again after it:

```sh
sudo usermod -aG docker $USER
```

Everybody who may use Docker has full control over the computer. Do this only for people you trust.

### this reprobot is not a static binary

reprobot was built with Go but without `CGO_ENABLED=0`. Install it again:

```sh
CGO_ENABLED=0 go install github.com/DCchoudhury15/reprobot/cmd/reprobot@latest
```

### unexpected arguments after repro.yaml

Options must come before the file. Write `reprobot run --project project.yaml --json repro.yaml`.

## The build does not work

### BUILD_FAILED

Read the end of the build log in the result. [When the build fails](project-file.md#when-the-build-fails) lists the usual
reasons.

### BUILD_FAILED, but the log looks fine

Read the end of the `reason`. Since version 0.2.0 it names a program from `outputs` that was not there after the build:

```text
profile "asan" did not build at 9ec86b0: output tinyparse2 was not built
```

Check the spelling and the path. The path starts at the root folder of the code, like `src/curl`.

The reason also says when the build took too long (`timed out`) or needed too much memory (`out of memory`). Then
raise `build_timeout_seconds` or `memory_mb` in the [project file](reference/project-yaml.md).

### The build works for me, but not in reprobot

A build in reprobot has no network and starts from an empty folder. It also has a limit on memory and time. Look for
something that downloads files, or for a library that is on your computer but not in the image.

## The verdict is not what I expected

### NOT_REPRODUCED, but it crashes for me

Check these things in this order:

1. **The commit.** Is it the version that you used?
2. **The command.** Are all options the same?
3. **The files.** Is every file that the program needs in `files`? Do the paths start with `poc/`?
4. **The profile.** Only MemorySanitizer sees the use of memory that was never filled in. Only UBSan sees a number that
   gets too big.
5. **The build options.** The maintainers may have turned off the part with the bug.

Then run it with `--json` and look at `stderr_tail` in `runs`. It shows what the program printed. Often it says that a
file was not found.

### There is a crash report in stderr, but it does not count

This is on purpose, because [printed text can be faked](fake-crashes.md). Look at `note` in `runs`. It says why a
report was not counted.

If this happens with UBSan, add `-fno-sanitize-recover=all` to the build. Without it, the program goes on after the
message and ends normally.

### REPRODUCED_DIFFERENT, but it is the same bug

Read `claim findings`. Mostly the function in the report is not one of the first 5 in the crash. Correct it, or leave
`frame` out.

### FLAKY with MemorySanitizer

First make sure that every library in the program is also built with MemorySanitizer.

### the sanitizer could not start the program

This happens with MemorySanitizer on newer kernels. [Change one setting](install.md#if-you-use-memorysanitizer) on the
computer that runs Docker.

## The service

### 401: a valid API token is required

The token is missing or wrong. If you just made it, restart `serve`. It reads the tokens file only when it starts.

### 404: report not found

The id is wrong, or your token may not read this report. A reporter can read only their own reports. See
[Tokens and who sees what](tokens.md).

### A report stays in `queued`

No worker is running, or the worker uses another database. Look at the output of `reprobot worker`. It prints
`worker started` and then a line for each report.

### The verdict is INVALID_INPUT with "no such file or directory"

The worker does not see the files that the server saved. Both must see the data folder at the same path.

### is not a loopback address

You started `serve` for other computers without `--tokens`. [Make a tokens file](tokens.md) first.

## Something else

Open an issue at <https://github.com/DCchoudhury15/reprobot/issues>. Do not put a security bug that is not fixed yet into
it, because everybody can read it.
