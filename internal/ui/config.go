package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// configFile is what the app remembers between runs.
type configFile struct {
	// Subscription is the address last loaded.
	Subscription string `json:"subscription"`
	// Page is the router path to open, so the app starts where it was left.
	Page string `json:"page"`
	// Volume of the player, 0-100.
	Volume float64 `json:"volume"`
	// Muted remembers the last mute choice.
	Muted bool `json:"muted"`
}

// rememberedURL returns the subscription address the last run used.
func (r *Root) rememberedURL() string {
	return r.config().Subscription
}

// config reads the config file, returning an empty one when it is missing
// or unreadable: a corrupt config should start the app, not stop it.
func (r *Root) config() configFile {
	var saved configFile
	body, err := os.ReadFile(r.configPath())
	if err != nil {
		return saved
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		return configFile{}
	}
	return saved
}

// saveURL writes the subscription address, keeping the rest.
func (r *Root) saveURL(rawURL string) error {
	saved := r.config()
	saved.Subscription = rawURL
	return r.writeConfig(saved)
}

// savePage writes the page the app should open next time.
func (r *Root) savePage(path string) error {
	saved := r.config()
	saved.Page = path
	return r.writeConfig(saved)
}

// writeConfig writes the whole config atomically.
//
// A half-written config would lose the subscription address, so the file is
// written beside the real one and renamed over it.
func (r *Root) writeConfig(saved configFile) error {
	path := r.configPath()
	if path == "" {
		return nil
	}
	body, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(temporary, body, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// configPath is where the config lives, or "" without a data directory.
func (r *Root) configPath() string {
	if r.app.Dir == "" {
		return ""
	}
	return r.app.ConfigPath()
}
