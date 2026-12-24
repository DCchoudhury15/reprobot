# project.yaml fields

The file that the maintainers write. [Write the project file](../project-file.md) shows how to do it step by step.

```yaml
version: 1
id: tinyparse
repo: https://example.org/tinyparse.git
image: gcc:15
profiles:
  asan:
    build: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"
    rebuild: make CFLAGS="-fsanitize=address -g -O1 -fno-omit-frame-pointer"
    outputs: [tinyparse]
    env:
      ASAN_OPTIONS: detect_leaks=0:symbolize=1
limits:
  cpus: 2
  memory_mb: 2048
  build_timeout_seconds: 900
```

A field that is not in the tables below is an error.

## The main fields

| Field | What it means | Rules |
|---|---|---|
| `version` | The version of this format | Always `1` |
| `id` | The short name of the project | Required. Lower-case letters, digits, `.`, `_` and `-`, up to 64 characters. |
| `repo` | A git address or a folder on this computer | Required |
| `image` | The Docker image for builds and runs | Required. Docker downloads it if it is not there. |
| `profiles` | The ways to build the project | At least one |

## profiles

Each profile has a name, like `asan`. The rules for the name are the same as for `id`.

| Field | What it means | Rules |
|---|---|---|
| `build` | The command that builds the project from an empty start | Required. Runs with `sh -c` in the root folder of the code, without network. |
| `rebuild` | A shorter command that starts from [an earlier build](../faster-builds.md#add-a-rebuild-command) | Optional |
| `outputs` | The programs that a report may run, as paths in the source folder | At least one. Two programs cannot have the same file name. |
| `env` | Environment variables for the build and the runs | Optional |

An output is copied to `bin/` under its file name. So `src/curl` becomes `bin/curl`.

reprobot adds its own settings to `ASAN_OPTIONS`, `UBSAN_OPTIONS` and `MSAN_OPTIONS`: where the report goes and which
exit code to use. You cannot change these two. If you do not set `UBSAN_OPTIONS`, reprobot adds
`print_stacktrace=1`.

## limits

| Field | What it means | Default | Most |
|---|---|---|---|
| `cpus` | CPUs for one build or one run | 2 | 16 |
| `memory_mb` | Memory in MB for one build or one run | 2048 | 16384 |
| `build_timeout_seconds` | How long a build may take | 900 | 3600 |

The time limit of a run is in the [repro.yaml](repro-yaml.md#run).
