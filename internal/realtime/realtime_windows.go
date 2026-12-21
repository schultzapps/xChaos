//go:build windows

package realtime

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procSetProcessInfo   = kernel32.NewProc("SetProcessInformation") // Windows 8+
	procSetPriorityClass = kernel32.NewProc("SetPriorityClass")
)

const (
	processPowerThrottling = 4 // PROCESS_INFORMATION_CLASS ProcessPowerThrottling
	throttleExecutionSpeed = 0x1
	throttleIgnoreTimerRes = 0x4
	aboveNormalPriority    = 0x00008000
)

type powerThrottlingState struct {
	Version, ControlMask, StateMask uint32
}

func keep() error {
	self := windows.CurrentProcess()
	var errs []error
	// Windows 11 runs windowless background processes in "efficiency mode"
	// (slower cores, coarser timers). Opt out: ControlMask says which
	// policies we decide, StateMask 0 turns them off.
	if procSetProcessInfo.Find() == nil {
		st := powerThrottlingState{Version: 1, ControlMask: throttleExecutionSpeed | throttleIgnoreTimerRes}
		r, _, err := procSetProcessInfo.Call(uintptr(self), processPowerThrottling, uintptr(unsafe.Pointer(&st)), unsafe.Sizeof(st))
		if r == 0 {
			// Windows 8 to 10 1607 don't know the timer flag: retry without it.
			st.ControlMask = throttleExecutionSpeed
			if r, _, _ = procSetProcessInfo.Call(uintptr(self), processPowerThrottling, uintptr(unsafe.Pointer(&st)), unsafe.Sizeof(st)); r == 0 {
				errs = append(errs, fmt.Errorf("power throttling: %v", err))
			}
		}
	}
	// Above normal, not high: ahead of background work, never ahead of the
	// games, browsers and drivers the user is running.
	if r, _, err := procSetPriorityClass.Call(uintptr(self), aboveNormalPriority); r == 0 {
		errs = append(errs, fmt.Errorf("priority: %v", err))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%v", errs)
	}
	return nil
}
