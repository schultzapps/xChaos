//go:build windows

package capture

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"xchaos/internal/frame"
)

// Npcap's wpcap.dll is loaded at runtime from its absolute install path
// (never the current directory or PATH, which would allow DLL hijacking).
// No cgo is needed, so the same code builds for Windows 7 through 11.

var (
	wpMu   sync.Mutex
	wpDone bool
	wpErr  error
	wpLib  string
	wp     struct {
		findalldevs, freealldevs, create, setSnaplen, setPromisc, setTimeout,
		setImmediate, activate, nextEx, sendpacket, close, geterr, compile,
		setfilter, freecode, libVersion, datalink, setmintocopy uintptr
	}
)

const loadWithAlteredSearchPath = 0x00000008

func ptr(u uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&u)) }

func cstr(u uintptr) string {
	if u == 0 {
		return ""
	}
	b := (*[4096]byte)(ptr(u))
	n := 0
	for n < len(b) && b[n] != 0 {
		n++
	}
	return string(b[:n])
}

func cbytes(s string) []byte { return append([]byte(s), 0) }

func wpcapPaths() []string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	sys := root + `\System32`
	return []string{sys + `\Npcap\wpcap.dll`, sys + `\wpcap.dll`}
}

// loadWpcap loads Npcap once. If Npcap wasn't installed, it tries again on
// the next call, so installing Npcap works without restarting xChaos.
func loadWpcap() error {
	wpMu.Lock()
	defer wpMu.Unlock()
	if wpDone && !errors.Is(wpErr, ErrNoDriver) {
		return wpErr
	}
	wpDone, wpErr = true, nil
	func() {
		k32 := syscall.NewLazyDLL("kernel32.dll")
		loadEx := k32.NewProc("LoadLibraryExW")
		var h uintptr
		for _, p := range wpcapPaths() {
			if _, err := os.Stat(p); err != nil {
				continue
			}
			pp, _ := syscall.UTF16PtrFromString(p)
			r, _, _ := loadEx.Call(uintptr(unsafe.Pointer(pp)), 0, loadWithAlteredSearchPath)
			if r != 0 {
				h, wpLib = r, p
				break
			}
		}
		if h == 0 {
			wpErr = ErrNoDriver
			return
		}
		mod := syscall.Handle(h)
		get := func(name string, required bool) uintptr {
			a, err := syscall.GetProcAddress(mod, name)
			if err != nil && required && wpErr == nil {
				wpErr = fmt.Errorf("wpcap.dll is missing %s (Npcap too old?)", name)
			}
			return a
		}
		wp.findalldevs = get("pcap_findalldevs", true)
		wp.freealldevs = get("pcap_freealldevs", true)
		wp.create = get("pcap_create", true)
		wp.setSnaplen = get("pcap_set_snaplen", true)
		wp.setPromisc = get("pcap_set_promisc", true)
		wp.setTimeout = get("pcap_set_timeout", true)
		wp.setImmediate = get("pcap_set_immediate_mode", false)
		wp.setmintocopy = get("pcap_setmintocopy", false)
		wp.activate = get("pcap_activate", true)
		wp.nextEx = get("pcap_next_ex", true)
		wp.sendpacket = get("pcap_sendpacket", true)
		wp.close = get("pcap_close", true)
		wp.geterr = get("pcap_geterr", true)
		wp.compile = get("pcap_compile", true)
		wp.setfilter = get("pcap_setfilter", true)
		wp.freecode = get("pcap_freecode", true)
		wp.libVersion = get("pcap_lib_version", false)
		wp.datalink = get("pcap_datalink", true)
	}()
	return wpErr
}

func call(p uintptr, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(p, args...)
	return r
}

// LibVersion describes the capture backend.
func LibVersion() string {
	if loadWpcap() != nil {
		return "Npcap not installed"
	}
	if wp.libVersion == 0 {
		return "wpcap (" + wpLib + ")"
	}
	return cstr(call(wp.libVersion))
}

type pcapIf struct {
	Next        uintptr
	Name        uintptr
	Description uintptr
	Addresses   uintptr
	Flags       uint32
}

type bpfProgram struct {
	Len   uint32
	Insns uintptr
}

type pcapDev struct {
	h      uintptr
	rmu    sync.Mutex
	wmu    sync.Mutex
	closed atomic.Bool
	once   sync.Once
}

