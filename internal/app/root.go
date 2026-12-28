package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/steffaine/nb-connect/internal/cache"
	"github.com/steffaine/nb-connect/internal/config"
	"github.com/steffaine/nb-connect/internal/connector"
	"github.com/steffaine/nb-connect/internal/launcher"
	"github.com/steffaine/nb-connect/internal/netbox"
)

const Version = "0.1.2"

type dependencies struct {
	loadConfig      func(string) (config.Config, error)
	loadCredentials func(string) (config.Credentials, error)
	defaultConfig   func() (string, error)
	defaultCache    func() (string, error)
	newClient       func(string, string) (*netbox.Client, error)
	now             func() time.Time
	isInteractive   func(io.Reader) bool
}

func NewRootCommand() *cobra.Command {
	return newRootCommand(dependencies{
		loadConfig: config.Load, loadCredentials: config.LoadCredentials,
		defaultConfig: config.DefaultConfigPath, defaultCache: cache.DefaultPath,
		newClient:     func(url, token string) (*netbox.Client, error) { return netbox.NewClient(url, token, nil) },
		now:           time.Now,
		isInteractive: isTerminal,
	})
}

func newRootCommand(deps dependencies) *cobra.Command {
	var configPath string
	var credentialsPath string
	var cachePath string
	var debugAPI bool
	var connectDebugAPI bool
	var serverName string
	var target string
	var serviceName string
	var endpoint string
	var presetName string
	var refresh bool
	var dryRun bool
	var last bool
	var showVersion bool
	var showConfig bool
	var setup bool

	root := &cobra.Command{Use: "nbcon [server]", Short: "Launch services discovered from NetBox", Args: cobra.MaximumNArgs(1), SilenceUsage: true}
	root.PersistentFlags().StringVar(&configPath, "config", "", "path to public configuration")
	root.PersistentFlags().StringVar(&credentialsPath, "credentials", "", "path to NetBox credentials")
	root.PersistentFlags().StringVar(&cachePath, "cache", "", "path to service cache")
	root.Flags().BoolVarP(&showVersion, "version", "v", false, "print the version")

	resolveConfigPath := func() (string, error) {
		if configPath == "" {
			if path := strings.TrimSpace(os.Getenv("NBCON_CONFIG")); path != "" {
				configPath = path
			} else {
				path, err := deps.defaultConfig()
				if err != nil {
					return "", err
				}
				configPath = path
			}
		}
		return configPath, nil
	}

	resolvePaths := func() (string, string, string, error) {
		if _, err := resolveConfigPath(); err != nil {
			return "", "", "", err
		}
		if credentialsPath == "" {
			if path := strings.TrimSpace(os.Getenv("NBCON_CREDENTIALS")); path != "" {
				credentialsPath = path
			} else {
				credentialsPath = config.DefaultCredentialsPath(configPath)
			}
		}
		if cachePath == "" {
			if path := strings.TrimSpace(os.Getenv("NBCON_CACHE")); path != "" {
				cachePath = path
			} else {
				path, err := deps.defaultCache()
				if err != nil {
					return "", "", "", err
				}
				cachePath = path
			}
		}
		return configPath, credentialsPath, cachePath, nil
	}

	offerSetup := func(command *cobra.Command) (bool, error) {
		configurationPath, credentialPath, _, err := resolvePaths()
		if err != nil {
			return false, err
		}
		return offerExampleFiles(command, deps.isInteractive, configSetupFile(configurationPath), credentialsSetupFile(credentialPath))
	}

	refreshServices := func(ctx context.Context, debugOutput io.Writer, serverFilter string) ([]netbox.Service, error) {
		configurationPath, credentialPath, serviceCachePath, err := resolvePaths()
		if err != nil {
			return nil, err
		}
		configuration, err := deps.loadConfig(configurationPath)
		if err != nil {
			return nil, err
		}
		credentials, err := deps.loadCredentials(credentialPath)
		if err != nil {
			return nil, err
		}
		serversToSync := configuration.NetBox.Servers
		if serverFilter != "" {
			serversToSync = nil
			for _, server := range configuration.NetBox.Servers {
				if strings.EqualFold(server.Name, serverFilter) {
					serversToSync = []config.NetBoxServer{server}
					break
				}
			}
			if serversToSync == nil {
				return nil, fmt.Errorf("no configured NetBox server named %q", serverFilter)
			}
		}
		var services []netbox.Service
		var sshHosts []netbox.Service
		var syncErrs []error
		succeeded := 0
		for _, server := range serversToSync {
			token, err := credentials.TokenFor(server.Name)
			if err != nil {
				if serverFilter != "" {
					return nil, err
				}
				syncErrs = append(syncErrs, err)
				continue
			}
			client, err := deps.newClient(server.URL, token)
			if err != nil {
				if serverFilter != "" {
					return nil, err
				}
				syncErrs = append(syncErrs, fmt.Errorf("connect to NetBox server %q: %w", server.Name, err))
				continue
			}
			if debugOutput != nil {
				client.SetDebugOutput(debugOutput)
			}
			if err := client.Validate(ctx); err != nil {
				if serverFilter != "" {
					return nil, fmt.Errorf("validate NetBox server %q: %w", server.Name, err)
				}
				syncErrs = append(syncErrs, fmt.Errorf("validate NetBox server %q: %w", server.Name, err))
				continue
			}
			serverServices, err := client.Services(ctx)
			if err != nil {
				if serverFilter != "" {
					return nil, fmt.Errorf("query NetBox server %q: %w", server.Name, err)
				}
				syncErrs = append(syncErrs, fmt.Errorf("query NetBox server %q: %w", server.Name, err))
				continue
			}
			var serverSSHHosts []netbox.Service
			if len(configuration.Discovery.SSHTags) > 0 {
				serverSSHHosts, err = client.SSHHosts(ctx, configuration.Discovery.SSHTags, configuration.Discovery.PreferIP)
				if err != nil {
					if serverFilter != "" {
						return nil, fmt.Errorf("query NetBox server %q: %w", server.Name, err)
					}
					syncErrs = append(syncErrs, fmt.Errorf("query NetBox server %q: %w", server.Name, err))
					continue
				}
			}
			for index := range serverServices {
				serverServices[index].Server = server.Name
			}
			for index := range serverSSHHosts {
				serverSSHHosts[index].Server = server.Name
			}
			services = append(services, serverServices...)
			sshHosts = append(sshHosts, serverSSHHosts...)
			succeeded++
		}
		if len(syncErrs) > 0 && succeeded == 0 {
			return nil, errors.Join(syncErrs...)
		}
		services = append(filterServices(services, configuration.Services.Enabled), sshHosts...)
		// When syncing a single server, keep other servers' cached services intact.
		if serverFilter != "" {
			if existing, err := (cache.Store{Path: serviceCachePath}).Read(); err == nil {
				for _, service := range existing.Services {
					if !strings.EqualFold(service.Server, serverFilter) {
						services = append(services, service)
					}
				}
			}
		}
		if err := (cache.Store{Path: serviceCachePath}).Write(services, deps.now()); err != nil {
			return nil, err
		}
		if len(syncErrs) > 0 {
			return services, errors.Join(syncErrs...)
		}
		return services, nil
	}

	syncServices := func(command *cobra.Command, debug bool, serverFilter string) error {
		var debugOutput io.Writer
		if debug {
			debugOutput = command.ErrOrStderr()
		}
		services, err := refreshServices(command.Context(), debugOutput, serverFilter)
		if err != nil {
			if len(services) == 0 {
				return err
			}
			fmt.Fprintln(command.OutOrStdout(), "Connected to NetBox (partial)")
			if serverFilter != "" {
				services = filterServicesByServer(services, serverFilter)
			}
			fmt.Fprintf(command.OutOrStdout(), "Found %d services\nCache updated\n", len(services))
			fmt.Fprintf(command.ErrOrStderr(), "warning: %v\n", err)
			return err
		}
		fmt.Fprintln(command.OutOrStdout(), "Connected to NetBox")
		if serverFilter != "" {
			services = filterServicesByServer(services, serverFilter)
		}
		fmt.Fprintf(command.OutOrStdout(), "Found %d services\nCache updated\n", len(services))
		return nil
	}

	syncCommand := &cobra.Command{
		Use: "sync [server]", Short: "Synchronize services from NetBox", Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			var serverFilter string
			if len(args) > 0 {
				serverFilter = args[0]
			}
			if created, err := offerSetup(command); err != nil || created {
				return err
			}
			return syncServices(command, debugAPI, serverFilter)
		},
	}
	syncCommand.Flags().BoolVar(&debugAPI, "debug-api", false, "print NetBox API requests and response bodies to stderr")
	root.AddCommand(syncCommand)

	connectCommand := &cobra.Command{
		Use: "connect [server]", Short: "Connect to a cached service", Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if showVersion {
				_, err := fmt.Fprintf(command.OutOrStdout(), "nbcon version %s\n", Version)
				return err
			}
			if setup {
				configurationPath, credentialPath, _, err := resolvePaths()
				if err != nil {
					return err
				}
				return runSetup(command, configSetupFile(configurationPath), credentialsSetupFile(credentialPath))
			}
			if showConfig {
				path, err := resolveConfigPath()
				if err != nil {
					return err
				}
				if created, err := offerExampleFiles(command, deps.isInteractive, configSetupFile(path)); err != nil || created {
					return err
				}
				configuration, err := deps.loadConfig(path)
				if err != nil {
					return err
				}
				contents, err := yaml.Marshal(configuration)
				if err != nil {
					return fmt.Errorf("encode configuration: %w", err)
				}
				_, err = command.OutOrStdout().Write(contents)
				return err
			}
			if created, err := offerSetup(command); err != nil || created {
				return err
			}
			configurationPath, _, serviceCachePath, err := resolvePaths()
			if err != nil {
				return err
			}
			configuration, err := deps.loadConfig(configurationPath)
			if err != nil {
				return err
			}
			var serverFilter string
			if serverName != "" {
				serverFilter = serverName
			} else if len(args) > 0 {
				serverFilter = args[0]
			}
			if refresh {
				if err := syncServices(command, connectDebugAPI, ""); err != nil {
					return err
				}
			}
			snapshot, err := (cache.Store{Path: serviceCachePath}).Read()
			if err != nil {
				return err
			}
			if last && (target != "" || serviceName != "" || endpoint != "" || presetName != "") {
				return fmt.Errorf("--last cannot be combined with --target, --service, --endpoint, or --preset")
			}

			savePreset := func(preset config.FilterPreset) error {
				return config.SaveFilterPreset(configurationPath, preset)
			}
			deletePreset := func(name string) error {
				return config.DeleteFilterPreset(configurationPath, name)
			}
			var selection launcher.Selection
			if last {
				selection, err = launcher.LastSelection(snapshot.Services, serverFilter)
			} else {
				selection, err = selectServiceWithPreset(command.Context(), snapshot.Services, serverFilter, presetName, target, serviceName, endpoint, configuration.Ping.Count, configuration.Launcher.InfoPanelOpenByDefault, configuration.Filters, savePreset, deletePreset, func(ctx context.Context) ([]netbox.Service, error) {
					return refreshServices(ctx, nil, "")
				})
			}
			if err != nil {
				return ignoreSelectionCancellation(err)
			}
			connectionCommand, err := connectionCommandFor(selection, configuration)
			if err != nil {
				return err
			}
			if dryRun {
				fmt.Fprintln(command.OutOrStdout(), formatCommand(connectionCommand))
				return nil
			}

			process := exec.CommandContext(command.Context(), connectionCommand.Name, connectionCommand.Args...)
			process.Stdin = command.InOrStdin()
			process.Stdout = command.OutOrStdout()
			process.Stderr = command.ErrOrStderr()
			return process.Run()
		},
	}
	connectCommand.Flags().StringVar(&serverName, "server", "", "NetBox server name")
	connectCommand.Flags().StringVar(&presetName, "preset", "", "filter preset name from config.yaml")
	connectCommand.Flags().StringVar(&target, "target", "", "target device or virtual machine name")
	connectCommand.Flags().StringVar(&serviceName, "service", "", "NetBox service name")
	connectCommand.Flags().StringVar(&endpoint, "endpoint", "", "endpoint in host:port form")
	connectCommand.Flags().BoolVarP(&last, "last", "l", false, "connect to the most recent connection without opening the launcher")
	connectCommand.Flags().BoolVar(&refresh, "refresh", false, "synchronize from NetBox before connecting")
	connectCommand.Flags().BoolVar(&dryRun, "dry-run", false, "print the SSH command without executing it")
	connectCommand.Flags().BoolVar(&connectDebugAPI, "debug-api", false, "print NetBox API requests and response bodies when used with --refresh")
	connectCommand.Flags().BoolVar(&showConfig, "show-config", false, "print the effective public configuration")
	connectCommand.Flags().BoolVar(&setup, "setup", false, "create missing config and credentials files from the examples, then exit")
	root.AddCommand(connectCommand)
	root.Flags().AddFlagSet(connectCommand.Flags())
	root.RunE = connectCommand.RunE

	root.AddCommand(&cobra.Command{
		Use: "list", Short: "List services from the local cache",
		RunE: func(command *cobra.Command, args []string) error {
			_, _, serviceCachePath, err := resolvePaths()
			if err != nil {
				return err
			}
			snapshot, err := (cache.Store{Path: serviceCachePath}).Read()
			if err != nil {
				return err
			}
			writeServices(command.OutOrStdout(), snapshot.Services)
			return nil
		},
	})

	root.SetOut(os.Stdout)
	return root
}

