// Command diy-host reports one Linux host to the orchestrator and polls the
// control channel for agent updates and integration deployments.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/hostagent"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var (
		endpoint   = flag.String("endpoint", "", "orchestrator base URL (or DIY_ORCHESTRATOR_ENDPOINT)")
		reportKey  = flag.String("report-key", "", "report key (or DIY_ORCHESTRATOR_KEY)")
		controlKey = flag.String("control-key", "", "control key (or DIY_ORCHESTRATOR_CONTROL_KEY)")
		interval   = flag.Duration("interval", 5*time.Second, "report interval")
		stateDir   = flag.String("state-dir", "", "state directory (default: $XDG_STATE_HOME/diy-host)")
		retryNow   = flag.Bool("retry", false, "wake a running agent to report and poll immediately (pass the agent's -state-dir), then exit")
		hostname   = flag.String("hostname", "", "hostname override")
		version    = flag.String("version", "dev", "agent version")
		caFile     = flag.String("ca", "", "CA bundle for the orchestrator certificate (or DIY_ORCHESTRATOR_CA)")
		allowPlain = flag.Bool("allow-plaintext", false, "allow updates and installers from an http:// orchestrator, lab networks only (or DIY_HOST_ALLOW_PLAINTEXT=1)")
	)
	flag.Parse()

	if *endpoint == "" {
		*endpoint = os.Getenv("DIY_ORCHESTRATOR_ENDPOINT")
	}
	if *reportKey == "" {
		*reportKey = os.Getenv("DIY_ORCHESTRATOR_KEY")
	}
	if *controlKey == "" {
		*controlKey = os.Getenv("DIY_ORCHESTRATOR_CONTROL_KEY")
	}
	if *caFile == "" {
		*caFile = os.Getenv("DIY_ORCHESTRATOR_CA")
	}
	if !flagSet("allow-plaintext") {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("DIY_HOST_ALLOW_PLAINTEXT"))) {
		case "1", "true", "yes", "on":
			*allowPlain = true
		}
	}
	if !flagSet("interval") {
		if value := strings.TrimSpace(os.Getenv("DIY_ORCHESTRATOR_INTERVAL")); value != "" {
			parsed, err := parseInterval(value)
			if err != nil {
				return fmt.Errorf("DIY_ORCHESTRATOR_INTERVAL: %w", err)
			}
			*interval = parsed
		}
	}
	if *stateDir == "" {
		*stateDir = defaultStateDir()
	}
	if *retryNow {
		if err := hostagent.RequestRetry(*stateDir); err != nil {
			return err
		}
		fmt.Printf("retry requested; the diy-host agent reports within a second (state %s)\n", *stateDir)
		return nil
	}

	if strings.TrimSpace(*endpoint) == "" {
		return errors.New("-endpoint or DIY_ORCHESTRATOR_ENDPOINT is required")
	}
	if strings.TrimSpace(*reportKey) == "" {
		return errors.New("-report-key or DIY_ORCHESTRATOR_KEY is required")
	}
	if *interval <= 0 {
		return fmt.Errorf("-interval must be positive, got %s", *interval)
	}

	host := strings.TrimSpace(*hostname)
	if host == "" {
		var err error
		host, err = os.Hostname()
		if err != nil {
			return fmt.Errorf("hostname: %w", err)
		}
	}
	if host == "" {
		return errors.New("hostname is empty; pass -hostname")
	}

	client, err := newHTTPClient(*caFile)
	if err != nil {
		return err
	}

	agent, err := hostagent.New(hostagent.Config{
		Endpoint:       *endpoint,
		ReportKey:      *reportKey,
		ControlKey:     *controlKey,
		Hostname:       host,
		Version:        *version,
		Address:        detectAddress(*endpoint),
		Interval:       *interval,
		StateDir:       *stateDir,
		CAFile:         *caFile,
		HTTPClient:     client,
		AllowPlaintext: *allowPlain,
	})
	if err != nil {
		return err
	}

	control := "disabled"
	if strings.TrimSpace(*controlKey) != "" {
		control = "enabled"
	}
	log.Printf("diy-host: %s reporting to %s every %s, control %s", host, strings.TrimRight(*endpoint, "/"), *interval, control)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return agent.Run(ctx)
}

func flagSet(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func parseInterval(value string) (time.Duration, error) {
	if d, err := time.ParseDuration(value); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("must be positive, got %q", value)
		}
		return d, nil
	}
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("not a duration or seconds value: %q", value)
	}
	if seconds <= 0 {
		return 0, fmt.Errorf("must be positive, got %q", value)
	}
	return time.Duration(seconds * float64(time.Second)), nil
}

func defaultStateDir() string {
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "diy-host")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".diy-host"
	}
	return filepath.Join(home, ".local", "state", "diy-host")
}

func newHTTPClient(caFile string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read CA: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("parse CA %s: no certificates found", caFile)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}, nil
}

// detectAddress returns the local address the host would use to reach the
// orchestrator. A UDP dial sends no packets; it only asks the routing table.
func detectAddress(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	if host != "" && port != "" {
		conn, err := net.DialTimeout("udp", net.JoinHostPort(host, port), 2*time.Second)
		if err == nil {
			defer conn.Close()
			if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
				return addr.IP.String()
			}
		}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To4()
			if ip == nil || ip.IsLoopback() {
				continue
			}
			return ip.String()
		}
	}
	return ""
}