// Open opens a pcap device name (\Device\NPF_{GUID}) in promiscuous,
// immediate mode, filtering out the PC's own traffic.
func Open(id string, pcMAC frame.MAC) (Device, error) {
	if err := loadWpcap(); err != nil {
		return nil, err
	}
	errbuf := make([]byte, 512)
	name := cbytes(id)
	h := call(wp.create, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&errbuf[0])))
	if h == 0 {
		return nil, fmt.Errorf("pcap_create: %s", cstr(uintptr(unsafe.Pointer(&errbuf[0]))))
	}
	call(wp.setSnaplen, h, 65535)
	call(wp.setPromisc, h, 1)
	call(wp.setTimeout, h, 100)
	if wp.setImmediate != 0 {
		call(wp.setImmediate, h, 1)
	}
	if st := int32(call(wp.activate, h)); st < 0 {
		msg := cstr(call(wp.geterr, h))
		call(wp.close, h)
		if strings.Contains(strings.ToLower(msg), "access") || strings.Contains(strings.ToLower(msg), "denied") {
			return nil, ErrPermission
		}
		return nil, fmt.Errorf("pcap_activate: %s", msg)
	}
	// Hand over each packet at once, not once 16 KB have piled up. Immediate
	// mode already does this; older or WinPcap-compatible drivers that ignore
	// it would otherwise release game traffic in clumps.
	if wp.setmintocopy != 0 {
		call(wp.setmintocopy, h, 0)
	}
	// Same rule as on macOS: only real Ethernet framing (DLT_EN10MB).
	if dlt := int32(call(wp.datalink, h)); dlt != 1 {
		call(wp.close, h)
		return nil, fmt.Errorf("adapter is not Ethernet (DLT %d)", dlt)
	}
	if pcMAC.IsUnicastHost() {
		expr := cbytes("not ether host " + pcMAC.String())
		var prog bpfProgram
		if int32(call(wp.compile, h, uintptr(unsafe.Pointer(&prog)), uintptr(unsafe.Pointer(&expr[0])), 1, 0xffffffff)) == 0 {
			call(wp.setfilter, h, uintptr(unsafe.Pointer(&prog)))
			call(wp.freecode, uintptr(unsafe.Pointer(&prog)))
		}
	}
	return &pcapDev{h: h}, nil
}

func (d *pcapDev) ReadFrame() ([]byte, error) {
	d.rmu.Lock()
	defer d.rmu.Unlock()
	if d.closed.Load() {
		return nil, ErrClosed
	}
	var hdr, data uintptr
	r := int32(call(wp.nextEx, d.h, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data))))
	switch r {
	case 1:
		// struct pcap_pkthdr { struct timeval ts (2 x 32-bit long); uint32 caplen; uint32 len; }
		caplen := *(*uint32)(ptr(hdr + 8))
		if caplen == 0 || caplen > 65535 {
			return nil, nil
		}
		out := make([]byte, caplen)
		copy(out, (*[65535]byte)(ptr(data))[:caplen:caplen])
		return out, nil
	case 0:
		return nil, nil
	default:
		if d.closed.Load() {
			return nil, ErrClosed
		}
		return nil, errors.New(cstr(call(wp.geterr, d.h)))
	}
}

func (d *pcapDev) WriteFrame(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	d.wmu.Lock()
	defer d.wmu.Unlock()
	if d.closed.Load() {
		return ErrClosed
	}
	if int32(call(wp.sendpacket, d.h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))) != 0 {
		return errors.New(cstr(call(wp.geterr, d.h)))
	}
	return nil
}

func (d *pcapDev) Close() error {
	d.once.Do(func() {
		d.closed.Store(true)
		d.rmu.Lock() // wait for an in-flight read (<=100ms timeout)
		d.wmu.Lock()
		call(wp.close, d.h)
		d.wmu.Unlock()
		d.rmu.Unlock()
	})
	return nil
}

