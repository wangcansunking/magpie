package awake

import (
	"testing"
	"testing/synctest"

	"golang.org/x/sys/windows"
)

// Stand in only for the native power API; HoldSystem still owns a real locked
// OS thread. Holding the clear call makes an early release return deterministic.
type testExecutionStateProc struct {
	call func(uintptr) (uintptr, uintptr, error)
}

func (*testExecutionStateProc) Find() error { return nil }
func (p *testExecutionStateProc) Call(args ...uintptr) (uintptr, uintptr, error) {
	return p.call(args[0])
}

func TestHoldSystemJoinsWindowsReleaseOnItsOwnThread(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := setThreadExecutionState
		defer func() { setThreadExecutionState = old }()
		clearing, proceed := make(chan struct{}), make(chan struct{})
		var thread uint32
		setThreadExecutionState = &testExecutionStateProc{call: func(flags uintptr) (uintptr, uintptr, error) {
			switch flags {
			case 0x80000001: // continuous system-only request; never the display
				thread = windows.GetCurrentThreadId()
			case 0x80000000: // clear on the thread that owns the request
				if got := windows.GetCurrentThreadId(); got != thread {
					t.Errorf("clear on thread %d, acquired on %d", got, thread)
				}
				close(clearing)
				<-proceed
			default:
				t.Errorf("unexpected power request flags: %#x", flags)
			}
			return 1, 0, nil
		}}
		release, err := HoldSystem()
		if err != nil {
			t.Fatal(err)
		}
		released := false
		go func() { release(); released = true }()
		defer func() {
			close(proceed)
			synctest.Wait()
			if !released {
				t.Error("release did not return after the OS request was cleared")
			}
		}()
		synctest.Wait()
		select {
		case <-clearing:
		default:
			t.Error("release did not clear the Windows power request")
		}
		if released {
			t.Error("release returned before Windows cleared the idle-sleep request")
		}
	})
}

// TestExecutionState asks for the display only when asked (#975).
func TestExecutionState(t *testing.T) {
	if got := executionState(false); got != esContinuous|esSystemRequired {
		t.Errorf("system: %#x", got)
	}
	if got := executionState(true); got != esContinuous|esSystemRequired|esDisplayRequired {
		t.Errorf("display: %#x", got)
	}
}
