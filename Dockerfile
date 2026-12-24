# syntax=docker/dockerfile:1

# reprobot as an image: the program, and git to fetch the projects.
# deploy/compose.yaml runs the whole service with it.
#
#   docker build -t reprobot .
#   docker run --rm reprobot version
#
# For linux/amd64 only: the crash check reads the registers of amd64.

FROM golang:1.26-alpine AS build
WORKDIR /src
# Use at least the Go version that go.mod names, also with an older image.
ENV GOTOOLCHAIN=auto
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=0.0.0-dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION}" -o /out/reprobot ./cmd/reprobot

FROM alpine:3.25
ARG VERSION=0.0.0-dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="reprobot" \
      org.opencontainers.image.description="Checks security reports by running them: builds the exact commit with sanitizers and runs the proof of concept in a locked-down sandbox." \
      org.opencontainers.image.source="https://github.com/DCchoudhury15/reprobot" \
      org.opencontainers.image.url="https://reprobot-two.vercel.app" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
RUN apk add --no-cache ca-certificates git
COPY --from=build /out/reprobot /usr/local/bin/reprobot
COPY LICENSE /usr/share/doc/reprobot/LICENSE
# Not root, because a project is built in its sandbox as the user that runs
# the worker. git looks for its settings in HOME.
ENV HOME=/tmp
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["reprobot"]
