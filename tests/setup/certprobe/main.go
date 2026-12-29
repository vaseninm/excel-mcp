// Diagnostic fixture generator only; not part of cmd/excel-live-mcp.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"excel-mcp/tests/setup/certfixtures"
)

func main() {
	output := flag.String("output-dir", "", "new absolute directory with an existing private-writable parent")
	flag.Parse()
	if flag.NArg() != 0 || *output == "" {
		fmt.Fprintln(os.Stderr, "usage: certprobe --output-dir <new-absolute-directory>")
		os.Exit(2)
	}
	bundle, err := certfixtures.New(time.Now())
	if err == nil {
		err = bundle.WriteNew(*output)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(bundle.Report); err != nil {
		fmt.Fprintln(os.Stderr, "write public diagnostic report failed")
		os.Exit(1)
	}
}
