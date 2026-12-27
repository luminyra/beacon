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
