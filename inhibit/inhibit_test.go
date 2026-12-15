package inhibit

import (
	"errors"
	"testing"
)

type fakeBackend struct {
	acquireErr error
	acquired   int
	released   int
}

func (b *fakeBackend) acquire() error {
	if b.acquireErr != nil {
		return b.acquireErr
	}
	b.acquired++
	return nil
}

func (b *fakeBackend) release() { b.released++ }

func TestInhibitorNormalCallsDoNotLog(t *testing.T) {
	var logs []string
	oldLogf := Logf
	Logf = func(level, format string, args ...any) {
		logs = append(logs, level+":"+format)
	}
	t.Cleanup(func() { Logf = oldLogf })

	backend := &fakeBackend{}
	i := &Inhibitor{mode: ModeSleep, backend: backend, supported: true}

	supported, err := i.Acquire()
	if !supported || err != nil {
		t.Fatalf("Acquire() = (%v, %v), want (true, nil)", supported, err)
	}
	if supported, err := i.Acquire(); !supported || err != nil {
		t.Fatalf("second Acquire() = (%v, %v), want (true, nil)", supported, err)
	}
	i.Release()
	i.Release()

	if len(logs) != 0 {
		t.Fatalf("normal calls logged %v, want none", logs)
	}
	if backend.acquired != 1 || backend.released != 1 {
		t.Fatalf("backend calls = acquire %d / release %d, want 1 / 1", backend.acquired, backend.released)
	}
}

func TestInhibitorAcquireFailureReturnsErrorWithoutLogging(t *testing.T) {
	var logs []string
	oldLogf := Logf
	Logf = func(level, format string, args ...any) {
		logs = append(logs, level+":"+format)
	}
	t.Cleanup(func() { Logf = oldLogf })

	backend := &fakeBackend{acquireErr: errors.New("denied")}
	i := &Inhibitor{mode: ModeSleep, backend: backend, supported: true}

	supported, err := i.Acquire()
	if !supported || err == nil {
		t.Fatalf("Acquire() = (%v, %v), want (true, error)", supported, err)
	}
	if _, active, _ := i.Status(); active {
		t.Fatal("Status() active = true after failed Acquire")
	}
	if len(logs) != 0 {
		t.Fatalf("failed Acquire logged %v; caller owns error reporting", logs)
	}
}
