// SPDX-License-Identifier: Apache-2.0

// Generates public-only test material. Never enroll or reuse the generated key.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

const warning = "TEST ONLY — PUBLIC TEST MATERIAL — NEVER USE IN PRODUCTION"

func main() {
	out := flag.String("out", "", "new JSON output file; never overwrites existing material")
	flag.Parse()
	if *out == "" {
		panic("--out is required")
	}
	if err := generate(*out); err != nil {
		fmt.Fprintln(os.Stderr, "test vector generation failed:", err)
		os.Exit(1)
	}
}

func generate(out string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	wrong, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	digest := sha256.Sum256(nonce)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		return err
	}
	wrongSig, err := ecdsa.SignASN1(rand.Reader, wrong, digest[:])
	if err != nil {
		return err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	enc := base64.StdEncoding.EncodeToString
	id := "dev_public_test_20261208_p256"
	hello, err := json.Marshal(map[string]any{"hello": map[string]any{"device_id": id, "protocol_version": 2}})
	if err != nil {
		return err
	}
	auth, err := json.Marshal(map[string]any{"authenticate": map[string]any{"device_id": id, "nonce": enc(nonce), "signature": enc(sig), "last_acked_sequence": 0}})
	if err != nil {
		return err
	}
	vector := map[string]any{
		"description":      warning,
		"provenance":       map[string]any{"purpose": "New synthetic public conformance test, not derived from historical key material", "generator": "tools/verification/testvector/main.go", "libraries": "Go standard library crypto/ecdsa, elliptic.P256, crypto/rand, crypto/sha256, crypto/x509", "generated_for_release": "2026-12-08", "operational_registration": "NONE: generation writes one local JSON file only; no network, repository or registration API calls"},
		"protocol_version": 2, "device_id": id,
		"public_key_encoding": "base64(SPKI DER)", "public_key_base64": enc(public),
		"private_key_encoding": "base64(PKCS8 DER); intentionally public test key", "private_key_pkcs8_base64": enc(private),
		"challenge_encoding": "base64(32 random bytes)", "challenge_base64": enc(nonce),
		"signature_algorithm": "ECDSA P-256 with SHA-256", "signature_encoding": "base64(ASN.1 DER ECDSA signature)",
		"signature_base64": enc(sig), "wrong_key_signature_base64": enc(wrongSig),
		"canonicalization": "Verify ASN.1 ECDSA over SHA-256 of the decoded nonce bytes; JSON serialization is not signed.",
		"hello_json":       string(hello), "authenticate_json": string(auth),
		"cases": []map[string]any{
			{"name": "valid", "expected": "PASS"},
			{"name": "wrong_device_id", "expected": "FAIL_CHALLENGE"},
			{"name": "wrong_public_key_signature", "expected": "FAIL_SIGNATURE"},
			{"name": "modified_challenge", "expected": "FAIL_CHALLENGE"},
			{"name": "malformed_signature", "expected": "FAIL_SIGNATURE"},
			{"name": "replay", "expected": "FIRST_PASS_SECOND_FAIL_CHALLENGE"},
		},
	}
	raw, err := json.MarshalIndent(vector, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Clean(out), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err = file.Write(append(raw, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