func ignoreSelectionCancellation(err error) error {
	if errors.Is(err, launcher.ErrSelectionCancelled) {
		return nil
	}
	return err
}

func connectionCommandFor(selection launcher.Selection, configuration config.Config) (connector.Command, error) {
	if strings.EqualFold(strings.TrimSpace(selection.Service.Name), "telnet") {
		return connector.Telnet(selection.Service, selection.Endpoint)
	}
	ssh := configuration.SSHFor(selection.Service.Server)
	identityFile := ssh.Keys[ssh.DefaultUser].IdentityFile
	return connector.SSH(selection.Service, selection.Endpoint, ssh.DefaultUser, identityFile)
}

func selectService(ctx context.Context, services []netbox.Service, serverFilter, target, serviceName, endpoint string, pingCount int, infoPanelOpenByDefault bool, syncServices launcher.SyncServices) (launcher.Selection, error) {
	return selectServiceWithPreset(ctx, services, serverFilter, "", target, serviceName, endpoint, pingCount, infoPanelOpenByDefault, nil, nil, nil, syncServices)
}

func selectServiceWithPreset(ctx context.Context, services []netbox.Service, serverFilter, presetName, target, serviceName, endpoint string, pingCount int, infoPanelOpenByDefault bool, presets []config.FilterPreset, savePreset launcher.PresetSaver, deletePreset launcher.PresetDeleter, syncServices launcher.SyncServices) (launcher.Selection, error) {
	var preset config.FilterPreset
	if trimmed := strings.TrimSpace(presetName); trimmed != "" {
		found, ok := config.PresetByName(presets, trimmed)
		if !ok {
			return launcher.Selection{}, fmt.Errorf("no filter preset named %q", trimmed)
		}
		preset = found
	}
	if target == "" && serviceName == "" && endpoint == "" {
		return launcher.SelectWithOptions(ctx, launcher.SelectOptions{
			Services:               services,
			ServerFilter:           serverFilter,
			PresetName:             strings.TrimSpace(presetName),
			Presets:                presets,
			SavePreset:             savePreset,
			DeletePreset:           deletePreset,
			PingCount:              pingCount,
			InfoPanelOpenByDefault: infoPanelOpenByDefault,
			Sync:                   syncServices,
		})
	}
	if target == "" || serviceName == "" {
		return launcher.Selection{}, fmt.Errorf("--target and --service must be used together")
	}
	if serverFilter == "" && strings.TrimSpace(presetName) != "" {
		if servers := preset.EffectiveServers(); len(servers) == 1 {
			serverFilter = servers[0]
		}
	}
	if serverFilter != "" {
		services = filterServicesByServer(services, serverFilter)
	}
	var matches []netbox.Service
	for _, service := range services {
		if strings.EqualFold(service.TargetName(), target) && strings.EqualFold(service.Name, serviceName) {
			matches = append(matches, service)
		}
	}
	if len(matches) == 0 {
		return launcher.Selection{}, fmt.Errorf("no cached %q service found for target %q", serviceName, target)
	}
	if len(matches) > 1 {
		return launcher.Selection{}, fmt.Errorf("multiple cached %q services found for target %q", serviceName, target)
	}
	return launcher.Selection{Service: matches[0], Endpoint: endpoint}, nil
}

