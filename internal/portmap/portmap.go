// Package portmap asks the home router to forward the host's UDP port, the
// same way consoles and games do, so most hosts never touch router
// settings. Two protocols are tried: NAT-PMP (Apple and many others) and
// UPnP IGD (most home routers).
//
// Safety:
//   - Only ever talks to devices on the local network: NAT-PMP goes only to
//     the default gateway, and UPnP device URLs must be private addresses.
//   - Maps exactly one UDP port to this PC, with a lease that is renewed
//     while hosting and deleted when hosting stops.
//   - Never follows HTTP redirects; responses are size-limited.
package portmap

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Lease is how long each mapping lasts before it must be renewed.
const Lease = time.Hour

// Mapping is an open port forward on the router.
type Mapping struct {
	Method   string // "NAT-PMP" or "UPnP"
	External string // the router's internet-side IP, as it reports it
	ExtPort  int    // external port (normally equal to the internal one)
	IntPort  int
	Lease    time.Duration // 0 = permanent (router refused timed leases)

	mu      sync.Mutex
	gw      net.IP
	localIP net.IP
	ctrl    string // UPnP control URL
	svc     string // UPnP service type
}

// Errors.
var (
	ErrNoRouter = errors.New("couldn't find a router that supports automatic port forwarding (UPnP or NAT-PMP); it may be turned off in the router's settings")
)

// natpmpPort is variable for tests.
var natpmpPort = 5351

// Open asks the router at gw to forward UDP port from the internet to
// localIP:port. It tries NAT-PMP, then UPnP.
func Open(ctx context.Context, gw, localIP string, port int) (*Mapping, error) {
	g, l := net.ParseIP(gw).To4(), net.ParseIP(localIP).To4()
	if g == nil || l == nil {
		return nil, fmt.Errorf("no router address known for this network")
	}
	if !isLocal(g) || !isLocal(l) {
		return nil, fmt.Errorf("router %s is not on a private network", gw)
	}
	m := &Mapping{IntPort: port, gw: g, localIP: l}
	errPMP := m.natpmpMap(port, Lease)
	if errPMP == nil {
		m.Method = "NAT-PMP"
		m.External, _ = natpmpExternal(g)
		return m, nil
	}
	errUPnP := m.upnpMap(ctx, port)
	if errUPnP == nil {
		m.Method = "UPnP"
		return m, nil
	}
	// Report the more informative failure: a router that answered and
	// refused beats "nobody answered".
	for _, e := range []error{errUPnP, errPMP} {
		if !errors.Is(e, errNoAnswer) {
			return nil, e
		}
	}
	return nil, ErrNoRouter
}

// Renew extends the lease. Call every Lease/2.
func (m *Mapping) Renew(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.Method {
	case "NAT-PMP":
		return m.natpmpMap(m.IntPort, Lease)
	case "UPnP":
		if m.Lease == 0 {
			return nil // permanent
		}
		return m.upnpAdd(ctx, m.Lease)
	}
	return nil
}

// Close removes the mapping from the router.
func (m *Mapping) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.Method {
	case "NAT-PMP":
		return m.natpmpMap(m.IntPort, 0)
	case "UPnP":
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := soap(ctx, m.ctrl, m.svc, "DeletePortMapping", [][2]string{
			{"NewRemoteHost", ""}, {"NewExternalPort", strconv.Itoa(m.ExtPort)}, {"NewProtocol", "UDP"}})
		return err
	}
	return nil
}

var errNoAnswer = errors.New("no answer")

// ---------------- NAT-PMP (RFC 6886) ----------------

func natpmpCall(gw net.IP, req []byte, wantOp byte, minLen int) ([]byte, error) {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: gw, Port: natpmpPort})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	buf := make([]byte, 64)
	wait := 250 * time.Millisecond
	for try := 0; try < 3; try++ {
		if _, err := c.Write(req); err != nil {
			return nil, errNoAnswer
		}
		c.SetReadDeadline(time.Now().Add(wait))
		n, err := c.Read(buf)
		wait *= 2
		if err != nil {
			continue
		}
		if n < minLen || buf[0] != 0 || buf[1] != wantOp {
			continue
		}
		if code := binary.BigEndian.Uint16(buf[2:4]); code != 0 {
			return nil, fmt.Errorf("router refused the port forward (NAT-PMP error %d%s)", code, natpmpReason(code))
		}
		return buf[:n], nil
	}
	return nil, errNoAnswer
}

