package core

import (
	"errors"
	"golang.org/x/sys/windows"
	"strconv"
	"testing"
)

func assertExitFixtureProcessEnded(t *testing.T, pid string) {
	t.Helper()
	n, e := strconv.ParseUint(pid, 10, 32)
	if e != nil {
		t.Fatal(e)
	}
	h, e := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(n))
	if errors.Is(e, windows.ERROR_INVALID_PARAMETER) {
		return
	}
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(h)
	state, e := windows.WaitForSingleObject(h, 0)
	if e != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatal("synthetic child still alive", pid, state, e)
	}
}
