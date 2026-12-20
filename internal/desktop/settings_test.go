package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsStorePersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "md2html", "settings.json")
	store := NewSettingsStore(path)
	if got := store.Get().Theme; got != ThemeSystem {
		t.Fatalf("default theme = %q, want %q", got, ThemeSystem)
	}

	if _, err := store.SetTheme("sepia"); err == nil {
		t.Fatal("expected error for invalid theme")
	}

	updated, err := store.SetTheme("dark")
	if err != nil {
		t.Fatalf("SetTheme(dark) failed: %v", err)
	}
	if updated.Theme != ThemeDark {
		t.Fatalf("updated theme = %q, want %q", updated.Theme, ThemeDark)
	}

	reloaded := NewSettingsStore(path)
	if got := reloaded.Get().Theme; got != ThemeDark {
		t.Fatalf("reloaded theme = %q, want %q", got, ThemeDark)
	}

	updated, err = reloaded.SetTheme("LIGHT")
	if err != nil {
		t.Fatalf("SetTheme(LIGHT) failed: %v", err)
	}
	if updated.Theme != ThemeLight {
		t.Fatalf("updated theme = %q, want %q", updated.Theme, ThemeLight)
	}

	reloaded2 := NewSettingsStore(path)
	if got := reloaded2.Get().Theme; got != ThemeLight {
		t.Fatalf("reloaded2 theme = %q, want %q", got, ThemeLight)
	}
}

func TestSettingsStoreCorruptFileAndMemoryMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{not-json"), 0600); err != nil {
		t.Fatal(err)
	}
	store := NewSettingsStore(path)
	if got := store.Get().Theme; got != ThemeSystem {
		t.Fatalf("corrupt file theme = %q, want %q", got, ThemeSystem)
	}

	mem := NewSettingsStore("")
	if _, err := mem.SetTheme(ThemeDark); err != nil {
		t.Fatalf("in-memory SetTheme failed: %v", err)
	}
	if got := mem.Get().Theme; got != ThemeDark {
		t.Fatalf("in-memory theme = %q, want %q", got, ThemeDark)
	}
}