func natpmpReason(code uint16) string {
	switch code {
	case 2:
		return ": turned off in router settings"
	case 3:
		return ": router isn't connected to the internet"
	case 4:
		return ": out of resources"
	}
	return ""
}

func natpmpExternal(gw net.IP) (string, error) {
	r, err := natpmpCall(gw, []byte{0, 0}, 128, 12)
	if err != nil {
		return "", err
	}
	return net.IP(r[8:12]).String(), nil
}

func (m *Mapping) natpmpMap(port int, lease time.Duration) error {
	req := make([]byte, 12)
	req[1] = 1 // map UDP
	binary.BigEndian.PutUint16(req[4:], uint16(port))
	if lease > 0 {
		binary.BigEndian.PutUint16(req[6:], uint16(port))
	}
	binary.BigEndian.PutUint32(req[8:], uint32(lease/time.Second))
	r, err := natpmpCall(m.gw, req, 129, 16)
	if err != nil {
		return err
	}
	if lease > 0 {
		m.ExtPort = int(binary.BigEndian.Uint16(r[10:12]))
		m.Lease = time.Duration(binary.BigEndian.Uint32(r[12:16])) * time.Second
	}
	return nil
}

// ---------------- UPnP IGD ----------------

var searchTargets = []string{
	"urn:schemas-upnp-org:device:InternetGatewayDevice:1",
	"urn:schemas-upnp-org:device:InternetGatewayDevice:2",
	"urn:schemas-upnp-org:service:WANIPConnection:1",
	"urn:schemas-upnp-org:service:WANPPPConnection:1",
}

// discover sends SSDP searches from localIP and returns device description
// URLs on private addresses, the gateway's first.
func discover(ctx context.Context, localIP, gw net.IP) []string {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP})
	if err != nil {
		return nil
	}
	defer c.Close()
	dst := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	for _, st := range searchTargets {
		msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + st + "\r\n\r\n"
		c.WriteToUDP([]byte(msg), dst)
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.SetReadDeadline(deadline)
	seen := map[string]bool{}
	var first, rest []string
	buf := make([]byte, 2048)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			break
		}
		loc := headerValue(string(buf[:n]), "location")
		u, err := url.Parse(loc)
		if err != nil || u.Scheme != "http" || seen[loc] {
			continue
		}
		ip := net.ParseIP(u.Hostname()).To4()
		if ip == nil || !isLocal(ip) || !ip.Equal(from.IP.To4()) {
			continue // description must live on the device that answered
		}
		seen[loc] = true
		if ip.Equal(gw) {
			first = append(first, loc)
		} else {
			rest = append(rest, loc)
		}
	}
	return append(first, rest...)
}

func headerValue(resp, name string) string {
	for _, l := range strings.Split(resp, "\r\n") {
		if i := strings.IndexByte(l, ':'); i > 0 && strings.EqualFold(strings.TrimSpace(l[:i]), name) {
			return strings.TrimSpace(l[i+1:])
		}
	}
	return ""
}

