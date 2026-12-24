//go:build contract

package contract

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"
	"time"
)

// simulator runs cmd/sim with the numbers of G2: 200 orders and 100 moving riders.
// It exits with 0 only when every order was delivered, once, by a rider who had
// room for it. Fast riders who answer every offer keep it under a minute; riders
// who don't answer are the subject of M4_dispatch.
func simulator(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	// A place of its own, for the same reason as in newCity.
	near := fmt.Sprintf("%.4f,%.4f", rand.Float64()*120-60, rand.Float64()*358-179) //nolint:gosec // any place will do
	cmd := exec.CommandContext(ctx, "go", "run", "../../cmd/sim",                   //nolint:gosec // fixed but for a random place
		"--base-url="+baseURL, "--near="+near, "--orders=200", "--riders=100", "--duration=30s",
		"--speed=300", "--ignore-rate=0", "--late-rate=0", "--wait=3m")
	cmd.Env = append(os.Environ(), "WEBHOOK_SECRET="+webhookSecret)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Errorf("the simulator failed: %v", err)
	}
}