func formatCommand(command connector.Command) string {
	parts := make([]string, 0, len(command.Args)+1)
	parts = append(parts, command.Name)
	for _, argument := range command.Args {
		parts = append(parts, fmt.Sprintf("%q", argument))
	}
	return strings.Join(parts, " ")
}

func filterServices(services []netbox.Service, enabledNames []string) []netbox.Service {
	enabled := make(map[string]struct{}, len(enabledNames))
	for _, name := range enabledNames {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			enabled[name] = struct{}{}
		}
	}

	filtered := make([]netbox.Service, 0, len(services))
	for _, service := range services {
		if _, ok := enabled[strings.ToLower(strings.TrimSpace(service.Name))]; ok {
			filtered = append(filtered, service)
		}
	}
	return filtered
}

func filterServicesByServer(services []netbox.Service, serverName string) []netbox.Service {
	serverName = strings.TrimSpace(serverName)
	if serverName == "" {
		return services
	}
	filtered := make([]netbox.Service, 0, len(services))
	for _, service := range services {
		if strings.EqualFold(service.Server, serverName) {
			filtered = append(filtered, service)
		}
	}
	return filtered
}

func writeServices(output io.Writer, services []netbox.Service) {
	writer := tabwriter.NewWriter(output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "SERVER\tTARGET\tSERVICE\tENDPOINTS\tROLE\tTENANT\tSTATUS")
	for _, service := range services {
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", service.Server, service.TargetName(), service.Name, join(service.Endpoints()), service.Role, service.Tenant, service.Status)
	}
	writer.Flush()
}

func join(items []string) string {
	if len(items) == 0 {
		return ""
	}
	result := items[0]
	for _, item := range items[1:] {
		result += "," + item
	}
	return result
}

func Run(ctx context.Context, args []string, output io.Writer) error {
	command := NewRootCommand()
	command.SetArgs(args)
	command.SetOut(output)
	return command.ExecuteContext(ctx)
}
