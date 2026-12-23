// Command sim is the simulator (G2): 200 orders and 100 moving riders against
// BASE_URL. It is not written yet, and fails so that it can't look like a pass.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "sim: NOT RUN: the simulator is not implemented yet")
	os.Exit(1)
}
