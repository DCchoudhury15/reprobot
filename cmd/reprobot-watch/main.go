// Command reprobot-watch runs a proof of concept and checks, from outside
// the process, that a sanitizer crash really came from the sanitizer.
//
// Usage: reprobot-watch -code N -out DIR -- CMD [ARG...]
//
// It must be PID 1 of the run container. It writes its verdict to
// DIR/watch.json once every other process is gone, then exits with the
// program's status. See package watch.
package main

import (
	"os"

	"github.com/DCchoudhury15/reprobot/internal/watch"
)

func main() {
	os.Exit(watch.Main(os.Args[1:]))
}
