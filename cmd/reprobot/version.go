package main

import (
	"runtime/debug"
	"strings"
)

// version is set when a release is built: -ldflags "-X main.version=0.1.0".
var version string

// versionOf returns set, or the version that "go install ...@v0.1.0" or a
// build in a git checkout recorded in the program, or "dev".
func versionOf(set string, info *debug.BuildInfo) string {
	if set != "" {
		return set
	}
	if info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}
