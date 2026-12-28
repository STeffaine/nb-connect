package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	NetBox    NetBoxConfig    `yaml:"netbox"`
	Services  ServicesConfig  `yaml:"services"`
	Discovery DiscoveryConfig `yaml:"discovery"`
	SSH       SSHConfig       `yaml:"ssh"`
	Cache     CacheConfig     `yaml:"cache"`
	Ping      PingConfig      `yaml:"ping"`
	Launcher  LauncherConfig  `yaml:"launcher"`
	Filters   []FilterPreset  `yaml:"filters"`
}

type NetBoxConfig struct {
	Servers []NetBoxServer `yaml:"servers"`
}

type NetBoxServer struct {
	Name string     `yaml:"name"`
	URL  string     `yaml:"url"`
	SSH  *SSHConfig `yaml:"ssh,omitempty"`
}

type ServicesConfig struct {
	Enabled []string `yaml:"enabled"`
}

type DiscoveryConfig struct {
	SSHTags  []string `yaml:"ssh_tags"`
	PreferIP string   `yaml:"prefer_ip"`
}

type SSHConfig struct {
	DefaultUser string                  `yaml:"default_user"`
	Keys        map[string]SSHKeyConfig `yaml:"keys"`
}

type SSHKeyConfig struct {
	IdentityFile string `yaml:"identity_file"`
}

type CacheConfig struct {
	TTL time.Duration `yaml:"ttl"`
}

type PingConfig struct {
	Count int `yaml:"count"`
}

type LauncherConfig struct {
	InfoPanelOpenByDefault bool `yaml:"info_panel_open_by_default"`
}

type rawConfig struct {
	NetBox    NetBoxConfig    `yaml:"netbox"`
	Services  ServicesConfig  `yaml:"services"`
	Discovery DiscoveryConfig `yaml:"discovery"`
	SSH       SSHConfig       `yaml:"ssh"`
	Ping      PingConfig      `yaml:"ping"`
	Filters   []FilterPreset  `yaml:"filters"`
	Launcher  struct {
		InfoPanelOpenByDefault *bool `yaml:"info_panel_open_by_default"`
	} `yaml:"launcher"`
	Cache struct {
		TTL string `yaml:"ttl"`
	} `yaml:"cache"`
}

type Credentials struct {
	NetBox struct {
		Servers map[string]NetBoxServerCredentials `yaml:"servers"`
	} `yaml:"netbox"`
}

type NetBoxServerCredentials struct {
	Token string `yaml:"token"`
}

func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "nb-connect", "config.yaml"), nil
}

func DefaultCredentialsPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "credentials.yaml")
}

