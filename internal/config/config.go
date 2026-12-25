// Package config loads and validates the root-owned ServerDeck configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Schema is the configuration schema understood by this binary.
const Schema = 1

type TLS struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
	// CA is offered at /ca.crt so that a phone can install it. Public data only.
	CA string `json:"ca,omitempty"`
}

type SSH struct {
	User string `json:"user,omitempty"`
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
}

type Root struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
}

type Service struct {
	Name    string   `json:"name"`
	Label   string   `json:"label,omitempty"`
	Actions []string `json:"actions,omitempty"`
}

type Log struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

type BackupSet struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Root  string   `json:"root"`
	Paths []string `json:"paths"`
}

type Schedule struct {
	Enabled bool     `json:"enabled"`
	Time    string   `json:"time,omitempty"`
	Sets    []string `json:"sets,omitempty"`
}

type Backup struct {
	Keep       int         `json:"keep"`
	MaxTotalMB int64       `json:"max_total_mb"`
	Sets       []BackupSet `json:"sets,omitempty"`
	Schedule   Schedule    `json:"schedule"`
}

type Limits struct {
	UploadMB        int64 `json:"upload_mb"`
	EditKB          int64 `json:"edit_kb"`
	MinFreeMB       int64 `json:"min_free_mb"`
	VersionsMB      int64 `json:"versions_mb"`
	VersionsPerFile int   `json:"versions_per_file"`
	MemoryMB        int64 `json:"memory_mb"`
}

type Session struct {
	IdleMinutes int `json:"idle_minutes"`
	MaxHours    int `json:"max_hours"`
}

type Config struct {
	Schema          int             `json:"schema"`
	RunAs           string          `json:"run_as"`
	Listen          []string        `json:"listen"`
	Hostnames       []string        `json:"hostnames"`
	AllowedNetworks []string        `json:"allowed_networks,omitempty"`
	TLS             *TLS            `json:"tls,omitempty"`
	DataDir         string          `json:"data_dir"`
	LogDir          string          `json:"log_dir"`
	HelperSocket    string          `json:"helper_socket,omitempty"`
	SSH             SSH             `json:"ssh"`
	Modules         map[string]bool `json:"modules,omitempty"`
	Roots           []Root          `json:"roots,omitempty"`
	Services        []Service       `json:"services,omitempty"`
	Logs            []Log           `json:"logs,omitempty"`
	Backup          Backup          `json:"backup"`
	Limits          Limits          `json:"limits"`
	Session         Session         `json:"session"`

	path string
	nets []netip.Prefix
}

// DefaultNetworks are private, link-local and loopback ranges only.
var DefaultNetworks = []string{
	"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
	"169.254.0.0/16", "fe80::/10", "fc00::/7",
}

// Critical services can never be started, stopped or restarted through ServerDeck,
// whatever the configuration says. Losing one of them can cut off remote access,
// the file systems or ServerDeck itself.
var Critical = []string{
	"sshd", "netif", "routing", "routed", "devd", "devfs", "devmatch", "dhclient",
	"pf", "ipfw", "ipfilter", "root", "mountcritlocal", "mountcritremote", "mountlate",
	"fsck", "swap", "swaplate", "zfs", "zpool", "zvol", "geli", "gptboot", "hostname", "kld",
	"kldxref", "sysctl", "syslogd", "securelevel", "wpa_supplicant", "bridge", "local",
	"localpkg", "jail", "growfs", "var", "tmp", "cleanvar", "ldconfig", "rctl",
	"serverdeck", "serverdeck_helper", "reboot", "shutdown", "halt",
}

func IsCritical(name string) bool { return slices.Contains(Critical, name) }

var (
	idRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	serviceRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
	hostRe    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	timeRe    = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	userRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)
	Actions   = []string{"start", "stop", "restart"}
)

func ValidServiceName(s string) bool { return serviceRe.MatchString(s) }

