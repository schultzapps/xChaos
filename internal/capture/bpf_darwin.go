//go:build darwin

package capture

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"xchaos/internal/frame"
)

type bpfDev struct {
	fd      int
	buf     []byte
	pending []byte
	closed  atomic.Bool
	once    sync.Once
}

// LibVersion describes the capture backend.
func LibVersion() string { return "macOS BPF" }

// Open opens adapter id (e.g. "en7") in promiscuous mode. Frames to or from
// pcMAC (this computer) are filtered out in the kernel: xChaos never needs
// to see the PC's own traffic.
func Open(id string, pcMAC frame.MAC) (Device, error) {
	fd := -1
	var lastErr error
	for i := 0; i < 256; i++ {
		f, err := syscall.Open(fmt.Sprintf("/dev/bpf%d", i), syscall.O_RDWR, 0)
		if err == nil {
			fd = f
			break
		}
		if err == syscall.EBUSY {
			continue
		}
		if err == syscall.EACCES || err == syscall.EPERM {
			return nil, ErrPermission
		}
		lastErr = err
		if err == syscall.ENOENT {
			break
		}
	}
	if fd < 0 {
		return nil, fmt.Errorf("no free BPF device: %v", lastErr)
	}
	syscall.CloseOnExec(fd)
	fail := func(step string, err error) (Device, error) {
		syscall.Close(fd)
		return nil, fmt.Errorf("BPF %s on %s: %v", step, id, err)
	}
	if _, err := syscall.SetBpfBuflen(fd, 1<<16); err != nil {
		return fail("set buffer", err)
	}
	if err := syscall.SetBpfInterface(fd, id); err != nil {
		return fail("attach", err)
	}
	if dlt, err := syscall.BpfDatalink(fd); err != nil || dlt != 1 {
		return fail("check link type", fmt.Errorf("adapter is not Ethernet (DLT %d)", dlt))
	}
	if err := syscall.SetBpfImmediate(fd, 1); err != nil {
		return fail("immediate mode", err)
	}
	// We supply complete headers so injected frames keep the remote Xbox's
	// source MAC.
	if err := syscall.SetBpfHeadercmpl(fd, 1); err != nil {
		return fail("header complete", err)
	}
	// Don't capture frames we inject ourselves.
	zero := uint32(0)
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.BIOCSSEESENT), uintptr(unsafe.Pointer(&zero)))
	if err := syscall.SetBpfPromisc(fd, 1); err != nil {
		return fail("promiscuous mode", err)
	}
	tv := syscall.Timeval{Usec: 250000}
	if err := syscall.SetBpfTimeout(fd, &tv); err != nil {
		return fail("timeout", err)
	}
	if pcMAC.IsUnicastHost() {
		if err := syscall.SetBpf(fd, notHostFilter(pcMAC)); err != nil {
			return fail("filter", err)
		}
	}
	n, err := syscall.BpfBuflen(fd)
	if err != nil || n <= 0 {
		n = 1 << 16
	}
	return &bpfDev{fd: fd, buf: make([]byte, n)}, nil
}

// notHostFilter is the classic-BPF program for "not ether host <mac>".
func notHostFilter(m frame.MAC) []syscall.BpfInsn {
	a := int(binary.BigEndian.Uint32(m[0:4]))
	b := int(binary.BigEndian.Uint16(m[4:6]))
	ld := syscall.BPF_LD | syscall.BPF_ABS
	jeq := syscall.BPF_JMP | syscall.BPF_JEQ | syscall.BPF_K
	ret := syscall.BPF_RET | syscall.BPF_K
	return []syscall.BpfInsn{
		*syscall.BpfStmt(ld|syscall.BPF_W, 0),  // 0: dst[0:4]
		*syscall.BpfJump(jeq, a, 0, 2),         // 1
		*syscall.BpfStmt(ld|syscall.BPF_H, 4),  // 2: dst[4:6]
		*syscall.BpfJump(jeq, b, 5, 0),         // 3: -> drop
		*syscall.BpfStmt(ld|syscall.BPF_W, 6),  // 4: src[0:4]
		*syscall.BpfJump(jeq, a, 0, 2),         // 5
		*syscall.BpfStmt(ld|syscall.BPF_H, 10), // 6: src[4:6]
		*syscall.BpfJump(jeq, b, 1, 0),         // 7: -> drop
		*syscall.BpfStmt(ret, 262144),          // 8: accept
		*syscall.BpfStmt(ret, 0),               // 9: drop
	}
}

const bpfAlign = 4 // BPF_ALIGNMENT is sizeof(int32_t) on 64-bit macOS

