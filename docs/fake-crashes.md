# Why a report cannot fake a crash

The reporter controls the input. Many programs print bad input in their error messages. So a reporter could put
the text of a crash into the input file, and the program would print it.

That is why reprobot does not look at what the program prints. A crash counts only when all four of these are
true:

1. **The program is one that the maintainers build.** It is on the `outputs` list in the project file. A shell or
   another program from the image is refused.
2. **The sanitizer wrote a report into a secret folder.** The folder has a new random name in every run, and the
   program cannot list what is in the folder above it.
3. **The program ended with a secret exit code.** reprobot picks a new one for every run and tells it only to the
   sanitizer.
4. **The end came from the sanitizer itself.** A small program called the *watcher* looks at this from outside.

## What the watcher does

The first three checks have a gap. The sanitizer gets the folder name and the exit code through settings of the
program. So the program can read them too. For most programs this does not matter, because the input is only data.
But if the input is a script, the script could write a false report into the folder and end with the right code.

The watcher closes this gap. It runs outside the program and stops it at the moment it ends. Then it looks at which
code asked to end the program:

- If it was the code of the sanitizer, the crash is real.
- If it was anything else, like a normal `exit`, the crash does not count.

It also checks that the report was written by this program and not by a helper that it started. The program cannot
stop the watcher or change its answer.

## What people could try

| Trick | What happens |
|---|---|
| Put the text of a crash into the input file, so the program prints it | It does not count. Printed text is never read. |
| Run `sh -c "echo ..."` | It is refused before anything runs. |
| Write a false report from a script and exit with the secret code | The watcher sees that the exit did not come from the sanitizer. |
| Ask for other compiler flags | There is no field for this. The reporter only picks a profile by name. |
| Name a function that sounds real | The verdict does not depend on it. reprobot also says if the function is not in the code. |

The first and the third one are also tests in the [code of reprobot](../internal/runner/runner_e2e_test.go). They
fail if somebody breaks the protection.

## What this does not cover

A program that can run **machine code from its input** can still cheat. An example is a script language that can load
a library file. Such code can call the sanitizer directly, and then the crash report is a real one.

No check can see the difference. So do not put such a program into `outputs`.

??? note "The details"

    - The run starts the program under the watcher, which is process 1 in the container. It uses `ptrace` to stop
      the program at its exit.
    - It reads the processor registers and the memory map. The call must be `exit_group` with the secret code, and it
      must come from a sanitizer library or from a `__sanitizer` function inside the program.
    - Code in a place where the program can write, like `/tmp`, does not count.
    - After the program ends, the watcher stops every other process in the container. Only then does it write its
      answer.
    - If the watcher itself cannot work, there is no verdict. `reprobot run` ends with exit code 3.
    - The full description is in the [design document](DESIGN.md#fake-reports).
