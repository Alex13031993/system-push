// SPDX-License-Identifier: AGPL-3.0-only

// Package productenrollment implements authorized, idempotent product enrollment.
// It does not reconstruct an unknown historical sequence stream.
package productenrollment

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"time"
)

var ErrResourceExhausted = errors.New("resource exhausted")
var ErrDenied = errors.New("enrollment denied")
var ErrRecoveryRequired = errors.New("identity recovery required")
var ErrGrantExpired = errors.New("registration grant renewal required")
var ErrConflict = errors.New("registration conflict")
var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var packageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
var fingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Config is public APK configuration. It never contains a device ID or credential.
type Config struct {
	Version int `json:"config_version"`
	Project struct {
		ID string `json:"project_id"`
	} `json:"project"`
	Application struct {
		ID          string `json:"application_id"`
		Package     string `json:"package_name"`
		Certificate string `json:"signing_cert_sha256"`
	} `json:"application"`
	Service struct {
		Provider   string `json:"provider_id"`
		APIVersion int    `json:"api_version"`
	} `json:"service"`
	Enrollment struct {
		Endpoint string `json:"endpoint"`
	} `json:"enrollment"`
	Policy struct {
		Allowed        []string `json:"allowed"`
		Preferred      string   `json:"preferred"`
		GoogleFallback bool     `json:"allow_google_fallback"`
	} `json:"transport_policy"`
}

func (c Config) Validate() error {
	if c.Version != 1 || !identifier.MatchString(c.Project.ID) || !identifier.MatchString(c.Application.ID) || !packageName.MatchString(c.Application.Package) || !fingerprint.MatchString(c.Application.Certificate) || !identifier.MatchString(c.Service.Provider) || c.Service.APIVersion != 2 {
		return ErrDenied
	}
	u, e := url.Parse(c.Enrollment.Endpoint)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return ErrDenied
	}
	if len(c.Policy.Allowed) == 0 || len(c.Policy.Allowed) > 3 {
		return ErrDenied
	}
	seen := map[string]bool{}
	for _, p := range c.Policy.Allowed {
		if p != "native" && p != "companion" && p != "gms_bridge" {
			return ErrDenied
		}
		if seen[p] {
			return ErrDenied
		}
		seen[p] = true
	}
	if !seen[c.Policy.Preferred] || (!c.Policy.GoogleFallback && c.Policy.Preferred == "gms_bridge") {
		return ErrDenied
	}
	return nil
}

// Descriptor is generated and durably retained by Core, never accepted as caller identity.
type Descriptor struct {
	Version       int    `json:"version"`
	RequestID     string `json:"request_id"`
	ProjectID     string `json:"project_id"`
	ApplicationID string `json:"application_id"`
	Package       string `json:"package_name"`
	Certificate   string `json:"signing_cert_sha256"`
	Provider      string `json:"provider_id"`
	PublicKey     string `json:"device_public_key"`
	DeviceID      string `json:"device_id"`
	Instance      string `json:"instance_id"`
	Generation    string `json:"server_generation"`
}

func (d Descriptor) Validate() error {
	if d.Version != 1 || !identifier.MatchString(d.RequestID) || !identifier.MatchString(d.ProjectID) || !identifier.MatchString(d.ApplicationID) || !packageName.MatchString(d.Package) || !fingerprint.MatchString(d.Certificate) || !identifier.MatchString(d.Provider) || !identifier.MatchString(d.Instance) {
		return ErrDenied
	}
	if d.DeviceID != "" && !identifier.MatchString(d.DeviceID) {
		return ErrDenied
	}
	_, e := PublicKey(d.PublicKey)
	return e
}
func DecodeDescriptor(encoded string) (Descriptor, []byte, error) {
	var d Descriptor
	raw, e := base64.RawURLEncoding.DecodeString(encoded)
	if e != nil || len(raw) > 8192 {
		return d, nil, ErrDenied
	}
	if e = StrictJSON(raw, &d); e != nil {
		return d, nil, e
	}
	return d, raw, d.Validate()
}
func Hash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func NewID(prefix string) string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

