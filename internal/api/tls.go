package api

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// buildTLSConfig builds the TLS config: system roots (honours SSL_CERT_FILE),
// plus an optional extra CA file, plus an optional leaf SHA-256 pin.
// A pin is checked in addition to normal verification unless Insecure is set,
// in which case the pin alone authenticates the server.
func buildTLSConfig(cfg ClientConfig) (*tls.Config, error) {
	tc := &tls.Config{InsecureSkipVerify: cfg.Insecure}
	if cfg.CACert != "" {
		pem, err := os.ReadFile(cfg.CACert)
		if err != nil {
			return tc, fmt.Errorf("reading --ca-cert: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return tc, fmt.Errorf("--ca-cert %s contains no valid PEM certificates", cfg.CACert)
		}
		tc.RootCAs = pool
	}
	if cfg.PinSHA256 != "" {
		pin := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(cfg.PinSHA256, "sha256:"), ":", ""))
		if raw, err := hex.DecodeString(pin); err != nil || len(raw) != sha256.Size {
			return tc, fmt.Errorf("--pin-sha256 must be 64 hex characters")
		}
		if cfg.Insecure {
			// we do the verification ourselves via the pin
			tc.InsecureSkipVerify = true
		}
		tc.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("no server certificate presented")
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if hex.EncodeToString(sum[:]) != pin {
				return fmt.Errorf("server certificate does not match pinned SHA-256")
			}
			return nil
		}
	}
	return tc, nil
}
