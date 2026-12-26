// Command interp-records is interp for records of the version that its first
// argument names. The tests replay the records of an older version with it.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/tkakkie/chidoli/interp"
	"github.com/tkakkie/chidoli/interp/internal/cli"
)

func main() {
	os.Exit(run(os.Args[1:], interp.RunOptions{WriteLine: cli.WriteStdoutLine}, os.Stderr))
}

func run(args []string, opts interp.RunOptions, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintf(stderr, "usage error: missing record version\n")
		return 2
	}
	return cli.Run(args[1:], args[0], opts, stderr)
}
