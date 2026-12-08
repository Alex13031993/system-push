// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"pushservice/internal/productenrollment"
	"strings"
	"testing"
)

func invoke(t *testing.T, args ...string) error {
	t.Helper()
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = append([]string{"pushctl"}, args...)
	return run()
}
func TestReferenceInitPrivateExclusiveAndUsable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if e := invoke(t, "reference-init", "--out", dir); e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(dir)
	if info.Mode().Perm() != 0700 {
		t.Fatal(info.Mode())
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 6 {
		t.Fatal(len(files), e)
	}
	for _, file := range files {
		path := filepath.Join(dir, file.Name())
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0600 {
			t.Fatal(file.Name(), info.Mode())
		}
		b, _ := os.ReadFile(path)
		if file.Name() == "issuer.pem" {
			block, _ := pem.Decode(b)
			if block == nil {
				t.Fatal("PEM")
			}
			if _, e = x509.ParsePKCS8PrivateKey(block.Bytes); e != nil {
				t.Fatal(e)
			}
		} else {
			encoding := base64.RawURLEncoding
			if file.Name() == "webhook-master-key" {
				encoding = base64.StdEncoding
			}
			raw, e := encoding.DecodeString(string(b))
			if e != nil || len(raw) != 32 {
				t.Fatal(file.Name(), e)
			}
		}
	}
	if e = invoke(t, "reference-init", "--out", dir); e == nil {
		t.Fatal("must not replace identity/secrets")
	}
}
func TestOpenAPIExportExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.json")
	if e := invoke(t, "openapi", "--out", path); e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(path)
	var spec map[string]any
	if e := json.Unmarshal(raw, &spec); e != nil || spec["openapi"] != "3.1.0" {
		t.Fatal(e)
	}
	if e := invoke(t, "openapi", "--out", path); e == nil {
		t.Fatal("overwrite")
	}
	if e := save("relative", nil, 0600); e == nil {
		t.Fatal("relative output")
	}
}

func TestPublicConfigurationAndExclusiveOutputs(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	output := filepath.Join(t.TempDir(), "system-push.json")
	os.Args = []string{"pushctl", "config", "--project", "p", "--application", "a", "--package", "com.test.app", "--certificate", strings.Repeat("a", 64), "--provider", "native-default", "--grant-endpoint", "https://backend.example/grant", "--out", output}
	if e := run(); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(output)
	if e != nil {
		t.Fatal(e)
	}
	var c productenrollment.Config
	if e = productenrollment.StrictJSON(raw, &c); e != nil || c.Validate() != nil {
		t.Fatal("invalid generated configuration", e)
	}
	if e = run(); e == nil {
		t.Fatal("existing configuration overwritten")
	}
	private := filepath.Join(t.TempDir(), "credential")
	if e = save(private, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(private)
	if info.Mode().Perm() != 0600 {
		t.Fatal("unsafe private output permissions")
	}
}
