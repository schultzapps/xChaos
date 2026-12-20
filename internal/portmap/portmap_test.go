package portmap

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeNATPMP answers like a router: external address 203.0.113.9.
func fakeNATPMP(t *testing.T, refuse uint16) (mappings *sync.Map) {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	old := natpmpPort
	natpmpPort = c.LocalAddr().(*net.UDPAddr).Port
	t.Cleanup(func() { natpmpPort = old })
	mappings = &sync.Map{}
	go func() {
		buf := make([]byte, 64)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			switch {
			case n == 2 && buf[1] == 0:
				r := make([]byte, 12)
				r[1] = 128
				copy(r[8:], []byte{203, 0, 113, 9})
				c.WriteToUDP(r, from)
			case n == 12 && buf[1] == 1:
				r := make([]byte, 16)
				r[1] = 129
				binary.BigEndian.PutUint16(r[2:], refuse)
				port := binary.BigEndian.Uint16(buf[4:])
				life := binary.BigEndian.Uint32(buf[8:])
				copy(r[8:10], buf[4:6])
				copy(r[10:12], buf[6:8])
				binary.BigEndian.PutUint32(r[12:], life)
				if refuse == 0 {
					if life == 0 {
						mappings.Delete(port)
					} else {
						mappings.Store(port, life)
					}
				}
				c.WriteToUDP(r, from)
			}
		}
	}()
	return mappings
}

func TestNATPMP(t *testing.T) {
	maps := fakeNATPMP(t, 0)
	m, err := Open(context.Background(), "127.0.0.1", "127.0.0.1", 34500)
	if err != nil {
		t.Fatal(err)
	}
	if m.Method != "NAT-PMP" || m.External != "203.0.113.9" || m.ExtPort != 34500 || m.Lease != Lease {
		t.Fatalf("bad mapping: %+v", m)
	}
	if _, ok := maps.Load(uint16(34500)); !ok {
		t.Fatal("router has no mapping")
	}
	if err := m.Renew(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := maps.Load(uint16(34500)); ok {
		t.Fatal("mapping not removed on Close")
	}
}

func TestNATPMPRefused(t *testing.T) {
	fakeNATPMP(t, 2)
	_, err := Open(context.Background(), "127.0.0.1", "127.0.0.1", 34500)
	if err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("want a clear refusal, got %v", err)
	}
}

func TestRejectsPublicRouter(t *testing.T) {
	if _, err := Open(context.Background(), "8.8.8.8", "192.168.1.5", 34500); err == nil {
		t.Fatal("must never send port-mapping requests to a public address")
	}
}

// fakeIGD is a minimal UPnP gateway.
type fakeIGD struct {
	mu          sync.Mutex
	onlyPerm    bool
	conflict    bool
	added       map[string]string
	deleted     bool
	lastLease   string
	srv         *httptest.Server
	redirectOut bool
}

