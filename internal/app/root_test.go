package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/steffaine/nb-connect/internal/cache"
	"github.com/steffaine/nb-connect/internal/config"
	"github.com/steffaine/nb-connect/internal/launcher"
	"github.com/steffaine/nb-connect/internal/netbox"
)

func TestVersionFlag(t *testing.T) {
	for _, flag := range []string{"-v", "--version"} {
		t.Run(flag, func(t *testing.T) {
			command := newRootCommand(dependencies{})
			var output bytes.Buffer
			command.SetOut(&output)
			command.SetArgs([]string{flag})

			if err := command.ExecuteContext(context.Background()); err != nil {
				t.Fatal(err)
			}
			if want := "nbcon version " + Version + "\n"; output.String() != want {
				t.Fatalf("version output = %q, want %q", output.String(), want)
			}
		})
	}
}

func TestShowConfig(t *testing.T) {
	dir := t.TempDir()
	writeConfig := func(name, server, ttl string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		content := fmt.Sprintf("netbox:\n  servers:\n    - name: ' %s '\n      url: 'https://example.com///'\n      ssh:\n        default_user: server-user\n        keys:\n          server-user:\n            identity_file: ~/server_key\nssh:\n  default_user: admin\n  keys:\n    admin:\n      identity_file: ~/id_test\ncache:\n  ttl: %s\nfilters:\n  - name: ' test '\n", server, ttl)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	defaultPath := writeConfig("default.yaml", "default", "")
	envPath := writeConfig("env.yaml", "environment", "")
	flagPath := writeConfig("flag.yaml", "flag", "7m")
	t.Setenv("HOME", dir)
	t.Setenv("NBCON_CONFIG", envPath)

	for _, tc := range []struct {
		name       string
		args       []string
		env        string
		wantServer string
		wantTTL    string
	}{
		{name: "flag overrides environment", args: []string{"--config", flagPath}, env: envPath, wantServer: "flag", wantTTL: "7m0s"},
		{name: "connect", args: []string{"connect"}, env: envPath, wantServer: "environment", wantTTL: "15m0s"},
		{name: "environment", env: envPath, wantServer: "environment", wantTTL: "15m0s"},
		{name: "default", env: " ", wantServer: "default", wantTTL: "15m0s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NBCON_CONFIG", tc.env)
			command := newRootCommand(dependencies{
				loadConfig:    config.Load,
				defaultConfig: func() (string, error) { return defaultPath, nil },
			})
			var output bytes.Buffer
			command.SetOut(&output)
			command.SetArgs(append([]string{"--show-config"}, tc.args...))
			if err := command.ExecuteContext(context.Background()); err != nil {
				t.Fatal(err)
			}
			var got struct {
				NetBox config.NetBoxConfig `yaml:"netbox"`
				SSH    config.SSHConfig    `yaml:"ssh"`
				Cache  struct {
					TTL string `yaml:"ttl"`
				} `yaml:"cache"`
				Ping     config.PingConfig     `yaml:"ping"`
				Launcher config.LauncherConfig `yaml:"launcher"`
				Filters  []config.FilterPreset `yaml:"filters"`
			}
			if err := yaml.Unmarshal(output.Bytes(), &got); err != nil {
				t.Fatalf("parse output: %v", err)
			}
			if len(got.NetBox.Servers) != 1 || got.NetBox.Servers[0].Name != tc.wantServer || got.NetBox.Servers[0].URL != "https://example.com" {
				t.Errorf("servers = %#v", got.NetBox.Servers)
			}
			if len(got.NetBox.Servers) == 1 && (got.NetBox.Servers[0].SSH == nil || got.NetBox.Servers[0].SSH.Keys["server-user"].IdentityFile != filepath.Join(dir, "server_key")) {
				t.Errorf("server SSH override = %#v", got.NetBox.Servers[0].SSH)
			}
			if got.Cache.TTL != tc.wantTTL || got.Ping.Count != 4 || !got.Launcher.InfoPanelOpenByDefault {
				t.Errorf("defaults: ttl=%q ping=%d launcher=%v", got.Cache.TTL, got.Ping.Count, got.Launcher.InfoPanelOpenByDefault)
			}
			if got.SSH.Keys["admin"].IdentityFile != filepath.Join(dir, "id_test") || len(got.Filters) != 1 || got.Filters[0].Name != "test" || got.Filters[0].Match != "all" {
				t.Errorf("normalized SSH/filters = %#v / %#v", got.SSH, got.Filters)
			}
			if strings.Contains(output.String(), "token:") {
				t.Errorf("output includes credentials: %s", output.String())
			}
			roundTrip := filepath.Join(t.TempDir(), "output.yaml")
			if err := os.WriteFile(roundTrip, output.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := config.Load(roundTrip); err != nil {
				t.Fatalf("output is not a valid config: %v", err)
			}
		})
	}
}