var httpc = &http.Client{
	Timeout:       4 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type xmlDevice struct {
	Services []struct {
		Type       string `xml:"serviceType"`
		ControlURL string `xml:"controlURL"`
	} `xml:"serviceList>service"`
	Devices []xmlDevice `xml:"deviceList>device"`
}

// findWANService fetches a device description and returns the control URL
// and type of its WAN IP/PPP connection service.
func findWANService(ctx context.Context, loc string) (ctrl, svc string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", loc, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("device description: HTTP %d", resp.StatusCode)
	}
	var d struct {
		URLBase string    `xml:"URLBase"`
		Device  xmlDevice `xml:"device"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&d); err != nil {
		return "", "", fmt.Errorf("device description: %v", err)
	}
	base, _ := url.Parse(loc)
	if d.URLBase != "" {
		if b, err := url.Parse(d.URLBase); err == nil && b.Host == base.Host {
			base = b
		}
	}
	var walk func(xmlDevice) (string, string)
	walk = func(dev xmlDevice) (string, string) {
		for _, s := range dev.Services {
			if strings.Contains(s.Type, ":WANIPConnection:") || strings.Contains(s.Type, ":WANPPPConnection:") {
				return s.ControlURL, s.Type
			}
		}
		for _, c := range dev.Devices {
			if a, b := walk(c); a != "" {
				return a, b
			}
		}
		return "", ""
	}
	rel, svc := walk(d.Device)
	if rel == "" {
		return "", "", errors.New("device is not an internet gateway")
	}
	u, err := base.Parse(rel)
	if err != nil || u.Host != base.Host || u.Scheme != "http" {
		return "", "", errors.New("gateway gave an unusable control address")
	}
	return u.String(), svc, nil
}

func (m *Mapping) upnpMap(ctx context.Context, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	locs := discover(ctx, m.localIP, m.gw)
	if len(locs) == 0 {
		return errNoAnswer
	}
	var lastErr error = errNoAnswer
	for _, loc := range locs {
		ctrl, svc, err := findWANService(ctx, loc)
		if err != nil {
			lastErr = err
			continue
		}
		m.ctrl, m.svc, m.ExtPort = ctrl, svc, port
		err = m.upnpAdd(ctx, Lease)
		var ue *upnpError
		if errors.As(err, &ue) && ue.Code == 725 { // OnlyPermanentLeasesSupported
			err = m.upnpAdd(ctx, 0)
		}
		if err != nil {
			lastErr = err
			continue
		}
		if r, err := soap(ctx, ctrl, svc, "GetExternalIPAddress", nil); err == nil {
			m.External = r["NewExternalIPAddress"]
		}
		return nil
	}
	return lastErr
}

func (m *Mapping) upnpAdd(ctx context.Context, lease time.Duration) error {
	_, err := soap(ctx, m.ctrl, m.svc, "AddPortMapping", [][2]string{
		{"NewRemoteHost", ""},
		{"NewExternalPort", strconv.Itoa(m.ExtPort)},
		{"NewProtocol", "UDP"},
		{"NewInternalPort", strconv.Itoa(m.IntPort)},
		{"NewInternalClient", m.localIP.String()},
		{"NewEnabled", "1"},
		{"NewPortMappingDescription", "xChaos"},
		{"NewLeaseDuration", strconv.Itoa(int(lease / time.Second))},
	})
	if err == nil {
		m.Lease = lease
	}
	return err
}

type upnpError struct {
	Code int
	Desc string
}

func (e *upnpError) Error() string {
	msg := fmt.Sprintf("router refused the port forward (UPnP error %d %s)", e.Code, e.Desc)
	switch e.Code {
	case 718:
		msg += ": another device already uses this port. Pick a different host port in Settings"
	case 606, 401:
		msg += ": UPnP changes are turned off in the router's settings"
	}
	return msg
}

func soap(ctx context.Context, ctrl, svc, action string, args [][2]string) (map[string]string, error) {
	var body bytes.Buffer
	body.WriteString(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&body, `<u:%s xmlns:u="%s">`, action, xmlEscape(svc))
	for _, a := range args {
		fmt.Fprintf(&body, "<%s>%s</%s>", a[0], xmlEscape(a[1]), a[0])
	}
	fmt.Fprintf(&body, `</u:%s></s:Body></s:Envelope>`, action)
	req, err := http.NewRequestWithContext(ctx, "POST", ctrl, &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+svc+"#"+action+`"`)
	resp, err := httpc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	vals := leafValues(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 {
		code, _ := strconv.Atoi(vals["errorCode"])
		if code == 0 {
			return nil, fmt.Errorf("router answered HTTP %d to %s", resp.StatusCode, action)
		}
		return nil, &upnpError{Code: code, Desc: vals["errorDescription"]}
	}
	return vals, nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// leafValues maps each element's local name to its text (last wins).
func leafValues(r io.Reader) map[string]string {
	out := map[string]string{}
	d := xml.NewDecoder(r)
	var name string
	var text strings.Builder
	for {
		t, err := d.Token()
		if err != nil {
			return out
		}
		switch v := t.(type) {
		case xml.StartElement:
			name = v.Name.Local
			text.Reset()
		case xml.CharData:
			text.Write(v)
		case xml.EndElement:
			if v.Name.Local == name {
				out[name] = strings.TrimSpace(text.String())
			}
			name = ""
		}
	}
}

// ---------------- address classification ----------------

func isLocal(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// Classify describes the router's reported internet-side address:
// "public", "cgnat" (the internet provider shares one address between
// customers), "double-nat" (this router is behind another router), or "".
func Classify(external string) string {
	ip := net.ParseIP(external).To4()
	switch {
	case ip == nil || ip.IsUnspecified():
		return ""
	case cgnat.Contains(ip):
		return "cgnat"
	case ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast():
		return "double-nat"
	}
	return "public"
}

func parseIP4(s string) net.IP { return net.ParseIP(s).To4() }
