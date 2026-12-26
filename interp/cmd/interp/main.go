package main

import (
	"io"
	"os"

	"github.com/tkakkie/chidoli/interp"
	"github.com/tkakkie/chidoli/interp/internal/cli"
)

func main() {
	os.Exit(run(os.Args[1:], interp.RunOptions{WriteLine: cli.WriteStdoutLine}, os.Stderr))
}

func run(args []string, opts interp.RunOptions, stderr io.Writer) int {
	return cli.Run(args, interp.DefaultRecordVersion, opts, stderr)
}