func TestShowConfigReportsLoadError(t *testing.T) {
	want := errors.New("configuration failed")
	command := newRootCommand(dependencies{
		loadConfig: func(string) (config.Config, error) { return config.Config{}, want },
	})
	command.SetOut(&bytes.Buffer{})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"--show-config", "--config", "missing.yaml"})
	if err := command.ExecuteContext(context.Background()); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

type failingWriter struct{ err error }

func (writer failingWriter) Write([]byte) (int, error) {
	return 0, writer.err
}

func TestShowConfigReportsOutputError(t *testing.T) {
	want := errors.New("output failed")
	command := newRootCommand(dependencies{
		loadConfig: func(string) (config.Config, error) { return config.Config{}, nil },
	})
	command.SetOut(failingWriter{err: want})
	command.SetErr(&bytes.Buffer{})
	command.SetArgs([]string{"--show-config", "--config", "config.yaml"})
	if err := command.ExecuteContext(context.Background()); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func TestSyncAggregatesMultipleNetBoxServers(t *testing.T) {
	newServer := func(target string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch request.URL.Path {
			case "/api/status/":
				writer.WriteHeader(http.StatusOK)
			case "/api/ipam/services/":
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(`{"next":null,"results":[{"name":"sshd","protocol":"ssh","ports":[22],"ipaddresses":[{"address":"192.0.2.10/24"}],"device":{"name":"` + target + `"}}]}`))
			default:
				t.Errorf("unexpected request path %q", request.URL.Path)
				writer.WriteHeader(http.StatusNotFound)
			}
		}))
	}
	production := newServer("production-router")
	defer production.Close()
	lab := newServer("lab-router")
	defer lab.Close()

	credentials := config.Credentials{}
	credentials.NetBox.Servers = map[string]config.NetBoxServerCredentials{
		"production": {Token: "production-token"},
		"lab":        {Token: "lab-token"},
	}
	configuration := config.Config{NetBox: config.NetBoxConfig{Servers: []config.NetBoxServer{{Name: "production", URL: production.URL}, {Name: "lab", URL: lab.URL}}}, Services: config.ServicesConfig{Enabled: []string{"sshd"}}}
	cachePath := filepath.Join(t.TempDir(), "services.json")
	command := newRootCommand(dependencies{
		loadConfig:      func(string) (config.Config, error) { return configuration, nil },
		loadCredentials: func(string) (config.Credentials, error) { return credentials, nil },
		defaultConfig:   func() (string, error) { return "config.yaml", nil },
		defaultCache:    func() (string, error) { return cachePath, nil },
		newClient:       func(url, token string) (*netbox.Client, error) { return netbox.NewClient(url, token, nil) },
		now:             time.Now,
	})
	var output bytes.Buffer
	command.SetOut(&output)
	command.SetArgs([]string{"sync"})
	if err := command.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}

	snapshot, err := (cache.Store{Path: cachePath}).Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Services) != 2 {
		t.Fatalf("service count = %d, want 2", len(snapshot.Services))
	}
	if snapshot.Services[0].Server != "production" || snapshot.Services[1].Server != "lab" {
		t.Fatalf("server labels = %#v", snapshot.Services)
	}
}

