package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// ThemeSystem follows the OS appearance.
	ThemeSystem = "system"
	// ThemeLight forces light mode.
	ThemeLight = "light"
	// ThemeDark forces dark mode.
	ThemeDark = "dark"
)

// Settings holds persisted desktop application preferences.
type Settings struct {
	Theme string `json:"theme"`
}

// IsValidTheme reports whether theme is a supported appearance mode.
func IsValidTheme(theme string) bool {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case ThemeSystem, ThemeLight, ThemeDark:
		return true
	default:
		return false
	}
}

// NormalizeTheme returns a canonical theme value, defaulting invalid values to ThemeSystem.
func NormalizeTheme(theme string) string {
	t := strings.ToLower(strings.TrimSpace(theme))
	if IsValidTheme(t) {
		return t
	}
	return ThemeSystem
}

// DefaultSettingsPath returns the default per-user JSON settings path.
func DefaultSettingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "md2html", "settings.json")
}

// SettingsStore manages desktop settings in memory and optionally persists them to disk.
type SettingsStore struct {
	mu       sync.RWMutex
	path     string
	settings Settings
}

// NewSettingsStore loads settings from path if readable; otherwise starts with defaults.
// When path is empty, settings remain in memory only.
func NewSettingsStore(path string) *SettingsStore {
	s := &SettingsStore{
		path:     strings.TrimSpace(path),
		settings: Settings{Theme: ThemeSystem},
	}
	if s.path != "" {
		if data, err := os.ReadFile(s.path); err == nil {
			var loaded Settings
			if err := json.Unmarshal(data, &loaded); err == nil {
				s.settings.Theme = NormalizeTheme(loaded.Theme)
			}
		}
	}
	return s
}

// Get returns a snapshot of the current settings.
func (s *SettingsStore) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// SetTheme validates, updates, and persists the appearance theme.
func (s *SettingsStore) SetTheme(theme string) (Settings, error) {
	t := strings.ToLower(strings.TrimSpace(theme))
	if !IsValidTheme(t) {
		return Settings{}, fmt.Errorf("invalid theme %q: must be system, light, or dark", theme)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	next.Theme = t
	if s.path != "" {
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return Settings{}, err
		}
		data = append(data, '\n')
		if err := writeFileAtomic(s.path, data); err != nil {
			return Settings{}, err
		}
	}
	s.settings = next
	return next, nil
}
