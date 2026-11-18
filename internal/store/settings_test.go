package store

import (
	"path/filepath"
	"testing"
)

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	got, err := st.GetSetting("panel_name")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("empty want, got %q", got)
	}
	if err := st.SetSetting("panel_name", "运维面板"); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetSetting("panel_name")
	if err != nil {
		t.Fatal(err)
	}
	if got != "运维面板" {
		t.Fatalf("got %q", got)
	}
	if err := st.SetSetting("panel_name", "LitePanel"); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetSetting("panel_name")
	if err != nil {
		t.Fatal(err)
	}
	if got != "LitePanel" {
		t.Fatalf("got %q", got)
	}
}