func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, err
	}
	c, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.path, err = filepath.Abs(path); err != nil {
		return nil, err
	}
	if err := c.checkRoots(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func Parse(b []byte) (*Config, error) {
	c := &Config{
		RunAs:   "serverdeck",
		DataDir: "/var/db/serverdeck",
		LogDir:  "/var/log/serverdeck",
		Backup:  Backup{Keep: 7, MaxTotalMB: 1024},
		Limits: Limits{UploadMB: 512, EditKB: 1024, MinFreeMB: 1024,
			VersionsMB: 256, VersionsPerFile: 20, MemoryMB: 64},
		Session: Session{IdleMinutes: 30, MaxHours: 12},
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(c); err != nil {
		return nil, err
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the configuration object")
	}
	return c, c.validate()
}

func (c *Config) Path() string { return c.path }

func (c *Config) ModuleEnabled(id string) bool {
	on, set := c.Modules[id]
	return !set || on
}

// AllowedAddr reports whether a client address belongs to a permitted network.
func (c *Config) AllowedAddr(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	return slices.ContainsFunc(c.nets, func(p netip.Prefix) bool { return p.Contains(a) })
}

func (c *Config) Root(id string) (Root, bool) {
	i := slices.IndexFunc(c.Roots, func(r Root) bool { return r.ID == id })
	if i < 0 {
		return Root{}, false
	}
	return c.Roots[i], true
}

func (c *Config) Service(name string) (Service, bool) {
	i := slices.IndexFunc(c.Services, func(s Service) bool { return s.Name == name })
	if i < 0 {
		return Service{}, false
	}
	return c.Services[i], true
}

func (c *Config) Log(id string) (Log, bool) {
	i := slices.IndexFunc(c.Logs, func(l Log) bool { return l.ID == id })
	if i < 0 {
		return Log{}, false
	}
	return c.Logs[i], true
}

func cleanAbs(p string) bool { return filepath.IsAbs(p) && filepath.Clean(p) == p }

func (c *Config) validate() error {
	if c.Schema != Schema {
		return fmt.Errorf("schema %d is not supported (expected %d)", c.Schema, Schema)
	}
	if !userRe.MatchString(c.RunAs) || c.RunAs == "root" {
		return errors.New("run_as must name an unprivileged user")
	}
	if len(c.Listen) == 0 {
		return errors.New("listen: at least one address is required")
	}
	for _, l := range c.Listen {
		ap, err := netip.ParseAddrPort(l)
		if err != nil {
			return fmt.Errorf("listen %q: %w", l, err)
		}
		if c.TLS == nil && !ap.Addr().IsLoopback() {
			return fmt.Errorf("listen %q: unencrypted HTTP is only allowed on loopback, configure tls", l)
		}
		if a := ap.Addr(); a.IsGlobalUnicast() && !a.IsPrivate() {
			return fmt.Errorf("listen %q: refusing to bind to a public address", l)
		}
	}
	if len(c.Hostnames) == 0 {
		return errors.New("hostnames: at least one name or address is required")
	}
	for _, h := range c.Hostnames {
		if net.ParseIP(h) == nil && !hostRe.MatchString(h) {
			return fmt.Errorf("hostnames: %q is not a valid name or address", h)
		}
	}
	nets := c.AllowedNetworks
	if len(nets) == 0 {
		nets = DefaultNetworks
	}
	for _, n := range nets {
		p, err := netip.ParsePrefix(n)
		if err != nil {
			return fmt.Errorf("allowed_networks: %w", err)
		}
		if p.Bits() < 7 {
			return fmt.Errorf("allowed_networks: %s is too broad", n)
		}
		c.nets = append(c.nets, p.Masked())
	}
	if c.TLS != nil && (!cleanAbs(c.TLS.Cert) || !cleanAbs(c.TLS.Key) || (c.TLS.CA != "" && !cleanAbs(c.TLS.CA))) {
		return errors.New("tls: cert, key and ca must be absolute paths")
	}
	if !cleanAbs(c.DataDir) || !cleanAbs(c.LogDir) || (c.HelperSocket != "" && !cleanAbs(c.HelperSocket)) {
		return errors.New("data_dir, log_dir and helper_socket must be clean absolute paths")
	}
	if c.SSH.User != "" && !userRe.MatchString(c.SSH.User) {
		return errors.New("ssh.user is invalid")
	}
	if c.SSH.Host != "" && net.ParseIP(c.SSH.Host) == nil && !hostRe.MatchString(c.SSH.Host) {
		return errors.New("ssh.host is invalid")
	}
	if c.SSH.Port < 0 || c.SSH.Port > 65535 {
		return errors.New("ssh.port is invalid")
	}
	seen := map[string]bool{}
	uniq := func(kind, id string) error {
		if !idRe.MatchString(id) {
			return fmt.Errorf("%s: id %q must match %s", kind, id, idRe)
		}
		if seen[kind+id] {
			return fmt.Errorf("%s: duplicate id %q", kind, id)
		}
		seen[kind+id] = true
		return nil
	}
	for _, r := range c.Roots {
		if err := uniq("roots", r.ID); err != nil {
			return err
		}
		if !cleanAbs(r.Path) || r.Name == "" {
			return fmt.Errorf("roots: %q needs a name and a clean absolute path", r.ID)
		}
	}
	for _, l := range c.Logs {
		if err := uniq("logs", l.ID); err != nil {
			return err
		}
		if !cleanAbs(l.Path) || l.Name == "" {
			return fmt.Errorf("logs: %q needs a name and a clean absolute path", l.ID)
		}
		if !strings.HasPrefix(l.Path, "/var/log/") && l.Path != "/var/run/dmesg.boot" && !c.underRoot(l.Path) {
			return fmt.Errorf("logs: %q must be below /var/log, /var/run/dmesg.boot or a configured root", l.ID)
		}
	}
	for _, s := range c.Services {
		if !ValidServiceName(s.Name) {
			return fmt.Errorf("services: invalid name %q", s.Name)
		}
		if seen["svc"+s.Name] {
			return fmt.Errorf("services: duplicate %q", s.Name)
		}
		seen["svc"+s.Name] = true
		for _, a := range s.Actions {
			if !slices.Contains(Actions, a) {
				return fmt.Errorf("services: %q has unknown action %q", s.Name, a)
			}
		}
		if len(s.Actions) > 0 && IsCritical(s.Name) {
			return fmt.Errorf("services: %q is a protected system service and cannot have actions", s.Name)
		}
	}
	sets := map[string]bool{"serverdeck": true}
	for _, b := range c.Backup.Sets {
		if err := uniq("backup", b.ID); err != nil {
			return err
		}
		if b.ID == "serverdeck" {
			return errors.New(`backup: set id "serverdeck" is reserved`)
		}
		if _, ok := c.Root(b.Root); !ok {
			return fmt.Errorf("backup: set %q refers to unknown root %q", b.ID, b.Root)
		}
		if len(b.Paths) == 0 {
			return fmt.Errorf("backup: set %q has no paths", b.ID)
		}
		for _, p := range b.Paths {
			if !filepath.IsLocal(p) {
				return fmt.Errorf("backup: set %q has invalid path %q", b.ID, p)
			}
		}
		sets[b.ID] = true
	}
	if s := c.Backup.Schedule; s.Enabled {
		if !timeRe.MatchString(s.Time) || len(s.Sets) == 0 {
			return errors.New("backup.schedule needs a time (HH:MM) and at least one set")
		}
	}
	for _, id := range c.Backup.Schedule.Sets {
		if !sets[id] {
			return fmt.Errorf("backup.schedule: unknown set %q", id)
		}
	}
	between := func(name string, v, lo, hi int64) error {
		if v < lo || v > hi {
			return fmt.Errorf("%s must be between %d and %d", name, lo, hi)
		}
		return nil
	}
	return errors.Join(
		between("backup.keep", int64(c.Backup.Keep), 1, 365),
		between("backup.max_total_mb", c.Backup.MaxTotalMB, 1, 1<<20),
		between("limits.upload_mb", c.Limits.UploadMB, 1, 65536),
		between("limits.edit_kb", c.Limits.EditKB, 1, 4096),
		between("limits.min_free_mb", c.Limits.MinFreeMB, 0, 1<<20),
		between("limits.versions_mb", c.Limits.VersionsMB, 1, 1<<20),
		between("limits.versions_per_file", int64(c.Limits.VersionsPerFile), 1, 1000),
		between("limits.memory_mb", c.Limits.MemoryMB, 32, 1024),
		between("session.idle_minutes", int64(c.Session.IdleMinutes), 1, 1440),
		between("session.max_hours", int64(c.Session.MaxHours), 1, 168),
	)
}

func (c *Config) underRoot(p string) bool {
	return slices.ContainsFunc(c.Roots, func(r Root) bool { return within(r.Path, p) })
}

func within(parent, child string) bool {
	return parent == "/" || child == parent || strings.HasPrefix(child, parent+"/")
}

// checkRoots keeps the file manager away from system configuration and from
// ServerDeck's own credentials, state and backups.
func (c *Config) checkRoots() error {
	sensitive := []string{"/etc", "/boot", "/root", "/dev", "/proc", filepath.Dir(c.path),
		filepath.Join(c.DataDir, "state"), filepath.Join(c.DataDir, "versions"),
		filepath.Join(c.DataDir, "backups"), c.LogDir}
	for _, r := range c.Roots {
		paths := []string{r.Path}
		if real, err := filepath.EvalSymlinks(r.Path); err == nil && real != r.Path {
			paths = append(paths, real)
		}
		for _, p := range paths {
			for _, s := range sensitive {
				if within(p, s) || within(s, p) {
					return fmt.Errorf("roots: %q (%s) overlaps the protected path %s", r.ID, p, s)
				}
			}
		}
	}
	return nil
}
