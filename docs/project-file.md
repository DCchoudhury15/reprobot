# Write the project file

The project file tells reprobot where your code is and how to build it. You write it once. reprobot can
write the first version for you.

## 1. Let reprobot write it

```sh
reprobot init --repo https://github.com/jqlang/jq.git \
  --configure "--with-oniguruma=no" --cflags "-std=gnu17" > project.yaml
```

Use the address of your own repository. `init` looks at the files in it, picks a way to build, builds it
once, and lists the programs that came out:

```text
fetching https://github.com/jqlang/jq.git
jq at 8e5fe4a2dcb7: autotools build
building the asan profile once to find its programs (up to 15 minutes)
found 1 programs: jq
```

`init` knows autotools, a `configure` script, CMake, Meson and a Makefile.

Try it first without `--configure` and `--cflags`. Many projects need one or two options of their own.
jq needed the two above.

## 2. Look at the file

This is the file for jq, with only the first of its two profiles:

```yaml title="project.yaml"
version: 1
id: jq
repo: "https://github.com/jqlang/jq.git"
image: "gcc:15"
profiles:
  asan:
    build: >-
      autoreconf -fi
      && ./configure --disable-shared --with-oniguruma=no
      CFLAGS="-std=gnu17 -fsanitize=address -g -O1 -fno-omit-frame-pointer"
      LDFLAGS="-fsanitize=address"
      && make -j2
    rebuild: "make -j2"
    outputs: [jq]
    env:
      ASAN_OPTIONS: "detect_leaks=0:symbolize=1"
limits:
  cpus: 2
  memory_mb: 2048
  build_timeout_seconds: 900
```

| Field | What it means |
|---|---|
| `id` | The short name of the project. Reports use it. |
| `repo` | Where to get the code: a git address, or a folder on your computer. |
| `image` | The Docker image to build and run in. It must have your compiler. |
| `profiles` | One or more ways to build. A report picks one by name. |
| `build` | The build command. It runs with `sh` in the root folder of your code. |
| `rebuild` | Optional. A shorter command for the next build. See [Make builds faster](faster-builds.md). |
| `outputs` | The programs that a report may run. |
| `env` | Settings for the build and for the runs. |
| `limits` | The most CPU, memory and build time. The CPU and memory limits are also used for each run. |

[project.yaml fields](reference/project-yaml.md) has every field with its default and its limit.

## 3. Check three things

1. **The programs in `outputs`.** Keep only the programs that people report bugs in. A report can run
   everything on this list. With CMake, `init` also finds one or two small programs that CMake makes
   for itself. Their path has `CMakeFiles` in it. Delete them from the list.
2. **The build command.** Turn on the parts of your project that you want to get reports about. Turn off
   the parts that need something from the network.
3. **The limits.** Give the build enough time and memory. Two CPUs and 2 GB are the defaults.

!!! warning "Do not list a program that can run machine code from its input"

    An example is a script language that can load a library file. Such a program could make a crash that
    looks real. [Why a report cannot fake a crash](fake-crashes.md#what-this-does-not-cover) explains why.

## 4. Test it with an old bug

The best test is a bug that you already fixed. Write a [repro.yaml](write-a-report.md) for it, and run it
with the fix:

```sh
reprobot run --project project.yaml --fix FIX_COMMIT repro.yaml
```

If you get `FIXED`, your project file works.

## When the build fails

`init` still writes the file, but `outputs` is empty. It also prints the end of the build log. These are
the usual reasons:

| Reason | What to do |
|---|---|
| A library is missing | Turn the part off, for example `--configure "--without-python"`, or use an image that has the library. |
| The code is too old for the compiler | Pick an older standard, for example `--cflags "-std=gnu17"`. |
| The build downloads something | Builds have no network. Put what you need into the image. |
| The project uses git submodules | reprobot downloads only the repository itself. Turn off the parts that need the submodules. |
| `cmake`, `meson` or `ninja` is missing | The image `gcc:15` does not have them. Make your own image, as shown below. |

These options were enough for four real projects:

| Project | Options |
|---|---|
| jq | `--configure "--with-oniguruma=no" --cflags "-std=gnu17"` |
| libxml2 | `--configure "--without-python"` |
| curl | `--configure "--without-ssl"` |
| PCRE2 | none |

## Use your own image

Your image needs the compiler and everything else that the build needs. For a CMake project:

```dockerfile title="Dockerfile"
FROM gcc:15
RUN apt-get update && apt-get install -y cmake
```

```sh
docker build -t my-build .
reprobot init --repo https://example.org/my-project.git --image my-build > project.yaml
```

The image does not have to be on Docker Hub. An image that is only on your computer works too.

## Write it by hand

For a small project with a Makefile, this is enough:

```yaml title="project.yaml"
version: 1
id: tinyparse
repo: https://example.org/tinyparse.git
image: gcc:15
profiles:
  asan:
    build: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"
    outputs: [tinyparse]
```

`-fsanitize=address` turns on the sanitizer. `-g` keeps the function names and line numbers, so the result
can show them. [Choose a sanitizer](sanitizers.md) explains the other flags.