func (d *bpfDev) ReadFrame() ([]byte, error) {
	for {
		if len(d.pending) > 0 {
			p := d.pending
			if len(p) < 18 {
				d.pending = nil
				continue
			}
			caplen := int(binary.LittleEndian.Uint32(p[8:]))
			hdrlen := int(binary.LittleEndian.Uint16(p[16:]))
			if hdrlen < 18 || hdrlen+caplen > len(p) {
				d.pending = nil
				continue
			}
			pkt := make([]byte, caplen)
			copy(pkt, p[hdrlen:hdrlen+caplen])
			adv := (hdrlen + caplen + bpfAlign - 1) &^ (bpfAlign - 1)
			if adv >= len(p) {
				d.pending = nil
			} else {
				d.pending = p[adv:]
			}
			return pkt, nil
		}
		if d.closed.Load() {
			return nil, ErrClosed
		}
		n, err := syscall.Read(d.fd, d.buf)
		if d.closed.Load() {
			return nil, ErrClosed
		}
		if err != nil {
			if err == syscall.EINTR || err == syscall.EAGAIN {
				continue
			}
			return nil, err
		}
		if n <= 0 {
			return nil, nil // timeout
		}
		d.pending = d.buf[:n]
	}
}

func (d *bpfDev) WriteFrame(b []byte) error {
	if d.closed.Load() {
		return ErrClosed
	}
	_, err := syscall.Write(d.fd, b)
	return err
}

func (d *bpfDev) Close() error {
	d.once.Do(func() {
		d.closed.Store(true)
		syscall.Close(d.fd)
	})
	return nil
}

// List returns network adapters with Wi-Fi and default-route detection.
func List() ([]Iface, error) {
	list := baseList()
	ports := hardwarePorts()
	def, gw := defaultRoute()
	for k := range list {
		i := &list[k]
		if p, ok := ports[i.ID]; ok {
			i.Desc = p
		}
		i.Gateway = i.ID == def
		if i.Gateway {
			i.GatewayIP = gw
		}
		switch {
		case i.Kind == "loopback":
		case hasHint(i.Desc, wifiHints):
			i.Kind = "wifi"
		case isVirtualDarwin(i.ID) || hasHint(i.Desc, virtualHints):
			i.Kind = "virtual"
		case i.Desc != "" || strings.HasPrefix(i.ID, "en"):
			i.Kind = "ethernet"
		default:
			i.Kind = "other"
		}
		i.Wired = i.Kind == "ethernet"
		if i.Desc == "" {
			i.Desc = i.ID
		} else {
			i.Name = i.Desc + " (" + i.ID + ")"
		}
	}
	sortIfaces(list)
	return list, nil
}

func isVirtualDarwin(name string) bool {
	for _, p := range []string{"lo", "utun", "awdl", "llw", "bridge", "gif", "stf", "anpi", "ap", "vmenet", "ipsec", "ppp", "feth", "vboxnet", "tap", "tun", "zt"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// hardwarePorts maps device -> hardware port name ("Wi-Fi",
// "USB 10/100/1000 LAN", "Thunderbolt Ethernet Slot 1", ...).
func hardwarePorts() map[string]string {
	out := map[string]string{}
	b, err := exec.Command("/usr/sbin/networksetup", "-listallhardwareports").Output()
	if err != nil {
		return out
	}
	var port string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "Hardware Port: ") {
			port = strings.TrimPrefix(l, "Hardware Port: ")
		} else if strings.HasPrefix(l, "Device: ") && port != "" {
			out[strings.TrimPrefix(l, "Device: ")] = port
			port = ""
		}
	}
	return out
}

// defaultRoute returns the interface and router IP of the default route.
func defaultRoute() (iface, gw string) {
	b, err := exec.Command("/sbin/route", "-n", "get", "default").Output()
	if err != nil {
		return "", ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "interface:") {
			iface = strings.TrimSpace(strings.TrimPrefix(l, "interface:"))
		}
		if strings.HasPrefix(l, "gateway:") {
			if ip := net.ParseIP(strings.TrimSpace(strings.TrimPrefix(l, "gateway:"))); ip != nil && ip.To4() != nil {
				gw = ip.String()
			}
		}
	}
	return iface, gw
}

// PermissionHelp explains how to grant capture access.
func PermissionHelp() string {
	return "macOS only lets administrators capture packets. Click \"Grant capture access\" " +
		"(asks for your Mac password; lasts until restart), or install Wireshark's " +
		"\"ChmodBPF\" package for a permanent fix."
}

// CanFixPermissions reports whether FixPermissions is available.
func CanFixPermissions() bool { return true }

// FixPermissions gives the admin group read/write access to the BPF
// devices until the next restart, via the standard macOS password prompt.
func FixPermissions() error {
	script := `do shell script "/usr/bin/chgrp admin /dev/bpf* && /bin/chmod g+rw /dev/bpf*" with administrator privileges ` +
		`with prompt "xChaos needs permission to capture Xbox System Link packets on your network adapter."`
	out, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
