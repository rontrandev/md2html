package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rontrandev/md2html/cmd"
	"github.com/rontrandev/md2html/internal/desktop"
)

func main() {
	if filepath.Base(os.Args[0]) == desktop.AppExecutableName {
		var files []string
		for _, arg := range os.Args[1:] {
			if strings.HasPrefix(arg, "-psn_") {
				continue
			}
			files = append(files, arg)
		}
		if err := desktop.Run(files, cmd.CurrentVersion()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(cmd.Execute(os.Args[1:], os.Stdout, os.Stderr))
}