type Grant struct {
	Version       int    `json:"version"`
	ProjectID     string `json:"project_id"`
	ApplicationID string `json:"application_id"`
	Audience      string `json:"audience"`
	RequestID     string `json:"request_id"`
	Digest        string `json:"request_digest"`
	ID            string `json:"grant_id"`
	NotBefore     int64  `json:"not_before"`
	ExpiresAt     int64  `json:"expires_at"`
}
type SignedGrant struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func SignGrant(g Grant, key *ecdsa.PrivateKey) (SignedGrant, error) {
	var out SignedGrant
	if key == nil || key.Curve != elliptic.P256() {
		return out, ErrDenied
	}
	raw, e := json.Marshal(g)
	if e != nil {
		return out, e
	}
	h := sha256.Sum256(append([]byte("SystemPush enrollment grant v1\x00"), raw...))
	sig, e := ecdsa.SignASN1(rand.Reader, key, h[:])
	if e != nil {
		return out, e
	}
	return SignedGrant{base64.RawURLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(sig)}, nil
}
func VerifyGrant(s SignedGrant, pub *ecdsa.PublicKey, d Descriptor, digest string, now time.Time, checkTime bool) (Grant, error) {
	var g Grant
	raw, e := base64.RawURLEncoding.DecodeString(s.Payload)
	if e != nil || len(raw) > 4096 {
		return g, ErrDenied
	}
	sig, e := base64.RawURLEncoding.DecodeString(s.Signature)
	if e != nil || len(sig) > 128 {
		return g, ErrDenied
	}
	h := sha256.Sum256(append([]byte("SystemPush enrollment grant v1\x00"), raw...))
	if pub == nil || pub.Curve != elliptic.P256() || !ecdsa.VerifyASN1(pub, h[:], sig) {
		return g, ErrDenied
	}
	if StrictJSON(raw, &g) != nil || g.Version != 1 || g.ProjectID != d.ProjectID || g.ApplicationID != d.ApplicationID || g.Audience != d.Provider || g.RequestID != d.RequestID || g.Digest != digest || !identifier.MatchString(g.ID) || g.NotBefore < 0 || g.ExpiresAt <= 0 || g.ExpiresAt <= g.NotBefore || g.ExpiresAt-g.NotBefore > 300 {
		return g, ErrDenied
	}
	if checkTime && (now.Unix() < g.NotBefore || now.Unix() >= g.ExpiresAt) {
		return g, ErrDenied
	}
	return g, nil
}
func PublicKey(s string) (*ecdsa.PublicKey, error) {
	raw, e := base64.StdEncoding.DecodeString(s)
	if e != nil || len(raw) > 256 || base64.StdEncoding.EncodeToString(raw) != s {
		return nil, ErrDenied
	}
	v, e := x509.ParsePKIXPublicKey(raw)
	if e != nil {
		return nil, ErrDenied
	}
	p, ok := v.(*ecdsa.PublicKey)
	if !ok || p.Curve != elliptic.P256() {
		return nil, ErrDenied
	}
	return p, nil
}
func VerifyProof(pub *ecdsa.PublicKey, nonce, proof string) bool {
	n, e := base64.StdEncoding.DecodeString(nonce)
	if e != nil || len(n) != 32 {
		return false
	}
	sig, e := base64.StdEncoding.DecodeString(proof)
	if e != nil || len(sig) > 128 {
		return false
	}
	h := sha256.Sum256(n)
	return ecdsa.VerifyASN1(pub, h[:], sig)
}

// StrictJSON rejects unknown members, duplicate keys at every depth and trailing data.
func StrictJSON(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var walk func() error
	walk = func() error {
		t, e := dec.Token()
		if e != nil {
			return e
		}
		if dl, ok := t.(json.Delim); ok {
			switch dl {
			case '{':
				seen := map[string]bool{}
				for dec.More() {
					k, e := dec.Token()
					if e != nil {
						return e
					}
					s, ok := k.(string)
					if !ok || seen[s] {
						return ErrDenied
					}
					seen[s] = true
					if e = walk(); e != nil {
						return e
					}
				}
				_, e = dec.Token()
				return e
			case '[':
				for dec.More() {
					if e = walk(); e != nil {
						return e
					}
				}
				_, e = dec.Token()
				return e
			default:
				return ErrDenied
			}
		}
		return nil
	}
	if e := walk(); e != nil {
		return ErrDenied
	}
	if _, e := dec.Token(); e != io.EOF {
		return ErrDenied
	}
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if e := dec.Decode(out); e != nil {
		return fmt.Errorf("invalid enrollment data: %w", ErrDenied)
	}
	return nil
}