func Load(path string) (Config, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read configuration %q: %w", path, err)
	}

	var raw rawConfig
	if err := yaml.Unmarshal(contents, &raw); err != nil {
		return Config{}, fmt.Errorf("parse configuration %q: %w", path, err)
	}

	servers := raw.NetBox.Servers
	if len(servers) == 0 {
		return Config{}, errors.New("netbox.servers is required")
	}
	serverNames := make(map[string]struct{}, len(servers))
	for index := range servers {
		server := &servers[index]
		server.Name = strings.TrimSpace(server.Name)
		server.URL = strings.TrimRight(strings.TrimSpace(server.URL), "/")
		if server.Name == "" {
			return Config{}, fmt.Errorf("netbox.servers[%d].name is required", index)
		}
		if _, exists := serverNames[strings.ToLower(server.Name)]; exists {
			return Config{}, fmt.Errorf("netbox.servers contains duplicate name %q", server.Name)
		}
		serverNames[strings.ToLower(server.Name)] = struct{}{}
		if server.URL == "" {
			return Config{}, fmt.Errorf("netbox.servers[%d].url is required", index)
		}
		if !strings.HasPrefix(server.URL, "https://") && !strings.HasPrefix(server.URL, "http://") {
			return Config{}, fmt.Errorf("netbox.servers[%d].url must start with http:// or https://", index)
		}
	}

	raw.Discovery.PreferIP = strings.ToLower(strings.TrimSpace(raw.Discovery.PreferIP))
	switch raw.Discovery.PreferIP {
	case "", "ipv4", "ipv6":
	default:
		return Config{}, errors.New("discovery.prefer_ip must be ipv4 or ipv6")
	}

	ttl := 15 * time.Minute
	if raw.Cache.TTL != "" {
		ttl, err = time.ParseDuration(raw.Cache.TTL)
		if err != nil {
			return Config{}, fmt.Errorf("parse cache.ttl: %w", err)
		}
	}
	pingCount := raw.Ping.Count
	if pingCount == 0 {
		pingCount = 4
	}
	if pingCount < 1 {
		return Config{}, errors.New("ping.count must be greater than zero")
	}
	launcherInfoPanelOpenByDefault := true
	if raw.Launcher.InfoPanelOpenByDefault != nil {
		launcherInfoPanelOpenByDefault = *raw.Launcher.InfoPanelOpenByDefault
	}

	for user, key := range raw.SSH.Keys {
		key.IdentityFile, err = expandHome(key.IdentityFile)
		if err != nil {
			return Config{}, fmt.Errorf("expand ssh.keys.%s.identity_file: %w", user, err)
		}
		raw.SSH.Keys[user] = key
	}

	for index := range servers {
		if servers[index].SSH == nil {
			continue
		}
		for user, key := range servers[index].SSH.Keys {
			key.IdentityFile, err = expandHome(key.IdentityFile)
			if err != nil {
				return Config{}, fmt.Errorf("expand netbox.servers[%d].ssh.keys.%s.identity_file: %w", index, user, err)
			}
			servers[index].SSH.Keys[user] = key
		}
	}

	filters, err := normalizeFilterPresets(raw.Filters)
	if err != nil {
		return Config{}, err
	}

	return Config{NetBox: NetBoxConfig{Servers: servers}, Services: raw.Services, Discovery: raw.Discovery, SSH: raw.SSH, Cache: CacheConfig{TTL: ttl}, Ping: PingConfig{Count: pingCount}, Launcher: LauncherConfig{InfoPanelOpenByDefault: launcherInfoPanelOpenByDefault}, Filters: filters}, nil
}

// SSHFor returns the SSH configuration effective for the named NetBox server.
// A server with its own ssh block uses only that block; servers without one
// fall back to the global ssh configuration. Matching is case-insensitive.
func (config Config) SSHFor(serverName string) SSHConfig {
	for _, server := range config.NetBox.Servers {
		if strings.EqualFold(strings.TrimSpace(server.Name), strings.TrimSpace(serverName)) {
			if server.SSH != nil {
				return *server.SSH
			}
			break
		}
	}
	return config.SSH
}

func expandHome(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if path == "~" {
		return home, nil
	}
	return filepath.Join(home, path[2:]), nil
}

func LoadCredentials(path string) (Credentials, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return Credentials{}, fmt.Errorf("read credentials %q: %w", path, err)
	}

	var credentials Credentials
	if err := yaml.Unmarshal(contents, &credentials); err != nil {
		return Credentials{}, fmt.Errorf("parse credentials %q: %w", path, err)
	}
	if len(credentials.NetBox.Servers) == 0 {
		return Credentials{}, errors.New("netbox.servers is required in credentials")
	}
	return credentials, nil
}

func (credentials Credentials) TokenFor(serverName string) (string, error) {
	for name, server := range credentials.NetBox.Servers {
		if strings.EqualFold(strings.TrimSpace(name), serverName) && strings.TrimSpace(server.Token) != "" {
			return strings.TrimSpace(server.Token), nil
		}
	}
	return "", fmt.Errorf("netbox.servers.%s.token is required in credentials", serverName)
}
