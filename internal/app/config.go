package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"xchaos/internal/frame"
	"xchaos/internal/proto"
)

// Config is the user's saved settings.
type Config struct {
	Gamertag   string     `json:"gamertag"`
	Mode       string     `json:"mode"`   // "join" or "host"
	Invite     string     `json:"invite"` // invite link (join mode)
	Interface  string     `json:"interface"`
	ClientPort int        `json:"client_port"` // 0 = automatic
	UIPort     int        `json:"ui_port"`
	AutoDetect bool       `json:"auto_detect"`
	XboxMACs   []string   `json:"xbox_macs"`
	RelayOnly  bool       `json:"relay_only"`
	AllowTCP   bool       `json:"allow_tcp"`
	AllowARP   bool       `json:"allow_arp"`
	ExtraPorts []uint16   `json:"extra_ports"`
	AutoStart  bool       `json:"auto_start"`
	AdminKey   string     `json:"admin_key,omitempty"`
	Host       HostConfig `json:"host"`
	// Phone keeps the console open to a phone on the home network across
	// launches (Settings › Phone), with the same link each time.
	Phone PhoneConfig `json:"phone"`
}

// PhoneConfig remembers the phone console: on or off, and its key and
// port, so a phone's saved link keeps working after a restart.
type PhoneConfig struct {
	On   bool   `json:"on"`
	Key  string `json:"key,omitempty"`
	Port int    `json:"port,omitempty"`
}

// HostConfig configures hosting a session from this PC.
type HostConfig struct {
	Port       int    `json:"port"`
	PublicAddr string `json:"public_addr"` // IP or DNS name friends connect to
	Code       string `json:"code"`        // join-code key (secret); older installs: full invite code
	MaxPlayers int    `json:"max_players"`
	// AutoPortMap asks the router (UPnP / NAT-PMP) to forward Port while
	// hosting; the forward is removed when hosting stops.
	AutoPortMap bool `json:"auto_port_map"`
}

// Secret returns the session secret for Code, and the join-code key when
// Code is one (older full codes have none: they can only make links).
func (h HostConfig) Secret() ([]byte, *proto.JoinKey, error) {
	if k, err := proto.ParseJoinKey(h.Code); err == nil {
		return k.Secret(), &k, nil
	}
	s, err := proto.ParseCode(h.Code)
	return s, nil, err
}

// DefaultUIPort is where the console is served.
const DefaultUIPort = 47800

// DefaultConfig returns first-run settings.
func DefaultConfig() Config {
	return Config{
		Mode: "join", UIPort: DefaultUIPort, AutoDetect: true, AllowTCP: true,
		Host: HostConfig{Port: proto.DefaultPort, MaxPlayers: 8, AutoPortMap: true},
	}
}

// Policy returns the frame filter policy.
func (c Config) Policy() frame.Policy {
	p := frame.DefaultPolicy()
	p.AllowTCP, p.AllowARP = c.AllowTCP, c.AllowARP
	for _, x := range c.ExtraPorts {
		if x != 0 && x != frame.SystemLinkPort && len(p.Ports) < 9 {
			p.Ports = append(p.Ports, x)
		}
	}
	return p
}

// Validate normalizes and checks settings.
func (c *Config) Validate() error {
	c.Gamertag = strings.TrimSpace(c.Gamertag)
	if c.Gamertag != "" {
		c.Gamertag = proto.CleanName(c.Gamertag)
	}
	if c.Mode != "host" {
		c.Mode = "join"
	}
	c.Invite = strings.TrimSpace(c.Invite)
	if c.UIPort == 0 {
		c.UIPort = DefaultUIPort
	}
	if c.Host.Port == 0 {
		c.Host.Port = proto.DefaultPort
	}
	if c.Host.MaxPlayers <= 0 || c.Host.MaxPlayers > 16 {
		c.Host.MaxPlayers = 8
	}
	for _, p := range []struct {
		name string
		v    int
		zero bool
	}{{"Client UDP port", c.ClientPort, true}, {"Console port", c.UIPort, false}, {"Room UDP port", c.Host.Port, false}} {
		if (p.v == 0 && !p.zero) || (p.v != 0 && (p.v < 1024 || p.v > 65535)) {
			return fmt.Errorf("%s must be between 1024 and 65535", p.name)
		}
	}
	if c.ClientPort != 0 && c.Mode == "host" && c.ClientPort == c.Host.Port {
		return errors.New("Client UDP port and Room UDP port must differ")
	}
	var macs []string
	for _, s := range c.XboxMACs {
		if strings.TrimSpace(s) == "" {
			continue
		}
		m, err := frame.ParseMAC(s)
		if err != nil {
			return fmt.Errorf("Xbox MAC %q: %v", s, err)
		}
		if !m.IsUnicastHost() {
			return fmt.Errorf("Xbox MAC %q is not a device address", s)
		}
		macs = append(macs, m.String())
	}
	if len(macs) > proto.MaxXboxes {
		return fmt.Errorf("at most %d Xbox MACs", proto.MaxXboxes)
	}
	c.XboxMACs = macs
	if len(c.ExtraPorts) > 8 {
		return errors.New("at most 8 extra ports")
	}
	c.Host.PublicAddr = strings.TrimSpace(c.Host.PublicAddr)
	if strings.ContainsAny(c.Host.PublicAddr, " /\\") {
		return errors.New("public address should be just an IP or domain name")
	}
	if c.Host.Code != "" {
		if _, _, err := c.Host.Secret(); err != nil {
			return fmt.Errorf("room join code: %v", err)
		}
	}
	return nil
}

// ConfigDir is where xChaos keeps settings and logs.
func ConfigDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(d, "xChaos")
	return dir, os.MkdirAll(dir, 0o700)
}

// LoadConfig reads settings (or defaults).
func LoadConfig(path string) Config {
	c := DefaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		return c // first run
	}
	var loaded Config = c
	if json.Unmarshal(b, &loaded) != nil || loaded.Validate() != nil {
		// Unreadable or hand-edited into an invalid state: keep a copy for
		// the user and start from defaults rather than half-loading it.
		os.Rename(path, path+".broken")
		return c
	}
	return loaded
}

// SaveConfig writes settings readable only by this user (the file holds the
// invite code).
func SaveConfig(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