func TestSyncContinuesWhenOneServerFails(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/status/":
			writer.WriteHeader(http.StatusOK)
		case "/api/ipam/services/":
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"next":null,"results":[{"name":"sshd","protocol":"ssh","ports":[22],"ipaddresses":[{"address":"192.0.2.10/24"}],"device":{"name":"good-router"}}]}`))
		default:
			t.Errorf("unexpected request path %q", request.URL.Path)
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/status/":
			writer.WriteHeader(http.StatusInternalServerError)
		case "/api/ipam/services/":
			writer.WriteHeader(http.StatusInternalServerError)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer bad.Close()

	credentials := config.Credentials{}
	credentials.NetBox.Servers = map[string]config.NetBoxServerCredentials{
		"bad":  {Token: "bad-token"},
		"good": {Token: "good-token"},
	}
	configuration := config.Config{NetBox: config.NetBoxConfig{Servers: []config.NetBoxServer{{Name: "bad", URL: bad.URL}, {Name: "good", URL: good.URL}}}, Services: config.ServicesConfig{Enabled: []string{"sshd"}}}
	cachePath := filepath.Join(t.TempDir(), "services.json")
	command := newRootCommand(dependencies{
		loadConfig:      func(string) (config.Config, error) { return configuration, nil },
		loadCredentials: func(string) (config.Credentials, error) { return credentials, nil },
		defaultConfig:   func() (string, error) { return "config.yaml", nil },
		defaultCache:    func() (string, error) { return cachePath, nil },
		newClient:       func(url, token string) (*netbox.Client, error) { return netbox.NewClient(url, token, nil) },
		now:             time.Now,
	})
	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"sync"})
	err := command.ExecuteContext(context.Background())
	if err == nil {
		t.Fatal("expected error for failing server, got nil")
	}
	if !strings.Contains(err.Error(), "bad") {
		t.Fatalf("error %q does not mention failing server", err)
	}

	snapshot, readErr := (cache.Store{Path: cachePath}).Read()
	if readErr != nil {
		t.Fatalf("cache was not written despite partial success: %v", readErr)
	}
	if len(snapshot.Services) != 1 || snapshot.Services[0].Server != "good" {
		t.Fatalf("cached services = %#v, want 1 service from good server", snapshot.Services)
	}
}

func TestSyncSingleServerPreservesOtherCachedServices(t *testing.T) {
	newServer := func(target string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch request.URL.Path {
			case "/api/status/":
				writer.WriteHeader(http.StatusOK)
			case "/api/ipam/services/":
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(`{"next":null,"results":[{"name":"sshd","protocol":"ssh","ports":[22],"ipaddresses":[{"address":"192.0.2.10/24"}],"device":{"name":"` + target + `"}}]}`))
			default:
				t.Errorf("unexpected request path %q", request.URL.Path)
				writer.WriteHeader(http.StatusNotFound)
			}
		}))
	}
	production := newServer("production-router")
	defer production.Close()
	lab := newServer("lab-router")
	defer lab.Close()

	credentials := config.Credentials{}
	credentials.NetBox.Servers = map[string]config.NetBoxServerCredentials{
		"production": {Token: "production-token"},
		"lab":        {Token: "lab-token"},
	}
	configuration := config.Config{NetBox: config.NetBoxConfig{Servers: []config.NetBoxServer{{Name: "production", URL: production.URL}, {Name: "lab", URL: lab.URL}}}, Services: config.ServicesConfig{Enabled: []string{"sshd"}}}
	cachePath := filepath.Join(t.TempDir(), "services.json")
	newCommand := func() *cobra.Command {
		return newRootCommand(dependencies{
			loadConfig:      func(string) (config.Config, error) { return configuration, nil },
			loadCredentials: func(string) (config.Credentials, error) { return credentials, nil },
			defaultConfig:   func() (string, error) { return "config.yaml", nil },
			defaultCache:    func() (string, error) { return cachePath, nil },
			newClient:       func(url, token string) (*netbox.Client, error) { return netbox.NewClient(url, token, nil) },
			now:             time.Now,
		})
	}

	full := newCommand()
	full.SetOut(&bytes.Buffer{})
	full.SetArgs([]string{"sync"})
	if err := full.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}

	single := newCommand()
	var output bytes.Buffer
	single.SetOut(&output)
	single.SetArgs([]string{"sync", "lab"})
	if err := single.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "Found 1 services") {
		t.Fatalf("sync lab output = %q", got)
	}

	snapshot, err := (cache.Store{Path: cachePath}).Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Services) != 2 {
		t.Fatalf("service count = %d, want 2", len(snapshot.Services))
	}

	unknown := newCommand()
	unknown.SetOut(&bytes.Buffer{})
	unknown.SetArgs([]string{"sync", "missing"})
	if err := unknown.ExecuteContext(context.Background()); err == nil {
		t.Fatal("expected error for unknown server")
	}
}

func TestRunListReadsCache(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "services.json")
	services := []netbox.Service{{Device: "router-01", Name: "sshd", IPs: []string{"192.0.2.10/32"}, Ports: []int{22}, Role: "Router", Tenant: "Operations", Status: "active"}}
	if err := (cache.Store{Path: cachePath}).Write(services, time.Now()); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	if err := Run(context.Background(), []string{"--cache", cachePath, "list"}, &output); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"TARGET", "router-01", "sshd", "192.0.2.10:22", "Operations"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("list output %q does not contain %q", output.String(), want)
		}
	}
}

func TestRunSyncFetchesAndCachesServices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Token example-token" {
			t.Fatalf("authorization = %q", request.Header.Get("Authorization"))
		}
		switch request.URL.Path {
		case "/api/status/":
			response.WriteHeader(http.StatusOK)
		case "/api/ipam/services/":
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`{"next":null,"results":[{"name":"sshd","protocol":"tcp","ports":[22],"ipaddresses":[{"address":"192.0.2.10/32"}],"device":{"name":"router-01"}},{"name":"https","protocol":"tcp","ports":[443],"ipaddresses":[{"address":"192.0.2.11/32"}],"device":{"name":"netbox-01"}}]}`))
		default:
			t.Fatalf("unexpected request path %q", request.URL.Path)
		}
	}))
	defer server.Close()

	directory := t.TempDir()
	configPath := writeTestFile(t, directory, "config.yaml", "netbox:\n  servers:\n    - name: production\n      url: "+server.URL+"\nservices:\n  enabled:\n    - SSHD\n")
	credentialsPath := writeTestFile(t, directory, "credentials.yaml", "netbox:\n  servers:\n    production:\n      token: example-token\n")
	cachePath := filepath.Join(directory, "services.json")

	var output bytes.Buffer
	err := Run(context.Background(), []string{"--config", configPath, "--credentials", credentialsPath, "--cache", cachePath, "sync"}, &output)
	if err != nil {
		t.Fatal(err)
	}
	if got := output.String(); !strings.Contains(got, "Connected to NetBox") || !strings.Contains(got, "Found 1 services") {
		t.Fatalf("sync output = %q", got)
	}
	snapshot, err := (cache.Store{Path: cachePath}).Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Services) != 1 || snapshot.Services[0].Device != "router-01" || snapshot.Services[0].Name != "sshd" {
		t.Fatalf("cached services = %#v", snapshot.Services)
	}
}

func TestSyncAddsTaggedActiveSSHHostsAlongsideEnabledServices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/status/":
			response.WriteHeader(http.StatusOK)
		case "/api/ipam/services/":
			_, _ = response.Write([]byte(`{"next":null,"results":[{"name":"https","protocol":"tcp","ports":[443],"ipaddresses":[{"address":"192.0.2.20/24"}],"device":{"name":"web-01"}}]}`))
		case "/api/dcim/devices/":
			_, _ = response.Write([]byte(`{"next":null,"results":[{"name":"router-01","status":{"value":"active","label":"Active"},"tags":[{"name":"ssh"}],"primary_ip":{"address":"192.0.2.10/24"}}]}`))
		case "/api/virtualization/virtual-machines/":
			_, _ = response.Write([]byte(`{"next":null,"results":[{"name":"vm-01","status":"active","tags":[{"slug":"ssh"}],"primary_ip":{"address":"2001:db8::11/64"},"primary_ip4":{"address":"192.0.2.11/24"},"primary_ip6":{"address":"2001:db8::11/64"}}]}`))
		default:
			t.Fatalf("unexpected request path %q", request.URL.Path)
		}
	}))
	defer server.Close()

	directory := t.TempDir()
	configPath := writeTestFile(t, directory, "config.yaml", "netbox:\n  servers:\n    - name: production\n      url: "+server.URL+"\nservices:\n  enabled: [https]\ndiscovery:\n  ssh_tags: [ssh]\n  prefer_ip: ipv4\nssh:\n  default_user: ops\n")
	credentialsPath := writeTestFile(t, directory, "credentials.yaml", "netbox:\n  servers:\n    production:\n      token: example-token\n")
	cachePath := filepath.Join(directory, "services.json")

	var output bytes.Buffer
	if err := Run(context.Background(), []string{"--config", configPath, "--credentials", credentialsPath, "--cache", cachePath, "sync"}, &output); err != nil {
		t.Fatal(err)
	}
	snapshot, err := (cache.Store{Path: cachePath}).Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Services) != 3 {
		t.Fatalf("cached entries = %#v, want one NetBox service and two tagged SSH hosts", snapshot.Services)
	}
	if snapshot.Services[0].Name != "https" || snapshot.Services[1].Device != "router-01" || snapshot.Services[2].VM != "vm-01" {
		t.Fatalf("cached entries = %#v", snapshot.Services)
	}
	if got := snapshot.Services[1].Endpoints()[0]; got != "192.0.2.10:22" {
		t.Fatalf("device endpoint = %q", got)
	}
	if got := snapshot.Services[2].Endpoints()[0]; got != "192.0.2.11:22" {
		t.Fatalf("VM endpoint = %q", got)
	}
	output.Reset()
	if err := Run(context.Background(), []string{"--config", configPath, "--cache", cachePath, "connect", "--target", "vm-01", "--service", "ssh", "--dry-run"}, &output); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), "ssh \"ops@192.0.2.11\" \"-p\" \"22\"\n"; got != want {
		t.Fatalf("connect output = %q, want %q", got, want)
	}
}

func TestFilterServices(t *testing.T) {
	services := []netbox.Service{{Name: "sshd"}, {Name: "https"}, {Name: "telnet"}}
	filtered := filterServices(services, []string{" SSHD ", "TELNET"})
	if len(filtered) != 2 || filtered[0].Name != "sshd" || filtered[1].Name != "telnet" {
		t.Fatalf("filterServices() = %#v", filtered)
	}
	if got := filterServices(services, nil); len(got) != 0 {
		t.Fatalf("filterServices() with no enabled names = %#v", got)
	}
}

func TestFilterServicesByServer(t *testing.T) {
	services := []netbox.Service{{Server: "production", Device: "router-01"}, {Server: "lab", Device: "router-01"}}
	if got := filterServicesByServer(services, "LAB"); len(got) != 1 || got[0].Server != "lab" {
		t.Fatalf("filterServicesByServer() = %#v", got)
	}
	if got := filterServicesByServer(services, ""); len(got) != 2 {
		t.Fatalf("filterServicesByServer() without server = %#v", got)
	}
}

func TestRunConnectDryRunBuildsSSHCommand(t *testing.T) {
	directory := t.TempDir()
	cachePath := filepath.Join(directory, "services.json")
	services := []netbox.Service{{Device: "router-01", Name: "sshd", Protocol: "tcp", IPs: []string{"192.0.2.10/32"}, Ports: []int{22}}}
	if err := (cache.Store{Path: cachePath}).Write(services, time.Now()); err != nil {
		t.Fatal(err)
	}
	configPath := writeTestFile(t, directory, "config.yaml", "netbox:\n  servers:\n    - name: production\n      url: https://netbox.example.test\nssh:\n  default_user: ops\n  keys:\n    ops:\n      identity_file: /home/ops/.ssh/id_ops\n")

	var output bytes.Buffer
	err := Run(context.Background(), []string{"--config", configPath, "--cache", cachePath, "connect", "--target", "router-01", "--service", "sshd", "--dry-run"}, &output)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), `ssh "-i" "/home/ops/.ssh/id_ops" "ops@192.0.2.10" "-p" "22"`+"\n"; got != want {
		t.Fatalf("dry-run output = %q, want %q", got, want)
	}
}

func TestRunConnectDryRunBuildsTelnetCommand(t *testing.T) {
	directory := t.TempDir()
	cachePath := filepath.Join(directory, "services.json")
	services := []netbox.Service{{Device: "switch-01", Name: "telnet", Protocol: "tcp", IPs: []string{"192.0.2.11/32"}, Ports: []int{23}}}
	if err := (cache.Store{Path: cachePath}).Write(services, time.Now()); err != nil {
		t.Fatal(err)
	}
	configPath := writeTestFile(t, directory, "config.yaml", "netbox:\n  servers:\n    - name: production\n      url: https://netbox.example.test\n")

	var output bytes.Buffer
	err := Run(context.Background(), []string{"--config", configPath, "--cache", cachePath, "connect", "--target", "switch-01", "--service", "telnet", "--dry-run"}, &output)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), `telnet "192.0.2.11" "23"`+"\n"; got != want {
		t.Fatalf("dry-run output = %q, want %q", got, want)
	}
}

func TestRootCommandRunsConnectByDefault(t *testing.T) {
	root := newRootCommand(dependencies{})
	if !root.SilenceUsage {
		t.Fatal("root command prints usage after an error")
	}
	connectCommand, _, err := root.Find([]string{"connect"})
	if err != nil {
		t.Fatal(err)
	}
	if root.RunE == nil {
		t.Fatal("root RunE is nil")
	}
	if fmt.Sprintf("%p", root.RunE) != fmt.Sprintf("%p", connectCommand.RunE) {
		t.Fatal("bare nbcon does not use the connect command handler")
	}
}

func TestRunRootWithServerArgDryRunBuildsSSHCommand(t *testing.T) {
	directory := t.TempDir()
	cachePath := filepath.Join(directory, "services.json")
	services := []netbox.Service{
		{Server: "production", Device: "router-01", Name: "sshd", Protocol: "tcp", IPs: []string{"192.0.2.10/32"}, Ports: []int{22}},
		{Server: "lab", Device: "router-01", Name: "sshd", Protocol: "tcp", IPs: []string{"192.0.2.20/32"}, Ports: []int{22}},
	}
	if err := (cache.Store{Path: cachePath}).Write(services, time.Now()); err != nil {
		t.Fatal(err)
	}
	configPath := writeTestFile(t, directory, "config.yaml", "netbox:\n  servers:\n    - name: production\n      url: https://netbox.example.test\n    - name: lab\n      url: https://lab.example.test\nssh:\n  default_user: ops\n  keys:\n    ops:\n      identity_file: /home/ops/.ssh/id_ops\n")

	var output bytes.Buffer
	err := Run(context.Background(), []string{"--config", configPath, "--cache", cachePath, "lab", "--target", "router-01", "--service", "sshd", "--dry-run"}, &output)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), `ssh "-i" "/home/ops/.ssh/id_ops" "ops@192.0.2.20" "-p" "22"`+"\n"; got != want {
		t.Fatalf("dry-run output = %q, want %q", got, want)
	}
}

func TestSelectServiceRequiresBothExplicitSelectors(t *testing.T) {
	_, err := selectService(context.Background(), nil, "", "router-01", "", "", 4, true, nil)
	if err == nil || !strings.Contains(err.Error(), "must be used together") {
		t.Fatalf("selectService() error = %v", err)
	}
}

func TestSelectionCancellationIsRecognized(t *testing.T) {
	if err := ignoreSelectionCancellation(launcher.ErrSelectionCancelled); err != nil {
		t.Fatalf("cancellation error = %v, want nil", err)
	}
	other := errors.New("other failure")
	if err := ignoreSelectionCancellation(other); !errors.Is(err, other) {
		t.Fatalf("other error = %v, want %v", err, other)
	}
}

func TestSyncUsesEnvironmentPathOverrides(t *testing.T) {
	t.Setenv("NBCON_CONFIG", "/tmp/from-env-config.yaml")
	t.Setenv("NBCON_CREDENTIALS", "/tmp/from-env-credentials.yaml")

	cachePath := filepath.Join(t.TempDir(), "services.json")
	var gotConfigPath string
	var gotCredentialsPath string
	command := newRootCommand(dependencies{
		loadConfig: func(path string) (config.Config, error) {
			gotConfigPath = path
			return config.Config{}, nil
		},
		loadCredentials: func(path string) (config.Credentials, error) {
			gotCredentialsPath = path
			return config.Credentials{}, nil
		},
		defaultConfig: func() (string, error) { return "/tmp/default-config.yaml", nil },
		defaultCache:  func() (string, error) { return cachePath, nil },
		newClient:     func(url, token string) (*netbox.Client, error) { return nil, nil },
		now:           time.Now,
	})

	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"sync"})
	if err := command.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotConfigPath != "/tmp/from-env-config.yaml" {
		t.Fatalf("config path = %q, want %q", gotConfigPath, "/tmp/from-env-config.yaml")
	}
	if gotCredentialsPath != "/tmp/from-env-credentials.yaml" {
		t.Fatalf("credentials path = %q, want %q", gotCredentialsPath, "/tmp/from-env-credentials.yaml")
	}
}

func TestSyncDerivesCredentialsFromEnvironmentConfigPath(t *testing.T) {
	t.Setenv("NBCON_CONFIG", "/tmp/custom/config.yaml")

	cachePath := filepath.Join(t.TempDir(), "services.json")
	var gotCredentialsPath string
	command := newRootCommand(dependencies{
		loadConfig: func(path string) (config.Config, error) {
			return config.Config{}, nil
		},
		loadCredentials: func(path string) (config.Credentials, error) {
			gotCredentialsPath = path
			return config.Credentials{}, nil
		},
		defaultConfig: func() (string, error) { return "/tmp/default-config.yaml", nil },
		defaultCache:  func() (string, error) { return cachePath, nil },
		newClient:     func(url, token string) (*netbox.Client, error) { return nil, nil },
		now:           time.Now,
	})

	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"sync"})
	if err := command.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := gotCredentialsPath, "/tmp/custom/credentials.yaml"; got != want {
		t.Fatalf("credentials path = %q, want %q", got, want)
	}
}

func TestSyncFlagPathsOverrideEnvironment(t *testing.T) {
	t.Setenv("NBCON_CONFIG", "/tmp/from-env-config.yaml")
	t.Setenv("NBCON_CREDENTIALS", "/tmp/from-env-credentials.yaml")

	cachePath := filepath.Join(t.TempDir(), "services.json")
	var gotConfigPath string
	var gotCredentialsPath string
	command := newRootCommand(dependencies{
		loadConfig: func(path string) (config.Config, error) {
			gotConfigPath = path
			return config.Config{}, nil
		},
		loadCredentials: func(path string) (config.Credentials, error) {
			gotCredentialsPath = path
			return config.Credentials{}, nil
		},
		defaultConfig: func() (string, error) { return "/tmp/default-config.yaml", nil },
		defaultCache:  func() (string, error) { return cachePath, nil },
		newClient:     func(url, token string) (*netbox.Client, error) { return nil, nil },
		now:           time.Now,
	})

	command.SetOut(&bytes.Buffer{})
	command.SetArgs([]string{"--config", "/tmp/from-flag-config.yaml", "--credentials", "/tmp/from-flag-credentials.yaml", "sync"})
	if err := command.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotConfigPath != "/tmp/from-flag-config.yaml" {
		t.Fatalf("config path = %q, want %q", gotConfigPath, "/tmp/from-flag-config.yaml")
	}
	if gotCredentialsPath != "/tmp/from-flag-credentials.yaml" {
		t.Fatalf("credentials path = %q, want %q", gotCredentialsPath, "/tmp/from-flag-credentials.yaml")
	}
}

func writeTestFile(t *testing.T, directory, name, contents string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
