//go:build windows

// Package winutil holds small Windows helpers shared by xChaos's packages.
// Everything here calls Windows directly (no PowerShell or cmd.exe), so
// xChaos doesn't look like a script launcher to antivirus software.
package winutil

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// System32 returns the Windows system folder.
func System32() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32")
}

// Hide stops cmd from opening a console window.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

// ErrNotTrusted means the file has no signature, or one Windows doesn't trust.
var ErrNotTrusted = errors.New("not signed, or Windows doesn't trust the signature")

var (
	crypt32          = windows.NewLazySystemDLL("crypt32.dll")
	cryptMsgGetParam = crypt32.NewProc("CryptMsgGetParam")
	cryptMsgClose    = crypt32.NewProc("CryptMsgClose")
)

// Signer checks a file's Authenticode signature the way Explorer does
// (WinVerifyTrust) and returns the signer's name, e.g. "Nmap Software LLC".
func Signer(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p}
	data := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
	}
	verr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	if verr != nil {
		return "", fmt.Errorf("%w (%v)", ErrNotTrusted, verr)
	}
	return signerName(p)
}

// cmsgSignerInfo is the start of CMSG_SIGNER_INFO (only these fields are read).
type cmsgSignerInfo struct {
	Version      uint32
	Issuer       windows.CertNameBlob
	SerialNumber windows.CryptIntegerBlob
}

// signerName reads the name on the certificate that signed the file.
func signerName(path *uint16) (string, error) {
	var enc, content, format uint32
	var store, msg windows.Handle
	err := windows.CryptQueryObject(windows.CERT_QUERY_OBJECT_FILE, unsafe.Pointer(path),
		windows.CERT_QUERY_CONTENT_FLAG_PKCS7_SIGNED_EMBED, windows.CERT_QUERY_FORMAT_FLAG_BINARY, 0,
		&enc, &content, &format, &store, &msg, nil)
	if err != nil {
		return "", fmt.Errorf("reading the signature: %v", err)
	}
	defer windows.CertCloseStore(store, 0)
	defer cryptMsgClose.Call(uintptr(msg))

	const cmsgSignerInfoParam = 6
	var size uint32
	if r, _, err := cryptMsgGetParam.Call(uintptr(msg), cmsgSignerInfoParam, 0, 0, uintptr(unsafe.Pointer(&size))); r == 0 {
		return "", fmt.Errorf("reading the signer: %v", err)
	}
	if size < uint32(unsafe.Sizeof(cmsgSignerInfo{})) {
		return "", errors.New("reading the signer: no signer information")
	}
	buf := make([]uint64, (size+7)/8) // 8-byte aligned for the struct
	if r, _, err := cryptMsgGetParam.Call(uintptr(msg), cmsgSignerInfoParam, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return "", fmt.Errorf("reading the signer: %v", err)
	}
	si := (*cmsgSignerInfo)(unsafe.Pointer(&buf[0]))
	find := windows.CertInfo{Issuer: si.Issuer, SerialNumber: si.SerialNumber}
	cert, err := windows.CertFindCertificateInStore(store, enc, 0, windows.CERT_FIND_SUBJECT_CERT, unsafe.Pointer(&find), nil)
	if err != nil {
		return "", fmt.Errorf("finding the signer's certificate: %v", err)
	}
	defer windows.CertFreeCertificateContext(cert)
	name := make([]uint16, 256)
	n := windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &name[0], uint32(len(name)))
	if n <= 1 {
		return "", errors.New("the signer's certificate has no name")
	}
	return windows.UTF16ToString(name[:n]), nil
}
