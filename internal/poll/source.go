package poll

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/config"
	"github.com/hutchx86/diy-orchestrator/internal/info"
)

// Source fetches one DeviceInfo. The HTTP implementation is used in production;
// the mock implementation is used for local UI work.
type Source interface {
	Fetch(ctx context.Context, t config.Target) (info.DeviceInfo, error)
}

// HTTPSource fetches /api/v1/info over HTTP(S).
type HTTPSource struct {
	Timeout time.Duration
}

// Fetch requests one target and validates the payload.
func (s HTTPSource) Fetch(ctx context.Context, t config.Target) (info.DeviceInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.InfoURL(), nil)
	if err != nil {
		return info.DeviceInfo{}, fmt.Errorf("%s: build request: %w", t.Name, err)
	}
	req.Header.Set("Accept", "application/json")
	if tok := t.Token(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := s.client(t).Do(req)
	if err != nil {
		return info.DeviceInfo{}, fmt.Errorf("%s: %w", t.Name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return info.DeviceInfo{}, fmt.Errorf("%s: HTTP %d: %s", t.Name, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var d info.DeviceInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&d); err != nil {
		return info.DeviceInfo{}, fmt.Errorf("%s: decode: %w", t.Name, err)
	}
	if err := d.Validate(); err != nil {
		return info.DeviceInfo{}, fmt.Errorf("%s: invalid payload: %w", t.Name, err)
	}
	if d.CollectedAt.IsZero() {
		d.CollectedAt = time.Now().UTC()
	}
	return d, nil
}

func (s HTTPSource) client(t config.Target) *http.Client {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if t.CASHA256 == "" {
		return &http.Client{Timeout: timeout}
	}
	pin := normalizePin(t.CASHA256)
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			// The daemons use self-signed certificates; the pin below is the
			// trust anchor. Chain verification is deliberately replaced, not
			// skipped silently.
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if len(raw) == 0 {
					return fmt.Errorf("%s: no peer certificate", t.Name)
				}
				sum := sha256.Sum256(raw[0])
				got := hex.EncodeToString(sum[:])
				if subtle.ConstantTimeCompare([]byte(got), []byte(pin)) != 1 {
					return fmt.Errorf("%s: certificate pin mismatch", t.Name)
				}
				return nil
			},
		},
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

func normalizePin(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "sha256:")
	p = strings.NewReplacer(":", "", " ", "").Replace(p)
	return p
}
