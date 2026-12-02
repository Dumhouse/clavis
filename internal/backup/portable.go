package backup

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dumhouse/clavis/internal/crypto"
)

// PortableMagic distinguishes secret archives from instance database backups.
const PortableMagic = "CLVPORT1\n"

const MaxPortableSize = 32 << 20

type PortableSecret struct {
	Key       string     `json:"key"`
	Value     string     `json:"value"`
	Kind      string     `json:"kind"`
	Comment   string     `json:"comment,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Folder    string     `json:"folder,omitempty"`
	Tags      []string   `json:"tags,omitempty"`
}

type PortableEnvironment struct {
	Slug    string           `json:"slug"`
	Secrets []PortableSecret `json:"secrets"`
}

type PortableProject struct {
	Org          string                `json:"org"`
	Project      string                `json:"project"`
	Environments []PortableEnvironment `json:"environments"`
}

func portableKey(recoveryKey string) (crypto.Key, error) {
	if len(recoveryKey) != 64 {
		return crypto.Key{}, fmt.Errorf("enter a 64-character hexadecimal recovery key")
	}
	raw, err := hex.DecodeString(recoveryKey)
	if err != nil {
		return crypto.Key{}, fmt.Errorf("enter a 64-character hexadecimal recovery key")
	}
	defer clear(raw)
	return crypto.NewKeyFromBytes(raw)
}

// ValidateRecoveryKey checks the encoded key without retaining the key material.
func ValidateRecoveryKey(recoveryKey string) error {
	key, err := portableKey(recoveryKey)
	key.Zero()
	return err
}

func SealPortable(recoveryKey string, projects []PortableProject) ([]byte, error) {
	key, err := portableKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	defer key.Zero()
	raw, err := json.Marshal(projects)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if len(raw) > MaxPortableSize-1024 {
		return nil, fmt.Errorf("portable archive is too large; back up one project at a time")
	}
	data, err := key.Encrypt(1, raw, []byte(PortableMagic))
	if err != nil {
		return nil, err
	}
	return append([]byte(PortableMagic), data...), nil
}

func OpenPortable(recoveryKey string, data []byte) ([]PortableProject, error) {
	key, err := portableKey(recoveryKey)
	if err != nil {
		return nil, err
	}
	defer key.Zero()
	payload, ok := bytes.CutPrefix(data, []byte(PortableMagic))
	if !ok || len(data) > MaxPortableSize {
		return nil, fmt.Errorf("invalid or oversized portable Clavis archive")
	}
	raw, _, err := key.Decrypt(payload, []byte(PortableMagic))
	if err != nil {
		return nil, fmt.Errorf("cannot open archive with this recovery key")
	}
	defer raw.Zero()
	var projects []PortableProject
	if err := json.Unmarshal(raw, &projects); err != nil {
		return nil, fmt.Errorf("invalid archive contents")
	}
	return projects, nil
}
