// Run inside a disposable sample workload, never on the CiliKube server.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ciliverse/cilikube/pkg/volumetest"
)

func main() {
	dir := flag.String("dir", "/data", "mounted sample directory")
	seed := flag.Bool("seed", false, "create a unique sample, refusing to overwrite")
	hold := flag.Bool("hold", false, "keep the sample workload running after a successful check")
	flag.Parse()
	receipt, err := volumetest.Check(*dir, *seed)
	if receipt.Valid() {
		_ = json.NewEncoder(os.Stdout).Encode(receipt)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "volume check failed:", err)
		os.Exit(1)
	}
	if *hold {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
	}
}
