//go:build windows

package winsetup

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Start menu shortcut is made with Windows' own shell-link object
// (IShellLinkW), the same one Explorer uses for "Create shortcut".

var (
	ole32              = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")
	procCoCreateInst   = ole32.NewProc("CoCreateInstance")

	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// Method numbers in the objects' function tables.
const (
	mQueryInterface      = 0
	mRelease             = 2
	mGetPath             = 3  // IShellLinkW
	mSetDescription      = 7  // IShellLinkW
	mSetWorkingDirectory = 9  // IShellLinkW
	mSetIconLocation     = 17 // IShellLinkW
	mSetPath             = 20 // IShellLinkW
	mLoad                = 5  // IPersistFile
	mSave                = 6  // IPersistFile
)

type comObject struct{ vtbl *[32]uintptr }

// call runs a method. Pointers converted to uintptr in its arguments stay
// alive until it returns, as with syscall's own Call.
//
//go:uintptrescapes
func (o *comObject) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return fmt.Errorf("HRESULT 0x%08x", uint32(r))
	}
	return nil
}

func (o *comObject) release() { o.call(mRelease) }

func wstr(s string) unsafe.Pointer {
	p, _ := windows.UTF16PtrFromString(s)
	return unsafe.Pointer(p)
}

// withShellLink runs f with a new shell-link object and its IPersistFile.
func withShellLink(f func(link, file *comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const coinitApartmentThreaded = 0x2
	r, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	switch uint32(r) {
	case 0, 1: // S_OK, S_FALSE (already initialized on this thread)
		defer procCoUninitialize.Call()
	case 0x80010106: // RPC_E_CHANGED_MODE: usable as it is
	default:
		return fmt.Errorf("CoInitializeEx: HRESULT 0x%08x", uint32(r))
	}
	const clsctxInprocServer = 0x1
	var link *comObject
	r, _, _ = procCoCreateInst.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&link)))
	if int32(r) < 0 || link == nil {
		return fmt.Errorf("creating a shell link: HRESULT 0x%08x", uint32(r))
	}
	defer link.release()
	var file *comObject
	if err := link.call(mQueryInterface, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&file))); err != nil || file == nil {
		return errors.New("the shell link can't be saved")
	}
	defer file.release()
	return f(link, file)
}

// createShortcut writes a .lnk file at lnk that starts target in dir.
func createShortcut(lnk, target, dir, description string) error {
	return withShellLink(func(link, file *comObject) error {
		steps := []struct {
			what string
			err  error
		}{
			{"path", link.call(mSetPath, uintptr(wstr(target)))},
			{"folder", link.call(mSetWorkingDirectory, uintptr(wstr(dir)))},
			{"description", link.call(mSetDescription, uintptr(wstr(description)))},
			{"icon", link.call(mSetIconLocation, uintptr(wstr(target)), 0)},
			{"save", file.call(mSave, uintptr(wstr(lnk)), 1)},
		}
		for _, s := range steps {
			if s.err != nil {
				return fmt.Errorf("shortcut %s: %v", s.what, s.err)
			}
		}
		return nil
	})
}

// shortcutTarget reads which program a .lnk file starts.
func shortcutTarget(lnk string) (string, error) {
	var out string
	err := withShellLink(func(link, file *comObject) error {
		const stgmRead = 0
		if err := file.call(mLoad, uintptr(wstr(lnk)), stgmRead); err != nil {
			return fmt.Errorf("loading %s: %v", lnk, err)
		}
		buf := make([]uint16, windows.MAX_PATH)
		const slgpRawPath = 0x4
		if err := link.call(mGetPath, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, slgpRawPath); err != nil {
			return err
		}
		out = windows.UTF16ToString(buf)
		return nil
	})
	return out, err
}