// List enumerates Npcap devices, annotated with Windows adapter details.
func List() ([]Iface, error) {
	if err := loadWpcap(); err != nil {
		return nil, err
	}
	var alldevs uintptr
	errbuf := make([]byte, 512)
	if int32(call(wp.findalldevs, uintptr(unsafe.Pointer(&alldevs)), uintptr(unsafe.Pointer(&errbuf[0])))) != 0 {
		return nil, fmt.Errorf("pcap_findalldevs: %s", cstr(uintptr(unsafe.Pointer(&errbuf[0]))))
	}
	defer call(wp.freealldevs, alldevs)
	adapters := adapterInfo()
	friendly := friendlyNames()
	var out []Iface
	for d := alldevs; d != 0; {
		pi := (*pcapIf)(ptr(d))
		name, desc := cstr(pi.Name), cstr(pi.Description)
		d = pi.Next
		i := Iface{ID: name, Name: desc, Desc: desc, Kind: "other"}
		if a, ok := matchAdapter(adapters, name); ok {
			i.MAC, i.IPs, i.Gateway, i.GatewayIP, i.Up = a.mac, a.ips, a.gateway, a.gatewayIP, len(a.ips) > 0
			if a.desc != "" {
				i.Desc = a.desc
			}
			if f, ok := friendly[a.index]; ok {
				i.Name = f + " — " + i.Desc
				if hasHint(f, wifiHints) {
					a.wifi = true
				}
			}
			switch {
			case a.wifi || hasHint(i.Desc, wifiHints):
				i.Kind = "wifi"
			case hasHint(i.Desc, virtualHints) || hasHint(i.Name, virtualHints):
				i.Kind = "virtual"
			case a.typ == 6:
				i.Kind = "ethernet"
			}
		} else if hasHint(desc, []string{"loopback"}) {
			i.Kind = "loopback"
		}
		i.Wired = i.Kind == "ethernet"
		out = append(out, i)
	}
	sortIfaces(out)
	return out, nil
}

type adapter struct {
	guid, desc, mac string
	ips             []string
	gateway         bool
	gatewayIP       string
	typ             uint32
	index           uint32
	wifi            bool
}

func adapterInfo() []adapter {
	size := uint32(16 * 1024)
	var buf []byte
	for tries := 0; tries < 3; tries++ {
		buf = make([]byte, size)
		err := syscall.GetAdaptersInfo((*syscall.IpAdapterInfo)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != syscall.ERROR_BUFFER_OVERFLOW {
			return nil
		}
	}
	var out []adapter
	for ai := (*syscall.IpAdapterInfo)(unsafe.Pointer(&buf[0])); ai != nil; ai = ai.Next {
		a := adapter{guid: cstrb(ai.AdapterName[:]), desc: cstrb(ai.Description[:]), typ: ai.Type, index: ai.Index}
		if ai.AddressLength == 6 {
			var m frame.MAC
			copy(m[:], ai.Address[:6])
			a.mac = m.String()
		}
		for ip := &ai.IpAddressList; ip != nil; ip = ip.Next {
			s := cstrb(ip.IpAddress.String[:])
			if s != "" && s != "0.0.0.0" {
				a.ips = append(a.ips, s)
			}
		}
		for gw := &ai.GatewayList; gw != nil; gw = gw.Next {
			if s := cstrb(gw.IpAddress.String[:]); s != "" && s != "0.0.0.0" {
				a.gateway = true
				if a.gatewayIP == "" {
					a.gatewayIP = s
				}
			}
		}
		a.wifi = ai.Type == 71 // IF_TYPE_IEEE80211
		out = append(out, a)
	}
	return out
}

func matchAdapter(list []adapter, pcapName string) (adapter, bool) {
	up := strings.ToUpper(pcapName)
	for _, a := range list {
		if a.guid != "" && strings.HasSuffix(up, strings.ToUpper(a.guid)) {
			return a, true
		}
	}
	return adapter{}, false
}

func cstrb(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// friendlyNames maps interface index -> Windows name ("Ethernet", "Wi-Fi").
func friendlyNames() map[uint32]string {
	out := map[uint32]string{}
	ifs, _ := net.Interfaces()
	for _, ni := range ifs {
		out[uint32(ni.Index)] = ni.Name
	}
	return out
}

// PermissionHelp explains how to grant capture access.
func PermissionHelp() string {
	return "Npcap is set to \"Restrict driver access to Administrators only\". Reinstall Npcap " +
		"with that box unchecked (recommended), or run xChaos as administrator."
}

// CanFixPermissions reports whether FixPermissions is available.
func CanFixPermissions() bool { return false }

// FixPermissions is not available on Windows.
func FixPermissions() error { return errors.New("not available on Windows") }
