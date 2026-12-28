# nb-connect

`nbcon sync` fetches enabled NetBox IPAM services and their target metadata into a local cache; the TUI and CLI use that snapshot to connect. Sync is explicit: run `nbcon sync`, use `connect --refresh`, or press `s` in the TUI. Optional tag discovery adds SSH entries for active tagged devices and VMs.

A **server** is a NetBox instance, a **target** is a device or VM, a **service** is a NetBox IPAM service, and an **endpoint** is a host-and-port pair.

Pull requests into `main` run all Go tests and build `nbcon`. Branch protection must require the `Go tests and build` status check and pull requests, with administrator bypass disabled, to enforce these checks before merging.

## Installation

Prebuilt Linux (`.tar.gz`) and Windows (`.zip`) binaries for amd64 and arm64 are on the [releases page](https://github.com/STeffaine/nb-connect/releases). A release is published for each successful build, tagged `v<version>-build.<number>`.

For 64-bit x86 Linux, download and install the latest release: `mkdir -p "$HOME/.local/bin" && curl -fsSL "https://github.com/STeffaine/nb-connect/releases/latest/download/nbcon-linux-amd64.tar.gz" | tar -xzO nbcon > "$HOME/.local/bin/nbcon" && chmod 0755 "$HOME/.local/bin/nbcon"`

| Prerequisite | Needed for |
| --- | --- |
| Git | Clone the repository |
| Go 1.24 or later | Build from source |
| Nix with flake support | Nix installation |
| NetBox API access | Sync requests `GET /api/status/`, `GET /api/ipam/services/`, and the parent URLs returned by service records. |
| NetBox API access to devices and VMs | Optional discovery requests `GET /api/dcim/devices/` and `GET /api/virtualization/virtual-machines/`. |
| `ssh` or `telnet` | Connect to those service types |
| `ping` and `traceroute` | Optional TUI network checks |

The code identifies the requests, not the NetBox permission names or role setup. Confirm that your token can read the relevant resources in your NetBox instance; a generic read-only role is not guaranteed to include them.

```sh
git clone https://github.com/STeffaine/nb-connect.git
cd nb-connect
go build -o nbcon ./cmd/nbcon
sudo install -m 0755 nbcon /usr/local/bin/nbcon
mkdir -p "${XDG_CONFIG_HOME:-$HOME/.config}/nb-connect"
```

The config-directory command uses the Linux default; use the OS user config directory on other systems.

The source has no OS allowlist. These manual instructions target Unix-like systems; Windows support is not verified. The application invokes local `ssh`/`telnet` clients, and the optional TUI network check uses `ping -c` and `traceroute`. Windows release binaries are cross-compiled and not tested on Windows.

For a user-only installation:

```sh
mkdir -p "$HOME/.local/bin"
install -m 0755 nbcon "$HOME/.local/bin/nbcon"
export PATH="$HOME/.local/bin:$PATH"
```

Add the `PATH` export to your shell profile to keep it for future sessions. Alternatively, install with the included Nix flake:

```sh
nix profile install github:STeffaine/nb-connect
```

## Basic Configuration

`config.yaml` contains public application settings; `credentials.yaml` contains sensitive NetBox API tokens. Copy the templates to the config directory (Linux default: `${XDG_CONFIG_HOME:-~/.config}/nb-connect`; other systems use the OS user config directory). The shell commands below use the Linux default; set `config_dir` to the OS config directory on other systems.

```sh
config_dir="${XDG_CONFIG_HOME:-$HOME/.config}/nb-connect"
mkdir -p "$config_dir"
install -m 0644 config.example.yaml "$config_dir/config.yaml"
install -m 0600 credentials.example.yaml "$config_dir/credentials.yaml"
chmod 0700 "$config_dir"
```

Alternatively, run `nbcon`: if the config or credentials file is missing, `nbcon`, `nbcon connect`, and `nbcon sync` name it and offer to create it from the example (default: no). Existing files are never overwritten, and there is no prompt when stdin is not a terminal. After creating files the command exits so you can edit them. `--show-config` checks only the config file.

Run `nbcon --setup` to trigger this yourself. It reports files that already exist, asks before creating any missing ones, and exits. Unlike the automatic check, it also reads the answer from piped input.

Set the NetBox URL and token, the enabled service names, and the SSH login user. Replace the sample values:

`config.yaml`
```yaml
netbox:
  servers:
    - name: production
      url: https://netbox.example.com

services:
  enabled:
    - sshd

ssh:
  default_user: admin
```

`credentials.yaml`
```yaml
netbox:
  servers:
    production:
      token: replace-with-your-NetBox-API-token
```

The server names must match, ignoring case. Keep credentials mode `0600`; config mode `0644` is sufficient. `discovery.ssh_tags` is optional and separate from `services.enabled`: it adds tagged active devices and VMs as SSH endpoints.

## Quick Start

```sh
nbcon sync
nbcon list
nbcon
nbcon connect --target router-01 --service sshd
```

Sync NetBox into the local cache, inspect cached entries, open the selector and connect, or connect directly to a uniquely matching SSHD service. Add `--endpoint host:port` if the matching service has multiple or no cached endpoints.

## Usage

### TUI

The selector shows one row per endpoint and works offline after a sync. `/` searches server, target, service, endpoint, role, tenant, status, and description (case-insensitive substring or fuzzy match).

| Key | Action |
| --- | --- |
| `j` / `k`, arrows | Move through results |
| `Enter`, `1`–`9` | Connect to the selection / one of the first nine results |
| `/` | Search |
| `f` | Filter by server, tenant, site, or role |
| `m`, `l` | Toggle favorite / connect to most recent selection |
| `p`, `i` | Ping and traceroute / toggle service details |
| `s` | Sync all servers and refresh the selector |
| `q` | Return to the list; does not quit |
| `Esc`, `Ctrl+C` | Exit without connecting |

Filter categories can be combined with all/any matching; selected values within a category are alternatives. Saved presets can be created, applied, and deleted from the filter menu. Favorites and up to eight recent selections are stored in `<user cache dir>/nb-connect/launcher-state.json`, independently of the service-cache path.

### CLI connections

Bare `nbcon` is shorthand for `nbcon connect`. Use `--target` and `--service` together for a direct connection; add `--server` to disambiguate servers.

```sh
nbcon connect --server production --target router-01 --service sshd
nbcon connect --target router-01 --service sshd --dry-run
nbcon connect --target console-01 --service telnet --endpoint 192.0.2.20:23
```

SSH and SSHD services require TCP and use the configured SSH user and optional identity file. Telnet services require TCP and invoke the local `telnet` client. Other services can be cached and listed, but cannot be connected. `--dry-run` prints the SSH or Telnet invocation; `--refresh` syncs all configured servers before connecting.

### Multiple NetBox servers

Add each server and its token under the same name in the two YAML files. `nbcon sync [server]` syncs one server and preserves other servers' cached entries when the existing cache is readable; otherwise, the resulting cache contains only that server. `nbcon sync` syncs all. If some servers fail, successful results are still cached and the command exits non-zero; if all fail, the cache is unchanged. For `connect`, `--server` takes precedence over positional `[server]`.

## Configuration Reference

`config.yaml` and `credentials.yaml` are separate YAML files. Unknown fields are ignored. Config and cache paths can be overridden with CLI flags or environment variables; defaults and precedence are in [CLI Reference](#cli-reference).

### Public configuration (`config.yaml`)

Required application configuration: at least one `netbox.servers` entry, each with a name and URL. Other public settings are optional; some are needed only for specific features (for example, an SSH user is required to connect via SSH/SSHD, not to run or list the application).

#### NetBox servers

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `netbox` | mapping | Yes | None | Top-level NetBox settings. |
| `netbox.servers` | list of mappings | Yes | None | At least one server; names must be unique, case-insensitively. |
| `netbox.servers[].name` | string | Yes | None | Server identifier for credentials and filters; whitespace is trimmed. |
| `netbox.servers[].url` | string | Yes | None | Base URL beginning with `http://` or `https://`; surrounding whitespace and trailing slashes are removed. |
| `netbox.servers[].ssh` | mapping | No | Unset | Optional server-specific SSH settings. Uses the SSH schema below and fully replaces global SSH settings. |

#### Services

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `services` | mapping | No | Empty | Service selection settings. |
| `services.enabled` | string list | No | Empty list | NetBox service names to cache; matching ignores case and surrounding whitespace. Empty means no NetBox services are selected. Tag-discovered SSH entries are separate. |

#### Discovery

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `discovery` | mapping | No | Empty | Optional tagged-device and VM discovery settings. |
| `discovery.ssh_tags` | string list | No | Empty list | NetBox tag names or slugs. Sync adds TCP port 22 SSH entries for matching active devices and VMs with a primary IP. |
| `discovery.prefer_ip` | string | No | Unset (automatic) | For discovered endpoints, prefer `ipv4` or `ipv6`; falls back to the other primary IP family. Automatic order is NetBox primary IP, IPv4, then IPv6. Does not affect NetBox service endpoints. Other values are rejected. |

#### SSH

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `ssh` | mapping | No | Empty | Global SSH settings for servers without their own `netbox.servers[].ssh` block. |
| `ssh.default_user` | string | No | Empty string | SSH login name used verbatim. Required to connect to SSH/SSHD, not for other application functions. |
| `ssh.keys` | mapping: username to key settings | No | Empty mapping | Maps usernames to identity-file settings. Only an exact, case-sensitive username match with `default_user` is used; other entries are ignored. |
| `ssh.keys.<user>.identity_file` | string | No | Empty string | Path passed to `ssh -i`; only `~` and `~/...` are expanded. |

The same SSH settings may be placed under `netbox.servers[].ssh`. When present, that block replaces the global SSH configuration entirely; omitted values are not inherited.

For a non-default key, map the exact `default_user` name to its identity-file path. The private key contents stay in the local file; YAML stores only its path:

```yaml
ssh:
  default_user: admin
  keys:
    admin:
      identity_file: ~/.ssh/netbox_admin
```

#### Cache, ping, and launcher

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `cache` | mapping | No | Empty | Cache settings. |
| `cache.ttl` | duration string | No | `15m` | Go duration syntax, such as `30s`, `15m`, or `1h`. Currently only parsed and validated; it has no effect on cache expiration. |
| `ping` | mapping | No | Empty | TUI ping settings. |
| `ping.count` | integer | No | `4` | ICMP requests passed to `ping -c`. Unset or `0` selects `4`; negative values are rejected. |
| `launcher` | mapping | No | Empty | TUI settings. |
| `launcher.info_panel_open_by_default` | boolean | No | `true` | Open the info panel by default when the terminal is wide enough. |

#### Saved filters

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `filters` | list of mappings | No | Empty list | Saved selector presets. Preset names must be unique, case-insensitively. |
| `filters[].name` | string | Yes, per preset | None | Preset name; trimmed and matched case-insensitively. |
| `filters[].server` | string | No | Empty | Single-server shorthand, merged with `servers` if both are set. |
| `filters[].servers` | string or string list | No | Empty | Server names; a single scalar is accepted as one value. |
| `filters[].match` | string | No | `all` | `all` requires every selected category; `any` requires one or more. Matching is case-insensitive; other values are rejected. |
| `filters[].tenants` | string or string list | No | Empty | Tenant values; accepts a scalar or list. |
| `filters[].sites` | string or string list | No | Empty | Site values; accepts a scalar or list. |
| `filters[].roles` | string or string list | No | Empty | Role values; accepts a scalar or list. |

Preset list values are trimmed, empty items dropped, and duplicates removed. Tenant/site/role values match exactly and case-sensitively. Saving a preset with an existing name replaces it.

```yaml
filters:
  - name: production VPN
    server: production
    match: all
    tenants: [network-team]
    sites: [hq]
    roles: [vpn-gateway]
```

### Credentials (`credentials.yaml`)

The credentials file is needed for synchronization; cached listing and connections do not read it.

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `netbox` | mapping | Yes | None | Credentials root. |
| `netbox.servers` | mapping | Yes | None | Must contain at least one server entry. Each server being synced needs a matching entry. |
| `netbox.servers.<name>.token` | string | Yes, per synced server | None | Token matched by server name, case-insensitively. Whitespace is trimmed; empty tokens are missing. Tokens beginning `nbt_` use Bearer authorization; others use Token authorization. |

### NixOS module

The flake exports `nixosModules.default`. Module options are under `services.nbcon`:

| Option | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `services.nbcon.enable` | boolean | No | `false` | Enable the module and install the package. |
| `services.nbcon.package` | package | No | Flake's `nbcon` package | Package added to `environment.systemPackages`. |
| `services.nbcon.settings` | YAML-compatible attribute set | No | `{}` | Public config written to `/etc/nbcon/config.yaml`. |
| `services.nbcon.credentials` | YAML-compatible attribute set or `null` | Conditionally | `null` | Inline credentials written to `/etc/nbcon/credentials.yaml`; secrets are stored in the Nix store. |
| `services.nbcon.credentialsFile` | string or `null` | Conditionally | `null` | External credentials path; recommended for secrets. |
| `services.nbcon.cachePath` | string or `null` | No | `null` | Optional cache path exported as `NBCON_CACHE`. |

When enabled, exactly one of `credentials` and `credentialsFile` must be set. Example:

```nix
services.nbcon = {
  enable = true;
  settings = {
    netbox.servers = [
      { name = "production"; url = "https://netbox.example.com"; }
    ];
    services.enabled = [ "sshd" ];
    ssh.default_user = "admin";
  };
  credentialsFile = "/run/secrets/nbcon-credentials.yaml";
};
```

The module exports `NBCON_CONFIG` and `NBCON_CREDENTIALS`; it exports `NBCON_CACHE` only when `cachePath` is set.

## CLI Reference

### Commands

| Command | Description | Default |
| --- | --- | --- |
| `nbcon [server]` | Open the selector, optionally filtered to a server; shorthand for `connect`. | No server filter |
| `nbcon connect [server]` | Connect to a cached service, interactively by default. | Opens selector |
| `nbcon sync [server]` | Sync all servers or the named server into the cache. | All servers |
| `nbcon list` | Print services from the local cache. | — |
| `nbcon completion <shell>` | Generate shell completion; shells: `bash`, `fish`, `powershell`, `zsh`. | — |
| `nbcon help [command]` | Show command help. | Root help |

### Flags

`--config`, `--credentials`, and `--cache` are persistent. Connection flags are available on `connect` and the root shorthand; `--debug-api` is also available on `sync`.

| Flag | Description | Default |
| --- | --- | --- |
| `--config <path>` | Public YAML config path. | OS user config dir/`nb-connect/config.yaml` |
| `--credentials <path>` | Credentials YAML path. | `credentials.yaml` beside selected config |
| `--cache <path>` | Service cache path. | OS user cache dir/`nb-connect/services.json` |
| `--server <name>` | Filter connection by server; takes precedence over positional `[server]`. | Empty |
| `--target <name>` | Device or VM name; use with `--service`. | Empty |
| `--service <name>` | NetBox service name; use with `--target`. | Empty |
| `--endpoint <host:port>` | Override the endpoint; required when the matching cached service has zero or multiple endpoints. The override is not checked against NetBox's endpoints. | Empty |
| `--preset <name>` | Apply a saved selector preset; in explicit mode a single preset server can disambiguate. | Empty |
| `--last`, `-l` | Connect to the most recent cached launcher selection. | `false` |
| `--refresh` | Sync all configured servers before connecting. | `false` |
| `--dry-run` | Print the generated SSH or Telnet invocation. | `false` |
| `--debug-api` | Print NetBox request URLs and response status/bodies to stderr. On `connect`, works with `--refresh`. | `false` |
| `--setup` | Create missing config and credentials files from the examples after confirmation, then exit. | `false` |
| `--show-config` | Print loaded public config with defaults; does not read credentials or cache. | `false` |
| `--version`, `-v` | Print application version (root command). | `false` |
| `--help`, `-h` | Show command help. | — |

`--last` cannot be combined with `--target`, `--service`, `--endpoint`, or `--preset`. `--endpoint` requires both `--target` and `--service`.
API debug response bodies may contain infrastructure names and addresses.

```sh
nbcon sync --debug-api
nbcon sync production
nbcon list --cache /tmp/services.json
nbcon connect --target router-01 --service sshd --dry-run
nbcon connect --server production --target router-01 --service sshd --refresh
```

### Environment variables and path precedence

For paths, explicit flags take precedence over environment variables, which take precedence over defaults. Blank `NBCON_*` values are ignored.

| Variable | Purpose | Default |
| --- | --- | --- |
| `NBCON_CONFIG` | Public config path | OS user config dir/`nb-connect/config.yaml` |
| `NBCON_CREDENTIALS` | Credentials path | `credentials.yaml` beside selected config |
| `NBCON_CACHE` | Cache path | OS user cache dir/`nb-connect/services.json` |
| `XDG_CONFIG_HOME` | Linux user config directory for the default config path | `~/.config` |
| `XDG_CACHE_HOME` | Linux user cache directory for the default cache path | `~/.cache` |
| `NO_COLOR` | Disable TUI colors when non-empty | Unset |
| `TERM` | Colors disabled when unset or `dumb` | Terminal-dependent |

## Troubleshooting

| Problem | Likely cause | Solution |
| --- | --- | --- |
| No cached services or endpoints. | No successful sync or no enabled services with usable endpoints. | Check `services.enabled` and run `nbcon sync`. |
| Configuration validation fails. | A required server field is missing or a value such as `discovery.prefer_ip`, `cache.ttl`, `ping.count`, or a filter preset is invalid. | Correct the field named in the error. `--show-config` also validates the file, so it cannot print an invalid configuration. |
| Sync reports a missing/rejected token. | Missing credentials entry, invalid token, or insufficient API access. | Add the matching token and verify its NetBox access. |
| SSH connection has no user. | Effective `ssh.default_user` is empty. | Set the global user or check the server-specific SSH block. |
| Unsupported service or protocol. | Only SSH/SSHD and Telnet over TCP have connectors. | Use a supported service or another client. |
| Connection has zero or multiple endpoints. | A matching cached service has no endpoint or more than one. | Supply `--endpoint host:port`; it must identify a matching cached service, but need not match an endpoint stored in NetBox. |
| Local client cannot run. | `ssh`, `telnet`, `ping`, or `traceroute` is missing from `PATH`. | Install the needed client. |

## License

GNU General Public License v3.0. See [LICENSE](LICENSE).
