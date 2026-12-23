package ddpai

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// InstallationID is a DVR-owned identifier, not a vehicle VIN or a phone
// identity. Persist it on first use, like the APK's saved installation ID.
func InstallationID(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		id := strings.TrimSpace(string(b))
		if !clockInstallationID.MatchString(id) {
			return "", errors.New("盯盯拍客户端标识无效")
		}
		return id, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b[:])
	f, err := os.CreateTemp(filepath.Dir(path), ".ddpai-id-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(id + "\n"); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// Atomic publication without replacing another concurrently created identity.
	if err := os.Link(f.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return InstallationID(path)
		}
		return "", err
	}
	return id, nil
}

// APDefaultCredentials uses the documented public device-protocol defaults
// also initialized by all Device constructors in official APK 8.2.10.1214.
// They are not a cloud account or vendor-private client credential. A device
// can decline them; do not guess alternate passwords.
func APDefaultCredentials(ap AP, installationID string) Credentials {
	if installationID == "" {
		return Credentials{SSID: ap.SSID, BSSID: ap.BSSID}
	}
	return Credentials{SSID: ap.SSID, BSSID: ap.BSSID, User: "admin", Password: "admin",
		ClockClientID: installationID, ClientID: installationID + dvrClientNamespace}
}
