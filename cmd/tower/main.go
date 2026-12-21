package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// Set by GoReleaser through -ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

var errNotImplemented = errors.New("not implemented yet")

func main() {
	if err := newRootCmd().Execute(); err != nil {
		code := 1
		var ee *exitError
		if errors.As(err, &ee) {
			code = ee.code
		}
		if msg := err.Error(); msg != "" {
			fmt.Fprintln(os.Stderr, "tower:", msg)
		}
		os.Exit(code)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "tower",
		Short:         "Spawn, message and manage terminal AI agents in tmux",
		Version:       fmt.Sprintf("%s (commit %s, built %s)", version, commit, date),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("tower {{.Version}}\n")
	root.AddCommand(
		newSpawnCmd(), newSendCmd(), newReplyCmd(), newPsCmd(), newPeekCmd(),
		newWaitCmd(), newStopCmd(), newInboxCmd(), newSetupCmd(), newLogCmd(),
		newStatusCmd(), newCourierCmd(),
	)
	return root
}
