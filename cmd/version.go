package cmd

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// Version is set at build time via -ldflags "-X github.com/rontrandev/md2html/cmd.Version=...".
var Version = "dev"

var readBuildInfo = debug.ReadBuildInfo

// CurrentVersion returns the resolved md2html version string.
func CurrentVersion() string {
	return resolveVersion()
}

func resolveVersion() string {
	if Version != "" && Version != "dev" {
		return Version
	}
	if info, ok := readBuildInfo(); ok && info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version of md2html",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "md2html version %s\n", resolveVersion())
		},
	}
}
