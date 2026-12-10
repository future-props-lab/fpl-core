// fpl-inspect-embedded-source only verifies an explicit published source. It
// never opens a target workspace, starts a worker or changes either service.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/future-props-lab/fpl-core/packages/go/embedded"
)

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("fpl-inspect-embedded-source", flag.ContinueOnError)
	core := fs.String("core-root", "", "明确的已发布 Core 来源根")
	application := fs.String("application-root", "", "明确的原应用来源根")
	id := fs.String("application-id", "", "固定应用身份")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *core == "" || *application == "" || *id == "" {
		return fmt.Errorf("需要 --core-root、--application-root 与 --application-id")
	}
	source, err := embedded.CapturePublishedSource(ctx, embedded.PublishedSourceConfig{CoreRoot: *core, ApplicationRoot: *application, ApplicationID: *id})
	if err != nil {
		return err
	}
	defer source.Close()
	if err = source.Check(ctx); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(source.Summary())
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