func newFakeIGD(t *testing.T) *fakeIGD {
	f := &fakeIGD{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/desc.xml":
			if f.redirectOut {
				http.Redirect(w, r, "http://203.0.113.50/evil.xml", http.StatusFound)
				return
			}
			io.WriteString(w, `<?xml version="1.0"?><root><device><deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType>
<deviceList><device><deviceList><device><serviceList><service>
<serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/ctl/IPConn</controlURL>
</service></serviceList></device></deviceList></device></deviceList></device></root>`)
		case "/ctl/IPConn":
			b, _ := io.ReadAll(r.Body)
			body := string(b)
			action := r.Header.Get("SOAPAction")
			fail := func(code, desc string) {
				w.WriteHeader(500)
				io.WriteString(w, `<s:Envelope><s:Body><s:Fault><detail><UPnPError><errorCode>`+code+`</errorCode><errorDescription>`+desc+`</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
			}
			switch {
			case strings.HasSuffix(action, `#AddPortMapping"`):
				lease := between(body, "<NewLeaseDuration>", "</NewLeaseDuration>")
				if f.conflict {
					fail("718", "ConflictInMappingEntry")
					return
				}
				if f.onlyPerm && lease != "0" {
					fail("725", "OnlyPermanentLeasesSupported")
					return
				}
				f.lastLease = lease
				f.added = map[string]string{
					"port":   between(body, "<NewExternalPort>", "</NewExternalPort>"),
					"proto":  between(body, "<NewProtocol>", "</NewProtocol>"),
					"client": between(body, "<NewInternalClient>", "</NewInternalClient>"),
				}
				io.WriteString(w, `<s:Envelope><s:Body><u:AddPortMappingResponse/></s:Body></s:Envelope>`)
			case strings.HasSuffix(action, `#GetExternalIPAddress"`):
				io.WriteString(w, `<s:Envelope><s:Body><u:GetExternalIPAddressResponse><NewExternalIPAddress>100.72.1.2</NewExternalIPAddress></u:GetExternalIPAddressResponse></s:Body></s:Envelope>`)
			case strings.HasSuffix(action, `#DeletePortMapping"`):
				f.deleted = true
				io.WriteString(w, `<s:Envelope><s:Body><u:DeletePortMappingResponse/></s:Body></s:Envelope>`)
			default:
				fail("401", "Invalid Action")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	if j := strings.Index(s, b); j >= 0 {
		return s[:j]
	}
	return ""
}

func upnpVia(t *testing.T, f *fakeIGD) (*Mapping, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctrl, svc, err := findWANService(ctx, f.srv.URL+"/desc.xml")
	if err != nil {
		return nil, err
	}
	m := &Mapping{IntPort: 34500, ExtPort: 34500, localIP: net.IPv4(192, 168, 1, 20), ctrl: ctrl, svc: svc, Method: "UPnP"}
	err = m.upnpAdd(ctx, Lease)
	var ue *upnpError
	if errors.As(err, &ue) && ue.Code == 725 {
		err = m.upnpAdd(ctx, 0)
	}
	if err != nil {
		return nil, err
	}
	r, _ := soap(ctx, ctrl, svc, "GetExternalIPAddress", nil)
	m.External = r["NewExternalIPAddress"]
	return m, nil
}

func TestUPnP(t *testing.T) {
	f := newFakeIGD(t)
	m, err := upnpVia(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if f.added["port"] != "34500" || f.added["proto"] != "UDP" || f.added["client"] != "192.168.1.20" || f.lastLease != "3600" {
		t.Fatalf("router got %+v lease %s", f.added, f.lastLease)
	}
	if m.External != "100.72.1.2" || Classify(m.External) != "cgnat" {
		t.Fatalf("external %q classified %q", m.External, Classify(m.External))
	}
	if err := m.Close(); err != nil || !f.deleted {
		t.Fatalf("close: %v deleted=%v", err, f.deleted)
	}
}

func TestUPnPPermanentOnly(t *testing.T) {
	f := newFakeIGD(t)
	f.onlyPerm = true
	m, err := upnpVia(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if f.lastLease != "0" || m.Lease != 0 {
		t.Fatalf("should fall back to a permanent mapping, lease=%s", f.lastLease)
	}
}

func TestUPnPConflict(t *testing.T) {
	f := newFakeIGD(t)
	f.conflict = true
	_, err := upnpVia(t, f)
	if err == nil || !strings.Contains(err.Error(), "already uses this port") {
		t.Fatalf("want a clear conflict message, got %v", err)
	}
}

func TestUPnPNoRedirects(t *testing.T) {
	f := newFakeIGD(t)
	f.redirectOut = true
	if _, err := upnpVia(t, f); err == nil {
		t.Fatal("must not follow a redirect off the local network")
	}
}

func TestClassify(t *testing.T) {
	for ip, want := range map[string]string{
		"203.0.113.9": "public", "100.64.0.1": "cgnat", "100.127.255.1": "cgnat",
		"192.168.0.1": "double-nat", "10.1.2.3": "double-nat", "172.20.0.1": "double-nat",
		"0.0.0.0": "", "": "",
	} {
		if got := Classify(ip); got != want {
			t.Errorf("Classify(%q) = %q, want %q", ip, got, want)
		}
	}
}

func TestLeafValues(t *testing.T) {
	v := leafValues(strings.NewReader(`<a><b>1</b><c> two </c><d><e>3</e></d></a>`))
	if v["b"] != "1" || v["c"] != "two" || v["e"] != "3" {
		t.Fatalf("%v", v)
	}
}
