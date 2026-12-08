// SPDX-License-Identifier: AGPL-3.0-only

package devicekey

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
)

var ErrInvalidPublicKey = errors.New("invalid ECDSA P-256 public key")

func ParsePublicKey(encoded string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrInvalidPublicKey
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, ErrInvalidPublicKey
	}
	publicKey, ok := parsed.(*ecdsa.PublicKey)
	if !ok || publicKey.Curve != elliptic.P256() || !publicKey.Curve.IsOnCurve(publicKey.X, publicKey.Y) {
		return nil, ErrInvalidPublicKey
	}
	return publicKey, nil
}

func Verify(publicKey *ecdsa.PublicKey, challenge, signature []byte) bool {
	digest := sha256.Sum256(challenge)
	return ecdsa.VerifyASN1(publicKey, digest[:], signature)
}
