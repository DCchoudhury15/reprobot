//go:build !linux

package watch

import (
	"fmt"
	"os"
)

// Main is the reprobot-watch command. It runs only on Linux, as PID 1 of
// the run container.
func Main(args []string) int {
	fmt.Fprintln(os.Stderr, "reprobot-watch: runs only on Linux")
	return 125
}
