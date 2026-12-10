package awake

import (
	"runtime"
	"syscall"
)

const (
	esSystemRequired  = 0x00000001
	esDisplayRequired = 0x00000002
	esContinuous      = 0x80000000
)

var setThreadExecutionState interface {
	Find() error
	Call(...uintptr) (uintptr, uintptr, error)
} = syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// takeHold asks Windows to keep the system awake, with display its display
// on too, from a thread of its own, whose state it is, and clears it on that
// thread at release.
func takeHold(display bool) (func(), error) {
	if err := setThreadExecutionState.Find(); err != nil {
		return nil, err
	}
	done, exited, set := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(exited)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if r, _, err := setThreadExecutionState.Call(executionState(display)); r == 0 {
			set <- err
			return
		}
		set <- nil
		<-done
		setThreadExecutionState.Call(esContinuous)
	}()
	if err := <-set; err != nil {
		<-exited
		return nil, err
	}
	return func() { close(done); <-exited }, nil
}

// executionState is what takeHold sets.
func executionState(display bool) uintptr {
	st := uintptr(esContinuous | esSystemRequired)
	if display {
		st |= esDisplayRequired
	}
	return st
}
