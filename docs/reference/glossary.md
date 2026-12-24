# Word list

Short explanations of the words on these pages.

**AddressSanitizer (ASan)**
:   A [sanitizer](../sanitizers.md) that finds wrong use of memory, like writing outside of a buffer.

**Bisect**
:   To search for the commit that added a bug by testing the one in the middle again and again. See
    [Which commit added the bug?](../bisect.md)

**Buffer overflow**
:   The program reads or writes outside of the memory that it asked for. On the heap it is a `heap-buffer-overflow`, on
    the stack a `stack-buffer-overflow`.

**Claim**
:   What the report says will happen: the kind of crash, and maybe the function.

**Commit**
:   One saved version of the code in git.

**Container**
:   A closed space in which a program runs. It sees only the files that it is given.

**Crash line**
:   The line of code where the program crashed. reprobot uses it to [tell two bugs apart](../duplicates.md).

**CVE**
:   A public number for a known security bug, like CVE-2023-50246.

**Double free**
:   The program gives the same memory back twice.

**Frame**
:   One function in the list of functions that were running when the program crashed.

**Image**
:   The files that a container starts with, for example a Linux system with a compiler.

**Maintainer**
:   A person who takes care of a project. In reprobot, a maintainer writes the project file.

**MemorySanitizer (MSan)**
:   A [sanitizer](../sanitizers.md) that finds the use of memory that was never filled in.

**Profile**
:   One way to build a project, for example with AddressSanitizer.

**Proof of concept**
:   The command and the input files that show a bug.

**Reproduce**
:   To make the bug happen again.

**Reproducer hash**
:   A code made from `repro.yaml` and all its files. The same files always give the same code.

**Run**
:   One start of the program in a new container. A check has 5 runs by default.

**Sanitizer**
:   A part of the compiler that adds checks to a program and stops it when something goes wrong.

**SEGV**
:   The program used an address that it may not use, and the system stopped it.

**Signature**
:   There are two meanings. The *signature of a crash* is a short code that is the same
    [for the same bug](../duplicates.md). A *signed result* has a signature that [proves who made it](../signed-results.md).

**UndefinedBehaviorSanitizer (UBSan)**
:   A [sanitizer](../sanitizers.md) that finds things that the C and C++ languages do not allow, like a number that gets too
    big for its type.

**Use after free**
:   The program uses memory that it already gave back.

**Verdict**
:   The answer of reprobot to a report. See [What each verdict means](../verdicts.md).

**Watcher**
:   The small program that checks from outside if a [crash is real](../fake-crashes.md).

**Worker**
:   The part of the service that builds and runs. See [Set up the service](../service/index.md).
