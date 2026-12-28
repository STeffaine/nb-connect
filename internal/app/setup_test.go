package app

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/steffaine/nb-connect/internal/config"
)

func TestSetupFlag(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	credentialsPath := filepath.Join(dir, "credentials.yaml")
	t.Setenv("NBCON_CREDENTIALS", "")
	t.Setenv("NBCON_CACHE", filepath.Join(dir, "services.json"))

	run := func(answer string) string {
		t.Helper()
		command := newRootCommand(dependencies{})
		var stderr bytes.Buffer
		command.SetIn(strings.NewReader(answer))
		command.SetErr(&stderr)
		command.SetArgs([]string{"--setup", "--config", configPath})
		if err := command.ExecuteContext(context.Background()); err != nil {
			t.Fatal(err)
		}
		return stderr.String()
	}

	run("y\n")
	if _, err := os.Stat(credentialsPath); err != nil {
		t.Fatal(err)
	}
	if output := run("y\n"); strings.Count(output, "already exists") != 2 || strings.Contains(output, "[y/N]") {
		t.Fatalf("output with existing files = %q", output)
	}
}

func TestMissingFilesPrompt(t *testing.T) {
	for _, tc := range []struct {
		name           string
		answer         string
		interactive    bool
		existingConfig bool
		wantPrompt     bool
		wantCreated    bool
	}{
		{name: "accepted", answer: "y\n", interactive: true, wantPrompt: true, wantCreated: true},
		{name: "only credentials missing", answer: "YES\n", interactive: true, existingConfig: true, wantPrompt: true, wantCreated: true},
		{name: "declined by default", answer: "\n", interactive: true, wantPrompt: true},
		{name: "not a terminal", answer: "y\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "nb-connect")
			configPath := filepath.Join(dir, "config.yaml")
			credentialsPath := filepath.Join(dir, "credentials.yaml")
			t.Setenv("NBCON_CREDENTIALS", "")
			if tc.existingConfig {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(configPath, []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			command := newRootCommand(dependencies{
				loadConfig:      config.Load,
				loadCredentials: config.LoadCredentials,
				isInteractive:   func(io.Reader) bool { return tc.interactive },
			})
			var stderr bytes.Buffer
			command.SetIn(strings.NewReader(tc.answer))
			command.SetOut(io.Discard)
			command.SetErr(&stderr)
			command.SetArgs([]string{"sync", "--config", configPath, "--cache", filepath.Join(dir, "services.json")})

			err := command.ExecuteContext(context.Background())
			if (err == nil) != tc.wantCreated {
				t.Fatalf("error = %v, want created %t", err, tc.wantCreated)
			}
			if got := strings.Contains(stderr.String(), "[y/N]"); got != tc.wantPrompt {
				t.Fatalf("prompted = %t, want %t: %q", got, tc.wantPrompt, stderr.String())
			}
			info, statErr := os.Stat(credentialsPath)
			if (statErr == nil) != tc.wantCreated {
				t.Fatalf("credentials stat error = %v, want created %t", statErr, tc.wantCreated)
			}
			if !tc.wantCreated {
				return
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("credentials mode = %v, want private", info.Mode().Perm())
			}
			if _, err := config.LoadCredentials(credentialsPath); err != nil {
				t.Fatal(err)
			}
			if tc.existingConfig {
				if contents, err := os.ReadFile(configPath); err != nil || string(contents) != "keep" {
					t.Fatalf("existing config = %q, %v", contents, err)
				}
			} else if _, err := config.Load(configPath); err != nil {
				t.Fatal(err)
			}
		})
	}
}
