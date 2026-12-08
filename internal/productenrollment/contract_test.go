// SPDX-License-Identifier: AGPL-3.0-only

package productenrollment

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (Descriptor, *ecdsa.PrivateKey, *ecdsa.PrivateKey, SignedGrant) {
	t.Helper()
	device, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	issuer, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&device.PublicKey)
	d := Descriptor{Version: 1, RequestID: "req_fixture", ProjectID: "p_test", ApplicationID: "a_test", Package: "org.example.app", Certificate: strings.Repeat("a", 64), Provider: "native-default", PublicKey: base64.StdEncoding.EncodeToString(pub), Instance: "instance_1"}
	raw, _ := json.Marshal(d)
	now := time.Now()
	g := Grant{1, d.ProjectID, d.ApplicationID, d.Provider, d.RequestID, Hash(raw), "grant_fixture", now.Unix() - 1, now.Unix() + 60}
	s, e := SignGrant(g, issuer)
	if e != nil {
		t.Fatal(e)
	}
	return d, device, issuer, s
}
func TestGrantScopeAndProof(t *testing.T) {
	d, key, issuer, s := fixture(t)
	raw, _ := json.Marshal(d)
	if _, e := VerifyGrant(s, &issuer.PublicKey, d, Hash(raw), time.Now(), true); e != nil {
		t.Fatal(e)
	}
	other := d
	other.ApplicationID = "a_other"
	if _, e := VerifyGrant(s, &issuer.PublicKey, other, Hash(raw), time.Now(), true); e == nil {
		t.Fatal("cross application grant accepted")
	}
	if _, e := VerifyGrant(s, &issuer.PublicKey, d, Hash(raw), time.Now().Add(time.Hour), true); e == nil {
		t.Fatal("expired grant accepted")
	}
	nonce := make([]byte, 32)
	rand.Read(nonce)
	h := sha256.Sum256(nonce)
	sig, _ := ecdsa.SignASN1(rand.Reader, key, h[:])
	if !VerifyProof(&key.PublicKey, base64.StdEncoding.EncodeToString(nonce), base64.StdEncoding.EncodeToString(sig)) {
		t.Fatal("proof rejected")
	}
	nonce[0] ^= 1
	if VerifyProof(&key.PublicKey, base64.StdEncoding.EncodeToString(nonce), base64.StdEncoding.EncodeToString(sig)) {
		t.Fatal("wrong nonce accepted")
	}
}
func TestStrictJSON(t *testing.T) {
	for _, v := range []string{`{"x":1,"x":2}`, `{"x":{"v":1,"v":2}}`, `{"unknown":1}`, `{} {}`, `[]`} {
		var target struct {
			X int `json:"x"`
		}
		if StrictJSON([]byte(v), &target) == nil {
			t.Fatalf("accepted %s", v)
		}
	}
}
func TestPublicConfig(t *testing.T) {
	raw := []byte(`{"config_version":1,"project":{"project_id":"p"},"application":{"application_id":"a","package_name":"org.example.app","signing_cert_sha256":"` + strings.Repeat("a", 64) + `"},"service":{"provider_id":"native-default","api_version":2},"enrollment":{"endpoint":"https://app.example/grant"},"transport_policy":{"allowed":["native"],"preferred":"native","allow_google_fallback":false}}`)
	var c Config
	if e := StrictJSON(raw, &c); e != nil {
		t.Fatal(e)
	}
	if e := c.Validate(); e != nil {
		t.Fatal(e)
	}
	c.Enrollment.Endpoint = "http://app.example/grant"
	if c.Validate() == nil {
		t.Fatal("insecure endpoint accepted")
	}
}
