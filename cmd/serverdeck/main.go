// Command serverdeck is the web service, its privileged helper and the
// administration tool in one binary.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DennoDhn/ServerDeck/internal/app"
	"github.com/DennoDhn/ServerDeck/internal/auth"
	"github.com/DennoDhn/ServerDeck/internal/backup"
	"github.com/DennoDhn/ServerDeck/internal/config"
	"github.com/DennoDhn/ServerDeck/internal/files"
	"github.com/DennoDhn/ServerDeck/internal/helper"
	"github.com/DennoDhn/ServerDeck/internal/tlsca"
	"github.com/DennoDhn/ServerDeck/web"
	"golang.org/x/term"
)

const defaultConfig = "/usr/local/etc/serverdeck/serverdeck.json"

const usage = `Aufruf: serverdeck [-config DATEI] BEFEHL

  serve                              Webdienst starten (als Dienstbenutzer)
  helper                             privilegierten Helper starten (als root)
  config check                       Konfiguration prüfen
  user add NAME [-role ROLLE]        Konto anlegen (admin, operator, viewer)
  user passwd NAME                   Passwort setzen
  user totp-off NAME                 Einmalcode abschalten
  user remove NAME | user list
  cert issue [-new-ca]               Serverzertifikat ausstellen (als root)
  cert show                          Laufzeit und CA-Fingerabdruck anzeigen
  backup create [SATZ]               Sicherung anlegen
  backup list
  backup restore-state ARCHIV ZIEL   ServerDeck-Daten in leeres Verzeichnis entpacken
  health                             prüfen, ob der Webdienst antwortet
  version
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "serverdeck:", err)
		os.Exit(1)
	}
}

func run() error {
	fs := flag.NewFlagSet("serverdeck", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("config", defaultConfig, "")
	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Print(usage)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args := fs.Args()
	if len(args) == 0 {
		fmt.Print(usage)
		return errors.New("kein Befehl angegeben")
	}
	if args[0] == "version" {
		fmt.Println(app.Version)
		return nil
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	switch args[0] {
	case "serve":
		if os.Geteuid() == 0 {
			return errors.New("der Webdienst darf nicht als root laufen")
		}
		syscall.Umask(0o027)
		a, err := app.New(cfg, web.FS)
		if err != nil {
			return err
		}
		return a.Run(ctx)
	case "helper":
		return runHelper(ctx, cfg)
	case "config":
		if sub != "check" {
			break
		}
		fmt.Println("Konfiguration in Ordnung:", cfg.Path())
		return nil
	case "user":
		return userCmd(cfg, sub, args[min(2, len(args)):])
	case "cert":
		return certCmd(cfg, sub, args[min(2, len(args)):])
	case "backup":
		return backupCmd(ctx, cfg, sub, args[min(2, len(args)):])
	case "health":
		return health(ctx, cfg)
	}
	fmt.Print(usage)
	return errors.New("unbekannter Befehl")
}

func ids(name string) (uid, gid int, err error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// drop switches from root to the service user before touching its files, so
// that a planted symbolic link cannot redirect a write done with root rights.
func drop(cfg *config.Config) error {
	if os.Geteuid() != 0 {
		return nil
	}
	uid, gid, err := ids(cfg.RunAs)
	if err != nil {
		return err
	}
	if uid == 0 {
		return errors.New("run_as darf nicht root sein")
	}
	if err := errors.Join(syscall.Setgroups([]int{gid}), syscall.Setgid(gid), syscall.Setuid(uid)); err != nil {
		return err
	}
	if os.Geteuid() == 0 || os.Getuid() == 0 {
		return errors.New("Rechte konnten nicht abgegeben werden") //nolint:staticcheck // German
	}
	return nil
}

func runHelper(ctx context.Context, cfg *config.Config) error {
	if os.Geteuid() != 0 {
		return errors.New("der Helper braucht root-Rechte")
	}
	if cfg.HelperSocket == "" {
		return errors.New("helper_socket ist nicht konfiguriert")
	}
	if err := helper.CheckConfigOwner(cfg.Path()); err != nil {
		return err
	}
	syscall.Umask(0o077)
	l, uid, err := helper.Listen(cfg.HelperSocket, cfg.RunAs)
	if err != nil {
		return err
	}
	lg := slog.New(slog.NewTextHandler(os.Stdout, nil))
	go renew(ctx, cfg, lg)
	return (&helper.Server{Cfg: cfg, UID: uid, Log: lg}).Serve(ctx, l)
}

func certFiles(cfg *config.Config) (tlsca.Files, error) {
	if cfg.TLS == nil {
		return tlsca.Files{}, errors.New("tls ist nicht konfiguriert")
	}
	if cfg.TLS.CA == "" {
		return tlsca.Files{}, errors.New("tls.ca ist nicht gesetzt: Das Zertifikat wird extern verwaltet")
	}
	_, gid, err := ids(cfg.RunAs)
	return tlsca.Files{CACert: cfg.TLS.CA, CAKey: filepath.Join(filepath.Dir(cfg.TLS.CA), "ca.key"), Cert: cfg.TLS.Cert, Key: cfg.TLS.Key, GID: gid}, err
}

// renew replaces the server certificate 30 days before it expires.
func renew(ctx context.Context, cfg *config.Config, lg *slog.Logger) {
	f, err := certFiles(cfg)
	if err != nil {
		return
	}
	for {
		if b, err := os.ReadFile(f.Cert); err == nil {
			if c, err := tlsca.Parse(b); err == nil && time.Until(c.NotAfter) < 30*24*time.Hour {
				err := f.Issue(cfg.Hostnames, cfg.Hostnames[0], false)
				lg.Info("certificate renewal", "ok", err == nil, "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func readPassword(stdin bool) (string, error) {
	if stdin {
		s, err := bufio.NewReader(io.LimitReader(os.Stdin, 1024)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(s, "\r\n"), nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("kein Terminal: -password-stdin verwenden")
	}
	ask := func(p string) (string, error) {
		fmt.Fprint(os.Stderr, p)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	a, err := ask(fmt.Sprintf("Neues Passwort (mindestens %d Zeichen): ", auth.MinPassword))
	if err != nil {
		return "", err
	}
	b, err := ask("Passwort wiederholen: ")
	if err != nil {
		return "", err
	}
	if a != b {
		return "", errors.New("die Passwörter stimmen nicht überein")
	}
	return a, nil
}

func userCmd(cfg *config.Config, sub string, args []string) error {
	if err := drop(cfg); err != nil {
		return err
	}
	st, err := auth.OpenStore(app.StateDir(cfg))
	if err != nil {
		return err
	}
	if sub == "list" {
		l, err := st.List()
		for _, u := range l {
			fmt.Printf("%s\t%s\tEinmalcode: %t\n", u.Name, u.Role, u.TOTP != "")
		}
		return err
	}
	if len(args) == 0 {
		return errors.New("Benutzername fehlt") //nolint:staticcheck // German noun
	}
	name := args[0]
	fs := flag.NewFlagSet(sub, flag.ContinueOnError)
	role := fs.String("role", "admin", "admin, operator oder viewer")
	stdin := fs.Bool("password-stdin", false, "Passwort von der Standardeingabe lesen")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch sub {
	case "add":
		if _, exists := st.Get(name); exists {
			return fmt.Errorf("das Konto %q gibt es bereits", name)
		}
		pw, err := readPassword(*stdin)
		if err != nil {
			return err
		}
		err = st.Add(name, auth.Role(*role), pw)
		if err == nil {
			fmt.Printf("Konto %s (%s) angelegt.\n", name, *role)
		}
		return err
	case "passwd":
		pw, err := readPassword(*stdin)
		if err != nil {
			return err
		}
		return st.SetPassword(name, pw)
	case "totp-off":
		return st.SetTOTP(name, "", "")
	case "remove":
		return st.Remove(name)
	}
	return errors.New("unbekannter Befehl: user " + sub)
}

func certCmd(cfg *config.Config, sub string, args []string) error {
	f, err := certFiles(cfg)
	if err != nil {
		return err
	}
	switch sub {
	case "issue":
		if err := f.Issue(cfg.Hostnames, cfg.Hostnames[0], len(args) > 0 && args[0] == "-new-ca"); err != nil {
			return err
		}
	case "show":
	default:
		return errors.New("unbekannter Befehl: cert " + sub)
	}
	for _, p := range []string{f.CACert, f.Cert} {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		c, err := tlsca.Parse(b)
		if err != nil {
			return err
		}
		fmt.Printf("%s\n  gültig bis: %s\n", c.Subject.CommonName, c.NotAfter.Format("02.01.2006"))
		if p == f.CACert {
			fmt.Printf("  SHA-256: %s\n", tlsca.Fingerprint(c))
		}
	}
	return nil
}

func backupCmd(ctx context.Context, cfg *config.Config, sub string, args []string) error {
	if sub == "restore-state" {
		if len(args) != 2 {
			return errors.New("ARCHIV und ZIEL angeben")
		}
		return backup.ExtractState(args[0], args[1])
	}
	if err := drop(cfg); err != nil {
		return err
	}
	fm, err := files.New(cfg, filepath.Join(cfg.DataDir, "versions"))
	if err != nil {
		return err
	}
	m := &backup.Manager{Cfg: cfg, Dir: filepath.Join(cfg.DataDir, "backups"), State: app.StateDir(cfg), Files: fm}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	switch sub {
	case "create":
		set := backup.StateSet
		if len(args) > 0 {
			set = args[0]
		}
		i, err := m.Create(ctx, set, "manual", false)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d Dateien, %d Bytes, geprüft\n", filepath.Join(m.Dir, i.ID+".tar.gz"), i.Files, i.Archive)
		return nil
	case "list":
		l, err := m.List()
		for _, i := range l {
			fmt.Printf("%s\t%d Dateien\t%d Bytes\n", i.ID, i.Files, i.Archive)
		}
		return err
	}
	return errors.New("unbekannter Befehl: backup " + sub)
}

// health contacts the first listener and checks the certificate like a client.
func health(ctx context.Context, cfg *config.Config) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addr := cfg.Listen[0]
	scheme := "http"
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		h, p, _ := net.SplitHostPort(addr)
		if ip := net.ParseIP(h); ip != nil && ip.IsUnspecified() {
			h = "127.0.0.1"
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(h, p))
	}}
	host := cfg.Hostnames[0]
	if cfg.TLS != nil {
		scheme = "https"
		tr.TLSClientConfig = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		if cfg.TLS.CA != "" {
			b, err := os.ReadFile(cfg.TLS.CA)
			if err != nil {
				return err
			}
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM(b)
			tr.TLSClientConfig.RootCAs = pool
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+host+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unerwartete Antwort: %s", resp.Status)
	}
	fmt.Println("ServerDeck antwortet.")
	return nil
}
