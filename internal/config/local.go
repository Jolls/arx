package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const localConfigPath = "config/local.json"

// LocalConfig holds shared, user-agnostic overrides saved in the exe-adjacent
// config/local.json. This file is gitignored. Per-user secrets (DB passwords,
// session secret) live separately in SecretsConfig so they are not shared when
// the exe runs from a shared folder (#732).
type LocalConfig struct {
	DBServer          string `json:"db_server"`
	DBName            string `json:"db_name"`
	DBUser            string `json:"db_user"`
	DBSSLMode         string `json:"db_sslmode,omitempty"`
	DocControlRoot    string `json:"doc_control_root"`
	POFolderRoot      string `json:"po_folder_root"`
	SupplierFilesRoot string `json:"supplier_files_root"`
	ImageRoot         string `json:"image_root"`
	DebugMode         bool   `json:"debug_mode"`
	TestMode          *bool  `json:"test_mode,omitempty"`
	TestDBServer      string `json:"test_db_server,omitempty"`
	TestDBName        string `json:"test_db_name,omitempty"`
	TestDBUser        string `json:"test_db_user,omitempty"`
	TestDBSSLMode     string `json:"test_db_sslmode,omitempty"`
}

// ErrCorrupt marks a config file that exists but is not valid JSON. The JSON error
// itself is dropped: it can quote bytes of the file, and these files hold secrets.
var ErrCorrupt = errors.New("not valid JSON")

// LoadLocal reads config/local.json. A missing file yields an empty config.
func LoadLocal() (*LocalConfig, error) {
	data, err := os.ReadFile(localConfigPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		return &LocalConfig{}, nil
	}
	var lc LocalConfig
	if err := json.Unmarshal(data, &lc); err != nil {
		return nil, fmt.Errorf("%s: %w", localConfigPath, ErrCorrupt)
	}
	return &lc, nil
}

func SaveLocal(lc *LocalConfig) error {
	if err := os.MkdirAll("config", 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(lc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(localConfigPath, data, 0600)
}

// SaveLocalAfterLoad writes lc for a Settings save, given the error LoadLocal returned.
// A corrupt file is first renamed to local.bad.json in the same folder. Any other load
// error is returned and nothing is written: the file exists but could not be read, so
// overwriting it could lose its contents.
func SaveLocalAfterLoad(lc *LocalConfig, loadErr error) error {
	if err := setAsideCorrupt(localConfigPath, loadErr); err != nil {
		return err
	}
	return SaveLocal(lc)
}

// setAsideCorrupt prepares path for a rewrite after a load that returned loadErr: nil
// does nothing, ErrCorrupt renames the file to local.bad.json in its folder (replacing an
// older one), and any other error is returned unchanged.
func setAsideCorrupt(path string, loadErr error) error {
	if loadErr == nil {
		return nil
	}
	if !errors.Is(loadErr, ErrCorrupt) {
		return loadErr
	}
	return os.Rename(path, filepath.Join(filepath.Dir(path), "local.bad.json"))
}
