// SPDX-License-Identifier: AGPL-3.0-only

package admincli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"pushservice/internal/core"
)

const maxPublicKeyFileBytes = core.MaxEncodedPublicKeyBytes + 1

type deviceService interface {
	Register(context.Context, core.RegisterDevice) (core.Device, error)
	Activate(context.Context, string) error
	BindInstallation(context.Context, string, string) error
}

type output struct {
	DeviceID        string `json:"device_id"`
	Status          string `json:"status"`
	PublicKeySHA256 string `json:"public_key_sha256,omitempty"`
}

// Run executes the local administrative device-provisioning interface.
func Run(ctx context.Context, args []string, stdout io.Writer, service deviceService) error {
	if len(args) == 0 {
		return errors.New("command required: register, activate or bind")
	}
	switch args[0] {
	case "register":
		flags := flag.NewFlagSet("register", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		path := flags.String("public-key-file", "", "file containing Base64 X.509 P-256 public key")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *path == "" {
			return errors.New("register requires exactly --public-key-file")
		}
		encoded, err := readBoundedFile(*path)
		if err != nil {
			return err
		}
		device, err := service.Register(ctx, core.RegisterDevice{PublicKey: encoded})
		if err != nil {
			return err
		}
		der, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return fmt.Errorf("decode registered public key: %w", err)
		}
		digest := sha256.Sum256(der)
		return json.NewEncoder(stdout).Encode(output{
			DeviceID: device.ID, Status: device.Status,
			PublicKeySHA256: hex.EncodeToString(digest[:]),
		})
	case "activate":
		flags := flag.NewFlagSet("activate", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		deviceID := flags.String("device-id", "", "server-issued device identifier")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *deviceID == "" {
			return errors.New("activate requires exactly --device-id")
		}
		if err := service.Activate(ctx, *deviceID); err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(output{DeviceID: *deviceID, Status: "active"})
	case "bind":
		flags := flag.NewFlagSet("bind", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		deviceID := flags.String("device-id", "", "server-issued device identifier")
		installationID := flags.String("installation-id", "", "installation identifier")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *deviceID == "" || *installationID == "" {
			return errors.New("bind requires exactly --device-id and --installation-id")
		}
		if err := service.BindInstallation(ctx, *deviceID, *installationID); err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]string{
			"device_id": *deviceID, "installation_id": *installationID, "status": "bound",
		})
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func readBoundedFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open public key: %w", err)
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxPublicKeyFileBytes))
	if err != nil {
		return "", fmt.Errorf("read public key: %w", err)
	}
	if len(content) > core.MaxEncodedPublicKeyBytes {
		return "", fmt.Errorf("public key exceeds %d bytes", core.MaxEncodedPublicKeyBytes)
	}
	for len(content) > 0 && (content[len(content)-1] == '\n' || content[len(content)-1] == '\r') {
		content = content[:len(content)-1]
	}
	return string(content), nil
}
