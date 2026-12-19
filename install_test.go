package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInstallAndRun(t *testing.T) {
	temp := t.TempDir()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	asset := "schades-" + runtime.GOOS + "-" + runtime.GOARCH + suffix
	binary := filepath.Join(temp, asset)
	output, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}

	assertGreeting := func(t *testing.T, path string) {
		t.Helper()
		cmd := exec.Command(path)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := cmd.Output()
		if err != nil || stderr.Len() != 0 || string(got) != "Hello, world!\n" {
			t.Fatalf("run CLI: %v, stdout %q, stderr %q", err, got, stderr.String())
		}
	}
	t.Run("standalone binary", func(t *testing.T) {
		assertGreeting(t, binary)
	})

	// Serve the real binary at its release asset path with no GitHub credentials.
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+asset {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, binary)
	}))
	defer release.Close()

	runInstaller := func(home, baseURL string) ([]byte, error) {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.Command("powershell.exe", "-NoProfile", "-File", "install.ps1", "-NoPath")
		} else {
			cmd = exec.Command("sh", "install.sh")
		}
		cmd.Env = append(os.Environ(), "HOME="+home, "LOCALAPPDATA="+home, "SCHADES_RELEASE_URL="+baseURL)
		return cmd.CombinedOutput()
	}
	installation := func(t *testing.T) (home, installed string) {
		t.Helper()
		home = filepath.Join(t.TempDir(), "user home")
		installDir := filepath.Join(home, ".local", "bin")
		if runtime.GOOS == "windows" {
			installDir = filepath.Join(home, "schades", "bin")
		}
		return home, filepath.Join(installDir, "schades"+suffix)
	}
	install := func(t *testing.T, home string) {
		t.Helper()
		if output, err := runInstaller(home, release.URL); err != nil {
			t.Fatalf("install CLI: %v\n%s", err, output)
		}
	}

	t.Run("install and reinstall", func(t *testing.T) {
		home, installed := installation(t)
		install(t, home)
		initial, err := os.ReadFile(installed)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(binary)
		if err != nil || !bytes.Equal(initial, want) {
			t.Fatalf("first install did not write the release binary: %v", err)
		}
		if err := os.WriteFile(installed, []byte("old binary"), 0755); err != nil {
			t.Fatalf("simulate an older installation: %v", err)
		}
		install(t, home)
		assertGreeting(t, installed)
	})

	t.Run("failed download preserves installation", func(t *testing.T) {
		home, installed := installation(t)
		install(t, home)
		if output, err := runInstaller(home, release.URL+"/missing"); err == nil {
			t.Fatalf("install unexpectedly succeeded: %s", output)
		}
		assertGreeting(t, installed)
		entries, err := os.ReadDir(filepath.Dir(installed))
		if err != nil || len(entries) != 1 {
			t.Fatalf("expected only the installed binary, got %v: %v", entries, err)
		}
	})
}
