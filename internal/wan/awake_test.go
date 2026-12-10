package wan

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The only stand-in is the OS sleep inhibitor. Start/Stop run the real manager,
// credential lease, loopback listener and private protocol with the fake SDK.
func TestWANStartHoldsIdleSleepUntilStop(t *testing.T) {
	m, _ := fakeManager(t, "ok", http.NotFoundHandler())
	var held, takes atomic.Int32
	m.holdAwake = func() (func(), error) {
		takes.Add(1)
		held.Add(1)
		return func() { held.Add(-1) }, nil
	}
	for i := 0; i < 10; i++ {
		m.Status()
	}
	if held.Load() != 0 || takes.Load() != 0 {
		t.Fatal("an idle owner or Status read requested idle-sleep prevention")
	}
	for run := int32(1); run <= 2; run++ {
		var starts sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < cap(errs); i++ {
			starts.Add(1)
			go func() {
				defer starts.Done()
				errs <- m.Start(context.Background())
			}()
		}
		starts.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if held.Load() != 1 || takes.Load() != run {
			t.Fatalf("WAN is running with no requests: holds = %d, acquisitions = %d; want 1, %d", held.Load(), takes.Load(), run)
		}
		m.Stop()
		if held.Load() != 0 {
			t.Fatalf("Stop returned with %d idle-sleep holds still active", held.Load())
		}
	}
}

func TestWANSleepHoldSpansStartingAndJoinsOnCancel(t *testing.T) {
	m, _ := fakeManager(t, "ok", http.NotFoundHandler())
	entered, releasing, allowRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(allowRelease) }) }
	var held atomic.Bool
	m.holdAwake = func() (func(), error) {
		held.Store(true)
		return func() {
			// Releasing an OS inhibitor must not hold the manager status lock.
			m.Status()
			close(releasing)
			<-allowRelease
			held.Store(false)
		}, nil
	}
	m.account = func(ctx context.Context, _ string) (Account, error) {
		close(entered)
		<-ctx.Done()
		return Account{}, ctx.Err()
	}
	started, stopped := make(chan struct{}), make(chan struct{})
	stopping := false
	t.Cleanup(func() {
		unblock()
		m.Stop()
		waitDone(t, started)
		if stopping {
			waitDone(t, stopped)
		}
	})
	go func() {
		defer close(started)
		if err := m.Start(context.Background()); err == nil {
			t.Error("canceled Start succeeded")
		}
	}()
	waitDone(t, entered)
	if !held.Load() || m.Status().State != "starting" {
		t.Fatal("WAN startup did not hold idle sleep off")
	}
	stopping = true
	go func() { defer close(stopped); m.Stop() }()
	waitDone(t, releasing)
	select {
	case <-stopped:
		t.Fatal("Stop returned before releasing the sleep inhibitor")
	default:
	}
	unblock()
	waitDone(t, stopped)
	waitDone(t, started)
	if held.Load() {
		t.Fatal("canceled startup retained the sleep inhibitor")
	}
}

func waitAwakeWANState(t *testing.T, m *Manager, want string) {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for m.Status().State != want {
		select {
		case <-deadline.C:
			t.Fatalf("WAN state = %s, want %s", m.Status().State, want)
		case <-tick.C:
		}
	}
}

func TestWANTerminationReleasesIdleSleep(t *testing.T) {
	for _, c := range []struct {
		name, mode string
		finish     func(*testing.T, *Manager)
	}{
		{"logout", "ok", func(t *testing.T, m *Manager) {
			if err := m.Logout(); err != nil {
				t.Fatal(err)
			}
		}},
		{"owner exit", "ok", func(_ *testing.T, m *Manager) { m.cancel(); m.Close() }},
		{"process shutdown", "ok", func(_ *testing.T, m *Manager) { m.runtime.stop() }},
		{"startup failure", "failure", func(t *testing.T, m *Manager) { waitAwakeWANState(t, m, "failed") }},
		{"helper exit", "exit", func(t *testing.T, m *Manager) { waitAwakeWANState(t, m, "failed") }},
		{"credential expiry", "ok", func(t *testing.T, m *Manager) {
			m.auth.mu.Lock()
			m.auth.credential.ExpiresAt = time.Now().Add(-time.Hour)
			m.auth.signalLocked()
			m.auth.mu.Unlock()
			waitAwakeWANState(t, m, "failed")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := fakeManager(t, c.mode, http.NotFoundHandler())
			var held, takes atomic.Int32
			m.holdAwake = func() (func(), error) {
				takes.Add(1)
				held.Add(1)
				return func() { held.Add(-1) }, nil
			}
			if err := m.Start(context.Background()); err != nil && c.mode == "ok" {
				t.Fatal(err)
			}
			c.finish(t, m)
			if held.Load() != 0 || takes.Load() != 1 {
				t.Fatalf("%s: holds = %d, acquisitions = %d; want 0, 1", c.name, held.Load(), takes.Load())
			}
		})
	}
}

func TestWANSleepHoldRemainsDuringRelayRecovery(t *testing.T) {
	m, _ := fakeManager(t, "reconnecting", http.NotFoundHandler())
	var held, takes atomic.Int32
	m.holdAwake = func() (func(), error) {
		takes.Add(1)
		held.Add(1)
		return func() { held.Add(-1) }, nil
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitAwakeWANState(t, m, "reconnecting")
	// Start during an existing recovery must share the same hosting generation.
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if held.Load() != 1 || takes.Load() != 1 {
		t.Fatalf("relay recovery: holds = %d, acquisitions = %d; want 1, 1", held.Load(), takes.Load())
	}
	m.Stop()
	if held.Load() != 0 {
		t.Fatal("Stop during relay recovery retained the sleep inhibitor")
	}
}

func TestWANSleepInhibitorRefusalDoesNotBlockHosting(t *testing.T) {
	m, _ := fakeManager(t, "ok", http.NotFoundHandler())
	var calls atomic.Int32
	m.holdAwake = func() (func(), error) {
		calls.Add(1)
		return nil, errors.New("fixture OS refused idle-sleep prevention")
	}
	for run := int32(1); run <= 2; run++ {
		if err := m.Start(context.Background()); err != nil {
			t.Fatal("an OS sleep-inhibitor refusal prevented WAN:", err)
		}
		if m.Status().State != "running" || calls.Load() != run {
			t.Fatal("WAN did not try its best-effort sleep inhibitor once per explicit Start")
		}
		m.Stop()
	}
}
