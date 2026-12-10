// Command reprobot-replay runs scripted TCP replay servers inside a helper
// container. The runner starts this binary in a network-less container, then
// gives the program container --network=container:<helper> so it can reach
// the servers on loopback while external access stays blocked.
//
// Usage: reprobot-replay -spec spec.json -files /dir
//
// It prints "READY\n" to stdout once all listeners are up, then blocks until
// SIGTERM or SIGINT. See package replay.
package main

import (
	"os"

	"github.com/DCchoudhury15/reprobot/internal/replay"
)

func main() {
	os.Exit(replay.Main(os.Args[1:]))
}
