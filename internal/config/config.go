package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

type Proxy struct {
	RedirectHTTPPort int      `toml:"redirect_http_port" json:"redirectHttpPort,omitempty"`
	Scheme           string   `json:"scheme"`
	Port             int      `json:"port"`
	Suffixes         []string `toml:"allowed_suffixes" json:"allowedSuffixes"`
	Hosts            []string `toml:"allowed_hosts" json:"allowedHosts"`
}

func (p Proxy) ValidateListener() error {
	if p.RedirectHTTPPort < 0 || p.RedirectHTTPPort > 65535 || p.RedirectHTTPPort != 0 && (p.Scheme != "https" || p.RedirectHTTPPort == p.Port) {
		return fmt.Errorf("HTTP redirect requires HTTPS and a separate port between 1 and 65535")
	}
	if (p.Scheme != "http" && p.Scheme != "https") || p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("invalid proxy configuration")
	}
	return nil
}

type Config struct {
	Upstream struct {
		CAFile string `toml:"ca_file"`
	}
	Ports Ports
	LAN   LAN
	Proxy Proxy
	TLS   struct {
		Mode string
		Cert string
		Key  string
	}
	State, Control, PKI, File string `toml:"-"`
}

func base(env, fallback string) string {
	if v := os.Getenv(env); filepath.IsAbs(v) {
		return v
	}
	return fallback
}

func Load(file, state string) (c Config, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return c, err
	}
	c.State = filepath.Join(base("XDG_STATE_HOME", filepath.Join(home, ".local", "state")), "gportless")
	c.PKI = filepath.Join(base("XDG_DATA_HOME", filepath.Join(home, ".local", "share")), "gportless", "pki")
	c.Control = filepath.Join(c.State, "run", "control.json")
	if r := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(r) {
		c.Control = filepath.Join(r, "gportless", "control.json")
	}
	configHome := base("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if runtime.GOOS == "windows" {
		configHome = filepath.Join(home, ".config")
		root := filepath.Join(base("LOCALAPPDATA", filepath.Join(home, "AppData", "Local")), "gportless")
		c.State = filepath.Join(root, "state")
		c.Control = filepath.Join(root, "run", "control.json")
		c.PKI = filepath.Join(root, "pki")
	}
	if state == "" {
		state = os.Getenv("GPORTLESS_STATE_DIR")
	}
	if state != "" {
		c.State, err = filepath.Abs(state)
		if err != nil {
			return c, err
		}
		c.Control = filepath.Join(c.State, "control.json")
	}
	c.LAN.Domain = "local"
	c.Proxy.Scheme = "https"
	c.Proxy.Port = 443
	c.Proxy.Suffixes = []string{"localhost"}
	c.TLS.Mode = "local_ca"
	c.File = file
	if file == "" {
		c.File = filepath.Join(configHome, "gportless", "config.toml")
	}
	md, e := toml.DecodeFile(c.File, &c)
	if e != nil && !(file == "" && os.IsNotExist(e)) {
		return c, e
	}
	if len(md.Undecoded()) > 0 {
		return c, fmt.Errorf("unknown config fields: %v", md.Undecoded())
	}
	if c.Upstream.CAFile != "" && !filepath.IsAbs(c.Upstream.CAFile) {
		c.Upstream.CAFile = filepath.Join(filepath.Dir(c.File), c.Upstream.CAFile)
	}
	if err := c.Proxy.ValidateListener(); err != nil {
		return c, err
	}
	if err := c.Ports.Validate(); err != nil {
		return c, err
	}
	if err := c.LAN.validate(); err != nil {
		return c, err
	}
	for _, rules := range [][]string{c.Proxy.Hosts, c.Proxy.Suffixes} {
		for i, raw := range rules {
			name, err := NormalizeName(raw)
			if err != nil {
				return c, fmt.Errorf("invalid configured domain %q: %w", raw, err)
			}
			rules[i] = name
		}
	}
	return c, nil
}

var label = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func NormalizeName(raw string) (string, error) {
	n := strings.ToLower(strings.TrimSuffix(raw, "."))
	if len(n) > 253 || net.ParseIP(n) != nil {
		return "", fmt.Errorf("invalid hostname")
	}
	for _, s := range strings.Split(n, ".") {
		if !label.MatchString(s) {
			return "", fmt.Errorf("invalid hostname")
		}
	}
	return n, nil
}

func (c Config) Name(raw string) (string, error) {
	n, err := NormalizeName(raw)
	if err != nil || !strings.Contains(n, ".") {
		return "", fmt.Errorf("invalid hostname")
	}
	for _, h := range c.Proxy.Hosts {
		if n == h {
			return n, nil
		}
	}
	for _, s := range c.Proxy.Suffixes {
		if n == s || strings.HasSuffix(n, "."+s) {
			return n, nil
		}
	}
	return "", fmt.Errorf("hostname outside allowed domains")
}

func (c Config) URL(host string) string {
	if !(c.Proxy.Scheme == "https" && c.Proxy.Port == 443 || c.Proxy.Scheme == "http" && c.Proxy.Port == 80) {
		host = net.JoinHostPort(host, strconv.Itoa(c.Proxy.Port))
	}
	return (&url.URL{Scheme: c.Proxy.Scheme, Host: host}).String()
}
