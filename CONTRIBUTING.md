# Contributing

Thanks for helping. Small pull requests about one thing are the easiest to
review.

## Set up

You need Linux on amd64, Go 1.26, Docker and git.

```sh
git clone https://github.com/DCchoudhury15/reprobot
cd reprobot
docker pull gcc:15
docker pull postgres:18-alpine
go test ./...
```

Without Docker or these images, the tests that need them are skipped.

## Before you open a pull request

```sh
gofmt -l .                              # must print nothing
go vet ./...
go test ./...                           # unit, sandbox and database tests
go test -tags e2e ./internal/runner/ ./cmd/reprobot/   # real sanitizer builds
deploy/test.sh                          # the service in Docker, with a real CVE
```

CI runs the same commands.

## Guidelines

- A bug fix comes with a test that fails without the fix. If the bug is about
  what a container does, use a real container in the test.
- A verdict has to be right. When reprobot cannot tell, it must say so.
- The text of a report never decides a verdict. Only what happens when the
  code runs does.
- Nothing that a reporter sends runs outside a sandbox.
- In tests, examples and issues, use only bugs that are fixed and public.
- Write docs in plain, simple English.

## Security updates

The [security workflow](.github/workflows/security.yml) runs `govulncheck`
every Monday. When it fails, it names the problem and the version that fixes
it:

- **Go itself:** set the `toolchain` line in `go.mod` to the newest patch
  version of Go.
- **A package:** run `go get <package>@<version>` and `go mod tidy`.

Then run the tests, and [release](RELEASING.md) a patch version.

## Security problems in reprobot

Please do not open a public issue. See [SECURITY.md](SECURITY.md).
