package replay

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/DCchoudhury15/reprobot/internal/spec"
)

// Main is the reprobot-replay command: reprobot-replay -spec spec.json
// -files DIR. It prints "READY" to stdout once all listeners are up, then
// serves until SIGTERM or SIGINT. It returns 1 when the servers could not
// start.
func Main(args []string) int {
	fs := flag.NewFlagSet("reprobot-replay", flag.ContinueOnError)
	specFile := fs.String("spec", "", "path to JSON file with []spec.Server")
	filesDir := fs.String("files", ".", "directory containing the send-step files")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	if *specFile == "" {
		fmt.Fprintln(os.Stderr, "reprobot-replay: -spec is required")
		return 1
	}

	b, err := os.ReadFile(*specFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reprobot-replay: %v\n", err)
		return 1
	}
	var servers []spec.Server
	if err := json.Unmarshal(b, &servers); err != nil {
		fmt.Fprintf(os.Stderr, "reprobot-replay: parse spec: %v\n", err)
		return 1
	}

	g, err := New(servers, *filesDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reprobot-replay: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := g.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "reprobot-replay: %v\n", err)
		return 1
	}

	fmt.Println("READY")

	<-ctx.Done()
	g.Stop()
	return 0
}
