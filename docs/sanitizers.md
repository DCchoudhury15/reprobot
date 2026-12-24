# Choose a sanitizer

A sanitizer is a part of the compiler that adds checks to your program. When the program does something
wrong, the sanitizer stops it and writes a report. reprobot reads this report.

There are three. Start with AddressSanitizer. It finds the bugs that most security reports are about.

| Name | Finds | In a report |
|---|---|---|
| AddressSanitizer (ASan) | Reading or writing outside of a buffer, using memory after it was freed, freeing it twice, using a bad pointer | `address` |
| UndefinedBehaviorSanitizer (UBSan) | A number that gets too big for its type, division by zero, an array index that is too large | `undefined` |
| MemorySanitizer (MSan) | Using memory that was never filled in | `memory` |

ASan and UBSan work with gcc and clang. MSan needs clang.

Make one profile for each sanitizer that you want. A report picks the profile that shows its bug.

## The flags for each one

These are the build commands for a project with a simple Makefile. `reprobot init` writes the first two
for you.

=== "ASan"

    ```yaml
    asan:
      build: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"
      outputs: [tinyparse]
      env:
        ASAN_OPTIONS: detect_leaks=0:symbolize=1
    ```

    `detect_leaks=0` turns off the search for memory leaks. A leak is not a crash, and reprobot does not
    count it.

=== "UBSan"

    ```yaml
    ubsan:
      build: make CFLAGS="-fsanitize=undefined -fno-sanitize-recover=all -g -O1"
      outputs: [tinyparse]
    ```

    `-fno-sanitize-recover=all` is needed. Without it, UBSan prints a message and the program goes on, so
    there is no crash to count.

=== "MSan"

    ```yaml
    msan:
      build: make CC=clang CFLAGS="-fsanitize=memory -fsanitize-memory-track-origins -g -O1 -fno-omit-frame-pointer"
      outputs: [tinyparse]
    ```

    Use an image with clang. Every library that the program uses must also be built with MSan. If not, MSan
    reports bugs that are not there.

If your project links in a separate step, pass the same `-fsanitize=...` flag to the linker too, with
`LDFLAGS`.

## What the kinds are called

A report must name the kind of crash. These are the usual names:

| Sanitizer | Kinds |
|---|---|
| `address` | `heap-buffer-overflow`, `stack-buffer-overflow`, `global-buffer-overflow`, `heap-use-after-free`, `double-free`, `bad-free`, `SEGV` |
| `undefined` | `signed-integer-overflow`, `shift-out-of-bounds`, `null-pointer-dereference`, `index-out-of-bounds`, `misaligned-address`, `division-by-zero`, `undefined-behavior` |
| `memory` | `use-of-uninitialized-value` |

For `address` and `memory`, reprobot uses the name that the sanitizer prints. For `undefined` it uses only
the names in this table. `undefined-behavior` is for everything else that UBSan finds.

Upper and lower case do not matter. `Heap buffer overflow` and `heap_buffer_overflow` are read as
`heap-buffer-overflow`.

## Three rules for your build

- **Keep `-g`.** Without it there are no function names and lines, and reprobot cannot compare crashes well.
- **Use the shared sanitizer library.** This is what gcc does by default. With `-static-libasan`, functions
  of the sanitizer look like functions of your project.
- **If you set `UBSAN_OPTIONS` yourself, add `print_stacktrace=1`.** reprobot sets it for you only when you
  do not set `UBSAN_OPTIONS`.
