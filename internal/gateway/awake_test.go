package gateway

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/awake"
)

func TestAwakeStateKeepsIdleWANAvailable(t *testing.T) {
	// No recent request can mask a missing WAN hold with the agents' grace.
	last := time.Now().Add(-2 * awake.Grace)
	for _, c := range []struct {
		state string
		want  bool
	}{
		{"starting", true}, {"running", true}, {"reconnecting", true},
		{"stopping", false}, {"stopped", false}, {"failed", false},
		{"unknown", false}, {"", false},
	} {
		t.Run(c.state, func(t *testing.T) {
			b := Busy{Last: last}
			got := awakeState(b, c.state)
			if got.Busy != c.want {
				t.Errorf("idle WAN %q: keep awake = %v, want %v", c.state, got.Busy, c.want)
			}
			if !got.Last.Equal(last) {
				t.Errorf("WAN availability changed the agents' grace: last = %v, want %v", got.Last, last)
			}
			if b.Any() {
				t.Fatal("an idle WAN tunnel became an in-flight agent request")
			}
		})
	}
}

func TestAwakeStateKeepsAgentActivity(t *testing.T) {
	last := time.Now()
	for _, b := range []Busy{{Requests: 1}, {Tools: 1}, {Last: last}} {
		for _, state := range []string{"stopped", "stopping", "failed", "running", "reconnecting"} {
			got := awakeState(b, state)
			if (b.Any() && !got.Busy) || !got.Last.Equal(b.Last) {
				t.Errorf("WAN %q changed agent activity %+v to %+v", state, b, got)
			}
		}
	}
}
