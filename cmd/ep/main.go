// Command ep is the envpin CLI and, via `ep server`, the envpin server.
package main

import (
	"os"

	"github.com/kernelv5/envpin/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
