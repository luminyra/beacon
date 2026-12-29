package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeConfiguration(t *testing.T) {
	t.Setenv("BEACON_DATABASE_URL", "postgres://test")
	cfg, err := readConfig("../../deploy/beacon.example.toml")
	if err != nil || cfg.Database.URL != "postgres://test" || cfg.HTTP.Addr != "127.0.0.1:18094" || len(cfg.Apps) != 1 || cfg.Apps[0].AdminRole != "beacon_admin" {
		t.Fatalf("example configuration not loaded: %v", err)
	}
	t.Setenv("BEACON_DATABASE_URL", "")
	file := filepath.Join(t.TempDir(), "beacon.toml")
	for _, bad := range []string{"[database]\nurl='postgres://test'\nextra='private-line'", "[database]\nurl=private-line", "[database]\nurl=''"} {
		if err := os.WriteFile(file, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := readConfig(file)
		if err == nil || strings.Contains(err.Error(), "private-line") {
			t.Fatal("expected a secret-free error")
		}
	}
}

func TestEnrollmentTOML(t *testing.T) {
	file := filepath.Join(t.TempDir(), "beacon.toml")
	t.Setenv("BEACON_DATABASE_URL", "postgres://test")
	body := "[enrollment]\nadmin_app='ops'\nrole='beacon_provision'\n[[enrollment.targets]]\nid='shop'\nadmin_role='campaigns'\ndestinations=['https://shop.example/']\n"
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(file)
	if err != nil || len(cfg.Apps) != 0 || cfg.Enrollment.AdminApp != "ops" || cfg.Enrollment.Role != "beacon_provision" || len(cfg.Enrollment.Targets) != 1 || cfg.Enrollment.Targets[0].ID != "shop" {
		t.Fatal("nested enrollment configuration did not decode", err)
	}
}

// A broken configuration must never be advertised to tug or systemd.
func TestRefusedStartupDoesNotNotify(t *testing.T) {
	// The macOS Unix socket path limit also applies to the test directory.
	dir, err := os.MkdirTemp("/tmp", "bn-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "n")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("NOTIFY_SOCKET", socket)
	if err := run(t.Context(), filepath.Join(dir, "missing.toml")); err == nil {
		t.Fatal("invalid config started")
	}
	if err := listener.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var msg [32]byte
	if _, _, err := listener.ReadFromUnix(msg[:]); err == nil {
		t.Fatal("unexpected activation notice")
	} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatal(err)
	}
}

func TestDatabaseOverrideAndHTTPDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beacon.toml")
	if err := os.WriteFile(path, []byte("[database]\nurl='postgres://file'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BEACON_DATABASE_URL_FILE", filepath.Join(t.TempDir(), "unused"))
	for _, env := range []string{"", "postgres://override"} {
		t.Setenv("BEACON_DATABASE_URL", env)
		want := env
		if want == "" {
			want = "postgres://file"
		}
		cfg, err := readConfig(path)
		if err != nil || cfg.Database.URL != want || cfg.HTTP.Addr != "127.0.0.1:18094" {
			t.Fatalf("database override or HTTP default changed: %v", err)
		}
	}
}

func TestInvalidSettingsNeverReturnSecrets(t *testing.T) {
	t.Setenv("BEACON_DATABASE_URL", "postgres://private-secret")
	path := filepath.Join(t.TempDir(), "beacon.toml")
	for _, body := range []string{
		"[http]\naddr=''",
		"[http]\naddr=42",
		"[[enrollment.targets]]\nprivate-secret='unexpected'",
		"[[apps]]\nprivate-secret='unexpected'",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := readConfig(path)
		if err == nil || strings.Contains(err.Error(), "private-secret") || cfg.Database.URL != "" {
			t.Fatal("expected secret-free rejection")
		}
	}
}
