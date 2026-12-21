package config

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// NetworkSettings represents global network-wide peering and routing configurations
type NetworkSettings struct {
	Name                   string         `json:"name,omitempty"`                     // Network name (default Easy42)
	PublicASN              uint64         `json:"public_asn,omitempty"`               // Public / DN42 ASN (e.g. 4242421234)
	Prefixes               []string       `json:"prefixes,omitempty"`                 // Prefixes permitted for peering (export and import)
	DisallowedDN42Networks []string       `json:"disallowed_dn42_networks,omitempty"` // Disallowed CIDRs for dn42 (used by built-in dn42 policy)
	DisallowedDN42CIDRs    []string       `json:"disallowed_dn42_cidrs,omitempty"`    // Alias for disallowed_dn42_networks
	FlapAlertedAddress     string         `json:"flapalerted_address,omitempty"`      // FlapAlerted instance IP address
	FlapAlertedPort        int            `json:"flapalerted_port,omitempty"`         // FlapAlerted BGP port (default 1790)
	FlapAlertedASN         uint64         `json:"flapalerted_asn,omitempty"`          // FlapAlerted BGP ASN (default 4224420000)
	FlapAlertedURL         string         `json:"flapalerted_url,omitempty"`          // FlapAlerted web/dashboard base URL
	ExtraHosts             string         `json:"extra_hosts,omitempty"`              // Custom global /etc/hosts records
	BirdImportFilter       string         `json:"bird_import_filter,omitempty"`       // Global custom BIRD snippet appended to import filter block end
	BirdExportFilter       string         `json:"bird_export_filter,omitempty"`       // Global custom BIRD snippet appended to export filter block end
	BirdPreSnippet         string         `json:"bird_pre_snippet,omitempty"`         // Global custom BIRD snippet inserted in early position of bird_easy42.conf (before bird_hooks_pre)
	BirdPostSnippet        string         `json:"bird_post_snippet,omitempty"`        // Global custom BIRD snippet appended at end of bird_easy42.conf (before bird_hooks)
	Data                   map[string]any `json:"data"`                               // Advanced custom network config
}

// GetName returns the configured network name or "Easy42" if empty
func (s *NetworkSettings) GetName() string {
	if s == nil || strings.TrimSpace(s.Name) == "" {
		return "Easy42"
	}
	return strings.TrimSpace(s.Name)
}

// GetFlapAlertedAddress returns the configured FlapAlerted IP address
func (s *NetworkSettings) GetFlapAlertedAddress() string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(s.FlapAlertedAddress)
}

// GetFlapAlertedPort returns the configured FlapAlerted BGP port (default 1790)
func (s *NetworkSettings) GetFlapAlertedPort() int {
	if s == nil || s.FlapAlertedPort <= 0 {
		return 1790
	}
	return s.FlapAlertedPort
}

// GetFlapAlertedASN returns the configured FlapAlerted ASN (default 4224420000)
func (s *NetworkSettings) GetFlapAlertedASN() uint64 {
	if s == nil || s.FlapAlertedASN <= 0 {
		return 4224420000
	}
	return s.FlapAlertedASN
}

// GetFlapAlertedURL returns the configured FlapAlerted URL or derives it from FlapAlertedAddress and port 8699
func (s *NetworkSettings) GetFlapAlertedURL() string {
	if s == nil {
		return ""
	}
	raw := strings.TrimSpace(s.FlapAlertedURL)
	if raw != "" {
		if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
			return "http://" + raw
		}
		return raw
	}
	addr := s.GetFlapAlertedAddress()
	if addr == "" {
		return ""
	}
	if strings.Contains(addr, ":") && !strings.HasPrefix(addr, "[") {
		return fmt.Sprintf("http://[%s]:8699", addr)
	}
	return fmt.Sprintf("http://%s:8699", addr)
}

// EffectiveBirdImportFilter returns the configured global BIRD import filter snippet or empty string if unset
func (s *NetworkSettings) EffectiveBirdImportFilter() string {
	if s != nil {
		return strings.TrimSpace(s.BirdImportFilter)
	}
	return ""
}

// EffectiveBirdExportFilter returns the configured global BIRD export filter snippet or empty string if unset
func (s *NetworkSettings) EffectiveBirdExportFilter() string {
	if s != nil {
		return strings.TrimSpace(s.BirdExportFilter)
	}
	return ""
}

// EffectiveBirdPreSnippet returns the configured global BIRD pre snippet or empty string if unset
func (s *NetworkSettings) EffectiveBirdPreSnippet() string {
	if s != nil {
		return strings.TrimSpace(s.BirdPreSnippet)
	}
	return ""
}

// EffectiveBirdPostSnippet returns the configured global BIRD post snippet or empty string if unset
func (s *NetworkSettings) EffectiveBirdPostSnippet() string {
	if s != nil {
		return strings.TrimSpace(s.BirdPostSnippet)
	}
	return ""
}

// Block represents a visual block grouping of nodes on the topology graph
type Block struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Color  string   `json:"color,omitempty"`
	X      float64  `json:"x"`
	Y      float64  `json:"y"`
	Width  float64  `json:"width,omitempty"`
	Height float64  `json:"height,omitempty"`
	Nodes  []string `json:"nodes,omitempty"`
}

// DNSCustomRecordRule defines a rule for generating custom Cloudflare DNS records per matching node
type DNSCustomRecordRule struct {
	TargetNodes map[string]string `json:"target_nodes,omitempty"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Value       string            `json:"value"`
	TTL         string            `json:"ttl,omitempty"`
	Proxied     bool              `json:"proxied,omitempty"`
}

// DNSSSHFPRule defines a rule for generating SSHFP DNS records from agent-collected SSH host keys
type DNSSSHFPRule struct {
	TargetNodes map[string]string `json:"target_nodes,omitempty"`
	Algorithms  []int             `json:"algorithms"`
}

// DNSConfig represents Cloudflare DNS integration configuration
type DNSConfig struct {
	ZoneID             string                `json:"zone_id,omitempty"`
	APIToken           string                `json:"api_token,omitempty"`
	BaseDomain         string                `json:"base_domain,omitempty"`
	PublishIPv6OwnName bool                  `json:"publish_ipv6_own_name,omitempty"`
	CustomRecords      []DNSCustomRecordRule `json:"custom_records,omitempty"`
	SSHFPRules         []DNSSSHFPRule        `json:"sshfp_rules,omitempty"`
}

func (d *DNSConfig) UnmarshalJSON(data []byte) error {
	type Alias DNSConfig
	aux := struct {
		*Alias
		CloudflareZoneID      string `json:"cloudflare_zone_id,omitempty"`
		CloudflareAPIToken    string `json:"cloudflare_api_token,omitempty"`
		PublishIPv6OwnNameAlt *bool  `json:"publish_main_ipv6_to_own_name,omitempty"`
	}{
		Alias: (*Alias)(d),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if d.ZoneID == "" && aux.CloudflareZoneID != "" {
		d.ZoneID = aux.CloudflareZoneID
	}
	if d.APIToken == "" && aux.CloudflareAPIToken != "" {
		d.APIToken = aux.CloudflareAPIToken
	}
	if aux.PublishIPv6OwnNameAlt != nil {
		d.PublishIPv6OwnName = *aux.PublishIPv6OwnNameAlt
	}
	return nil
}

func (d DNSConfig) IsConfigured() bool {
	return strings.TrimSpace(d.ZoneID) != "" &&
		strings.TrimSpace(d.APIToken) != "" &&
		strings.TrimSpace(d.BaseDomain) != ""
}

// DefaultRetentionDays defines the default data retention period in days for summarized metrics and cron results
const DefaultRetentionDays = 47

// DefaultRawRetentionDays defines the default retention period in days for high-resolution raw telemetry and logs
const DefaultRawRetentionDays = 2

// DatabaseSettings represents user-configurable settings for data storage and retention
type DatabaseSettings struct {
	RetentionDays    int `json:"retention_days,omitempty"`
	RawRetentionDays int `json:"raw_retention_days,omitempty"`
}

// GetRetentionDays returns the retention days or DefaultRetentionDays if <= 0
func (d *DatabaseSettings) GetRetentionDays() int {
	if d == nil || d.RetentionDays <= 0 {
		return DefaultRetentionDays
	}
	return d.RetentionDays
}

// GetRawRetentionDays returns the raw retention days or DefaultRawRetentionDays if <= 0
func (d *DatabaseSettings) GetRawRetentionDays() int {
	if d == nil || d.RawRetentionDays <= 0 {
		return DefaultRawRetentionDays
	}
	return d.RawRetentionDays
}

// Config represents the top-level configuration stored in config.json
type Config struct {
	PasswordHash      string               `json:"password_hash"`
	EncryptedDEK      string               `json:"encrypted_dek"`
	SessionSecret     string               `json:"session_secret"`
	NetworkSettings   NetworkSettings      `json:"network_settings,omitempty"`
	NetworkPolicies   []NetworkPolicy      `json:"network_policies,omitempty"`
	Nodes             []Node               `json:"nodes"`
	Links             []Link               `json:"links"`
	LookingGlassTasks []LookingGlassTask   `json:"looking_glass_tasks,omitempty"`
	CronTasks         []CronTask           `json:"cron_tasks,omitempty"`
	Apps              []App                `json:"apps,omitempty"`
	AppVariables      []AppVariable        `json:"app_variables,omitempty"`
	SSHKeyRules       []SSHKeyRule         `json:"ssh_key_rules,omitempty"`
	Blocks            []Block              `json:"blocks,omitempty"`
	DNS               DNSConfig            `json:"dns,omitempty"`
	Templates         []ConfigTemplate     `json:"templates,omitempty"`
	ServerTasks       []ServerTaskConfig   `json:"server_tasks,omitempty"`
	Database          DatabaseSettings     `json:"database,omitempty"`
	Integrations      IntegrationsSettings `json:"integrations,omitempty"`
	MCP               MCPSettings          `json:"mcp,omitempty"`
	CustomAPIs        []CustomAPI          `json:"custom_apis,omitempty"`
	ConfigChanges     []ConfigChange       `json:"config_changes,omitempty"`
}

// GetMCPSettings returns current MCP settings or defaults if not configured
func (c *Config) GetMCPSettings() MCPSettings {
	if c == nil {
		return MCPSettings{
			Enabled:           true,
			ReadOnlyToken:     GenerateMCPToken("ro"),
			FullControlToken:  GenerateMCPToken("full"),
			OAuthClientID:     "easy42-mcp",
			OAuthClientSecret: GenerateOAuthSecret(),
		}
	}
	s := c.MCP
	if s.ReadOnlyToken == "" {
		s.ReadOnlyToken = GenerateMCPToken("ro")
	}
	if s.FullControlToken == "" {
		s.FullControlToken = GenerateMCPToken("full")
	}
	if s.OAuthClientID == "" {
		s.OAuthClientID = "easy42-mcp"
	}
	if s.OAuthClientSecret == "" {
		s.OAuthClientSecret = GenerateOAuthSecret()
	}
	return s
}

// ConfigChange represents a saved, named config patch snippet
type ConfigChange struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Content     string    `json:"content"`
	Format      string    `json:"format,omitempty"` // "json" or "yaml"
	CreatedAt   time.Time `json:"created_at,omitempty"`
	ModifiedAt  time.Time `json:"modified_at,omitempty"`
}

// GetRetentionDays returns the configured retention days or DefaultRetentionDays
func (c *Config) GetRetentionDays() int {
	if c == nil {
		return DefaultRetentionDays
	}
	return c.Database.GetRetentionDays()
}

// GetRawRetentionDays returns the configured raw retention days or DefaultRawRetentionDays
func (c *Config) GetRawRetentionDays() int {
	if c == nil {
		return DefaultRawRetentionDays
	}
	return c.Database.GetRawRetentionDays()
}

// ServerTaskConfig represents user-configurable settings for a server background task
type ServerTaskConfig struct {
	ID       string `json:"id"`
	CronExpr string `json:"cron_expr"`
	Enabled  bool   `json:"enabled"`
}

// PortSpec handles single ports (51820), port ranges ("2000-2999"), or object ({port, external_port})
type PortSpec struct {
	Port         int    `json:"port,omitempty"`
	ExternalPort int    `json:"external_port,omitempty"`
	Range        string `json:"range,omitempty"`
}

func (p PortSpec) MarshalJSON() ([]byte, error) {
	if p.Range != "" {
		return json.Marshal(p.Range)
	}
	if p.ExternalPort != 0 && p.ExternalPort != p.Port {
		return json.Marshal(map[string]int{
			"port":          p.Port,
			"external_port": p.ExternalPort,
		})
	}
	if p.Port != 0 {
		return json.Marshal(p.Port)
	}
	return json.Marshal(map[string]int{
		"port":          p.Port,
		"external_port": p.ExternalPort,
	})
}

func (p *PortSpec) UnmarshalJSON(data []byte) error {
	// Try single integer
	var portNum int
	if err := json.Unmarshal(data, &portNum); err == nil {
		p.Port = portNum
		p.ExternalPort = portNum
		return nil
	}

	// Try string (range or single port as string)
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		if strings.Contains(str, "-") {
			p.Range = str
			return nil
		}
		if num, err := strconv.Atoi(str); err == nil {
			p.Port = num
			p.ExternalPort = num
			return nil
		}
		p.Range = str
		return nil
	}

	// Try object
	type portObj struct {
		Port         int `json:"port"`
		ExternalPort int `json:"external_port"`
	}
	var po portObj
	if err := json.Unmarshal(data, &po); err == nil {
		p.Port = po.Port
		if po.ExternalPort != 0 {
			p.ExternalPort = po.ExternalPort
		} else {
			p.ExternalPort = po.Port
		}
		return nil
	}

	return fmt.Errorf("invalid port spec: %s", string(data))
}

// Entrypoint represents an external entrypoint of a node
type Entrypoint struct {
	IP    string     `json:"ip,omitempty"`
	Ports []PortSpec `json:"ports,omitempty"`
	Tags  []string   `json:"tags,omitempty"`
	MTU   int        `json:"mtu,omitempty"`
}

// IsNone checks if this is the "none" endpoint (strictly behind NAT/firewall)
func (e *Entrypoint) IsNone() bool {
	return strings.TrimSpace(e.IP) == ""
}

// KernelRouteRule represents routes to import from a specific Linux kernel table into BIRD
type KernelRouteRule struct {
	Table    int      `json:"table"`
	Prefixes []string `json:"prefixes"`
}

// ConfigHook represents a custom configuration snippet to be injected into generated configs (BIRD, WireGuard, nftables)
type ConfigHook struct {
	Type    string `json:"type" yaml:"type"`                         // Hook type, e.g. "bird", "bird.pre", "wg.interface", "wg.peer", "wg.post", "nft.table", "nft.pre", "nft"
	Target  string `json:"target,omitempty" yaml:"target,omitempty"` // Optional target filter (e.g. interface or peer name for WG)
	Content string `json:"content" yaml:"content"`                   // Custom config snippet
}

// Hook is an alias for ConfigHook
type Hook = ConfigHook

// DefaultClientAllowedIPs returns the default extra AllowedIPs CIDRs for a client node's WireGuard peer.
func DefaultClientAllowedIPs() []string {
	return []string{"0.0.0.0/1", "128.0.0.0/1", "::/1", "8000::/1"}
}

// Node represents a device/node in the network
type Node struct {
	Name                    string            `json:"name"`                              // Node name / hostname (WireGuard interface wg42* is truncated to 15 chars)
	Host                    string            `json:"host,omitempty"`                    // SSH host / alias / IP (omitted for external/client peers)
	IsExternal              bool              `json:"is_external,omitempty"`             // True if external unmanaged peer (e.g. DN42)
	IsClient                bool              `json:"is_client,omitempty"`               // True if client node (unmanaged, belongs to one internal node, WireGuard-only)
	ClientParent            string            `json:"client_parent,omitempty"`           // Name of the internal node this client node belongs to
	ClientAllowedIPs        []string          `json:"client_allowed_ips,omitempty"`      // Extra AllowedIPs CIDRs for the client node's downloaded wg.conf
	ClientAdvertiseMainIP   bool              `json:"client_advertise_main_ip,omitempty"` // Use client's main IP/IP6 as wg tunnel IP and advertise via parent BGP
	Caption                 string            `json:"caption,omitempty"`                 // Optional short description (plain text, one short sentence) of the node
	Description             string            `json:"description,omitempty"`  // Optional description / contact info
	Note                    string            `json:"note,omitempty"`         // Markdown format text note
	IP                      string            `json:"ip,omitempty"`           // Main IPv4 (e.g. 192.168.100.1)
	IP6                     string            `json:"ip6,omitempty"`          // Main IPv6 (e.g. fd42:a159:f9f0::1)
	ExternalIP              string            `json:"external_ip,omitempty"`  // External / DN42 IPv4 (e.g. 172.20.x.x)
	ExternalIP6             string            `json:"external_ip6,omitempty"` // External / DN42 IPv6 (e.g. fd42:a159:f9f0::d)
	Interface               string            `json:"interface,omitempty"`    // Main IP interface name (e.g. lo, dn42, eth0)
	ASN                     uint64            `json:"asn"`                    // AS Number (default in 4224420000..4224429999 or external ASN)
	Entrypoints             []Entrypoint      `json:"entrypoints,omitempty"`  // External entrypoints
	Tags                    []string          `json:"tags,omitempty"`
	Table                   int               `json:"table,omitempty"`                                                                  // Main routing table bird used to export BGP learned routing to (defaults to 254)
	ExternalTable           int               `json:"external_table,omitempty"`                                                         // Routing table for routes learned from external BGP peers (if set and != Table)
	InternetTable           int               `json:"internet_table,omitempty"`                                                         // Routing table for Internet routes learned from peers (if set and != Table)
	Metric                  *int              `json:"metric,omitempty"`                                                                 // Global metric when bird export routes to kernel
	StaticRoutes            []string          `json:"static_routes,omitempty"`                                                          // CIDR prefix list unconditionally broadcast via BGP. Prefix with '@' to prevent exporting as unreachable route to kernel.
	Routes                  []KernelRouteRule `json:"routes,omitempty"`                                                                 // Kernel routes imported from kernel tables and broadcast via BGP
	ConfigHooks             []ConfigHook      `json:"config_hooks,omitempty"`                                                           // Custom configuration injection hooks
	WgTemplate              string            `json:"wg_template,omitempty"`                                                            // Custom WireGuard template ID/name (empty for default)
	BirdTemplate            string            `json:"bird_template,omitempty"`                                                          // Custom BIRD template ID/name (empty for default)
	NftTemplate             string            `json:"nft_template,omitempty"`                                                           // Custom nftables template ID/name (empty for default)
	X                       *float64          `json:"x,omitempty"`                                                                      // Graph X coordinate
	Y                       *float64          `json:"y,omitempty"`                                                                      // Graph Y coordinate
	ModifiedAt              time.Time         `json:"modified_at,omitempty"`                                                            // Last updated timestamp
	Mode                    string            `json:"mode,omitempty"`                                                                   // "ssh" (default) or "agent"
	AgentToken              string            `json:"agent_token,omitempty"`                                                            // Static shared token for agent authentication
	AgentVersion            string            `json:"agent_version,omitempty"`                                                          // Reported agent version
	AgentLastSeen           time.Time         `json:"agent_last_seen,omitempty"`                                                        // Timestamp of last agent heartbeat/report
	EnableFA                bool              `json:"enable_fa,omitempty"`                                                              // Enable FlapAlerted BGP peering
	UpdateHosts             bool              `json:"update_hosts,omitempty"`                                                           // Enable managing /etc/hosts file of the node
	ExtraHosts              string            `json:"extra_hosts,omitempty"`                                                            // Custom node /etc/hosts records
	CustomNetworkScript     string            `json:"custom_network_script,omitempty"`                                                  // Custom shell script for node network manager (e.g. policy routing)
	RouteReflector          bool              `json:"route_reflector,omitempty" yaml:"route_reflector,omitempty"`                       // True if node acts as BGP Route Reflector for internal iBGP peers
	EnableDynamicBirdConfig bool              `json:"enable_dynamic_bird_config,omitempty" yaml:"enable_dynamic_bird_config,omitempty"` // Enable dynamic BIRD config file (/etc/bird_easy42_dynamic.conf)
}

// IsUnmanaged returns true if the node is not managed by Easy42 via SSH or agent (external or client node).
func (n *Node) IsUnmanaged() bool {
	if n == nil {
		return false
	}
	return n.IsExternal || n.IsClient
}

// HasRoutableMainIP returns true if the node's main IP/IP6 is routable in the Easy42 cluster
// (all managed internal nodes, plus client nodes with ClientAdvertiseMainIP enabled).
func (n *Node) HasRoutableMainIP() bool {
	if n == nil {
		return false
	}
	if !n.IsUnmanaged() {
		return true
	}
	return n.IsClient && n.ClientAdvertiseMainIP
}

// IsAgentMode returns true if the node is configured to use the agent
func (n *Node) IsAgentMode() bool {
	if n == nil {
		return false
	}
	return strings.EqualFold(n.Mode, "agent") || strings.TrimSpace(n.AgentToken) != ""
}

// ExternalIp returns ExternalIP if set, or IP if not set
func (n *Node) ExternalIp() string {
	if n == nil {
		return ""
	}
	if strings.TrimSpace(n.ExternalIP) != "" {
		return strings.TrimSpace(n.ExternalIP)
	}
	return strings.TrimSpace(n.IP)
}

// ExternalIp6 returns ExternalIP6 if set, or IP6 if not set
func (n *Node) ExternalIp6() string {
	if n == nil {
		return ""
	}
	if strings.TrimSpace(n.ExternalIP6) != "" {
		return strings.TrimSpace(n.ExternalIP6)
	}
	return strings.TrimSpace(n.IP6)
}

// Link type constants
const (
	LinkTypeWireGuard = "wireguard"
	LinkTypeManual    = "manual"
	LinkTypeVirtual   = "virtual"
)

// LinkEnd represents one endpoint of a link
// WireGuard obfuscator role constants (Phantun).
const (
	ObfuscatorNone          = "none"
	ObfuscatorPhantunClient = "phantun_client"
	ObfuscatorPhantunServer = "phantun_server"
)

// ObfuscatorParameters holds the locally generated (and user-editable) parameters
// for deploying a Phantun WireGuard obfuscator end.
type ObfuscatorParameters struct {
	LocalPort     int      `json:"local_port,omitempty"`     // Client: local UDP port WireGuard sends to (127.0.0.1:<local_port>)
	ServerPort    int      `json:"server_port,omitempty"`    // Server: public TCP listen port; Client: remote server TCP port
	WireGuardPort int      `json:"wireguard_port,omitempty"` // Server: local WireGuard UDP port Phantun forwards to
	TunName       string   `json:"tun_name,omitempty"`       // TUN interface name (max 15 chars)
	TunLocal      string   `json:"tun_local,omitempty"`      // TUN local IPv4 address
	TunPeer       string   `json:"tun_peer,omitempty"`       // TUN peer IPv4 address
	ExtraArgs     []string `json:"extra_args,omitempty"`     // Additional validated Phantun CLI arguments
}

// Clone returns a deep copy of the parameters.
func (p *ObfuscatorParameters) Clone() *ObfuscatorParameters {
	if p == nil {
		return nil
	}
	cp := *p
	cp.ExtraArgs = append([]string(nil), p.ExtraArgs...)
	return &cp
}

type LinkEnd struct {
	Name                string `json:"name"`
	Type                string `json:"type,omitempty"`             // "wireguard" (default) or "manual"
	Interface           string `json:"interface"`                  // e.g. wg42<peer>, wg42-<peer>, or manual tunnel iface
	Address             string `json:"address"`                    // e.g. fe80::192:168:100:10/64 or local ip
	Address4            string `json:"address4,omitempty"`         // Optional IPv4 link-local address (e.g. 169.254.x.x/32)
	NeighborAddress     string `json:"neighbor_address,omitempty"` // System-managed derivative of the peer's address; not manually editable
	ListenPort          int    `json:"listen_port"`                // Local device wg listening port
	Tag                 string `json:"tag,omitempty"`              // Optional entrypoint tag to pin this end's entrypoint IP (bypasses built-in tag matching)
	Endpoint            string `json:"endpoint,omitempty"`         // External access endpoint (optional)
	PrivateKey          string `json:"private_key,omitempty"`      // Encrypted base64 wireguard private key
	PublicKey           string `json:"public_key"`                 // Wireguard public key
	PersistentKeepalive int    `json:"persistent_keepalive"`       // Keepalive interval (25 or 0)
	MTU                 int    `json:"mtu,omitempty"`
	UseIp               bool   `json:"use_ip,omitempty"`            // Resolve peer's endpoint domain to IP in easy42 server
	ResolvedEndpoint    string `json:"resolved_endpoint,omitempty"` // Automatically resolved / actually used endpoint
	Policy              string `json:"policy,omitempty"`            // Network policy ID (e.g. default, dn42, none, or custom)
	Cost                int    `json:"cost,omitempty"`              // Link cost override (if non-zero, overrides policy cost)
	Fwmark              string `json:"fwmark,omitempty"`            // Local WireGuard [Interface] FwMark (overrides policy fwmark)
	Preference          *int   `json:"preference,omitempty"`        // BIRD peer BGP protocol preference (overrides policy preference)
	Mark                string `json:"mark,omitempty"`              // Netfilter mark for received packets from the link peer (overrides policy mark)
	RoutingPolicy       string `json:"routing_policy,omitempty"`    // BGP meta routing policy override (overrides policy routing policy)
	AddPaths            string `json:"add_paths,omitempty"`         // BGP add paths override ("off", "on", "rx", "tx", or "inherit" / empty to inherit)
	Psk                 string `json:"psk,omitempty"`               // Encrypted base64 wireguard preshared key
	Note                string `json:"note,omitempty"`              // Markdown format text note

	// WireGuard UDP-over-TCP obfuscation (Phantun), agent mode only.
	Obfuscator           string                `json:"obfuscator,omitempty"`            // "none" (default), "phantun_client", or "phantun_server"
	ObfuscatorParameters *ObfuscatorParameters `json:"obfuscator_parameters,omitempty"` // Generated on first enable; user editable afterwards
}

// ObfuscatorRole returns the normalized obfuscator role for this link end.
func (l *LinkEnd) ObfuscatorRole() string {
	if l == nil {
		return ObfuscatorNone
	}
	return NormalizeObfuscatorRole(l.Obfuscator)
}

// ObfuscatorEnabled reports whether this link end uses an obfuscator.
func (l *LinkEnd) ObfuscatorEnabled() bool {
	role := l.ObfuscatorRole()
	return role == ObfuscatorPhantunClient || role == ObfuscatorPhantunServer
}

// EffectiveMTU returns the WireGuard interface MTU for this endpoint. Phantun
// encapsulation adds overhead, so an obfuscated endpoint gets a 12-byte reduction.
func (l *LinkEnd) EffectiveMTU() int {
	if l == nil || l.MTU <= 0 {
		return 0
	}
	mtu := l.MTU
	if l.ObfuscatorEnabled() {
		mtu -= ObfuscatorMTUOverhead
		if mtu <= 0 {
			return 1
		}
	}
	return mtu
}

// NormalizeObfuscatorRole normalizes an obfuscator role, treating empty as "none".
func NormalizeObfuscatorRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", ObfuscatorNone:
		return ObfuscatorNone
	case ObfuscatorPhantunClient:
		return ObfuscatorPhantunClient
	case ObfuscatorPhantunServer:
		return ObfuscatorPhantunServer
	default:
		return strings.ToLower(strings.TrimSpace(role))
	}
}

// ComplementObfuscatorRole returns the opposite side role.
func ComplementObfuscatorRole(role string) string {
	switch NormalizeObfuscatorRole(role) {
	case ObfuscatorPhantunClient:
		return ObfuscatorPhantunServer
	case ObfuscatorPhantunServer:
		return ObfuscatorPhantunClient
	default:
		return ObfuscatorNone
	}
}

// LinkType returns the link type for LinkEnd ("wireguard" by default, or "manual")
func (l *LinkEnd) LinkType() string {
	if l == nil || strings.TrimSpace(l.Type) == "" {
		return LinkTypeWireGuard
	}
	return strings.ToLower(strings.TrimSpace(l.Type))
}

// IsManual returns whether this LinkEnd is manual
func (l *LinkEnd) IsManual() bool {
	return l != nil && l.LinkType() == LinkTypeManual
}

// IsVirtual returns whether this LinkEnd is virtual
func (l *LinkEnd) IsVirtual() bool {
	return l != nil && l.LinkType() == LinkTypeVirtual
}

// UseIP returns whether UseIp is enabled on the LinkEnd
func (l *LinkEnd) UseIP() bool {
	if l == nil {
		return false
	}
	return l.UseIp
}

// Link represents a link between two nodes
type Link struct {
	Type       string    `json:"type,omitempty"` // "wireguard" (default), "manual", or "virtual"
	From       LinkEnd   `json:"from"`
	To         LinkEnd   `json:"to"`
	Tags       []string  `json:"tags,omitempty"`
	AssignIPv4 bool      `json:"assign_ipv4,omitempty"` // Assign IPv4 link-local address (169.254.X.X/32) to wg interface
	Psk        string    `json:"psk,omitempty"`         // Encrypted base64 wireguard preshared key
	DisableBFD bool      `json:"disable_bfd,omitempty"` // Disable BFD for BGP session
	Disabled   bool      `json:"disabled,omitempty"`    // Link disabled flag (treated as deleted on node sync)
	Note       string    `json:"note,omitempty"`        // Markdown format text note
	ModifiedAt time.Time `json:"modified_at,omitempty"` // Last updated timestamp
}

// LinkType returns the link type for Link ("wireguard" by default, "manual", or "virtual")
func (l *Link) LinkType() string {
	if l == nil {
		return LinkTypeWireGuard
	}
	if strings.TrimSpace(l.Type) != "" {
		return strings.ToLower(strings.TrimSpace(l.Type))
	}
	if l.From.IsVirtual() || l.To.IsVirtual() {
		return LinkTypeVirtual
	}
	if l.From.IsManual() || l.To.IsManual() {
		return LinkTypeManual
	}
	return LinkTypeWireGuard
}

// IsManual returns whether this link is manual
func (l *Link) IsManual() bool {
	return l != nil && l.LinkType() == LinkTypeManual
}

// IsVirtual returns whether this link is virtual
func (l *Link) IsVirtual() bool {
	return l != nil && l.LinkType() == LinkTypeVirtual
}

// InterfaceInfo represents an interface on a remote machine
type InterfaceInfo struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Up        bool     `json:"up"`
	Type      string   `json:"type,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	Flags     uint32   `json:"flags"`
	RxBytes   uint64   `json:"rx_bytes,omitempty"`
	TxBytes   uint64   `json:"tx_bytes,omitempty"`
}

const (
	IfaceFlagPrimary  uint32 = 1 << 0 // Bit 0: Primary interface
	IfaceFlagPhysical uint32 = 1 << 1 // Bit 1: Physical interface
)

// WgPeerStatus represents runtime WireGuard peer info
type WgPeerStatus struct {
	PublicKey           string    `json:"public_key"`
	Endpoint            string    `json:"endpoint"`
	AllowedIPs          []string  `json:"allowed_ips"`
	LatestHandshake     time.Time `json:"latest_handshake"`
	TransferRxBytes     int64     `json:"transfer_rx_bytes"`
	TransferTxBytes     int64     `json:"transfer_tx_bytes"`
	PersistentKeepalive int       `json:"persistent_keepalive"`
}

// WgInterfaceStatus represents runtime WireGuard interface status on device
type WgInterfaceStatus struct {
	Name       string         `json:"name"`
	PublicKey  string         `json:"public_key"`
	ListenPort int            `json:"listen_port"`
	Peers      []WgPeerStatus `json:"peers"`
}

// DiskMetrics represents file system / disk usage metrics reported by a node agent
type DiskMetrics struct {
	Path       string `json:"path"`
	TotalBytes uint64 `json:"total_bytes"`
	UsedBytes  uint64 `json:"used_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
}

// SystemMetrics represents live hardware metrics reported by a node agent
type SystemMetrics struct {
	CPUPercent       float32       `json:"cpu_percent"`
	CPUCores         uint32        `json:"cpu_cores,omitempty"`
	MemoryUsedBytes  uint64        `json:"memory_used_bytes"`
	MemoryTotalBytes uint64        `json:"memory_total_bytes"`
	UptimeSeconds    uint64        `json:"uptime_seconds"`
	LoadAvg          []float32     `json:"load_avg,omitempty"`
	Disks            []DiskMetrics `json:"disks,omitempty"`
}

// NodeStatus represents cached runtime status of a node
type NodeStatus struct {
	Name             string              `json:"name"`
	Host             string              `json:"host"`
	Connected        bool                `json:"connected"`
	LastSeen         time.Time           `json:"last_seen"`
	Hostname         string              `json:"hostname"`
	Interfaces       []InterfaceInfo     `json:"interfaces"`
	WgInterfaces     []WgInterfaceStatus `json:"wg_interfaces"`
	Disks            []DiskMetrics       `json:"disks,omitempty"`
	Error            string              `json:"error,omitempty"`
	Mode             string              `json:"mode,omitempty"`
	AgentVersion     string              `json:"agent_version,omitempty"`
	RemoteIP         string              `json:"remote_ip,omitempty"`
	PrimaryInterface string              `json:"primary_interface,omitempty"`
	Metrics          *SystemMetrics      `json:"metrics,omitempty"`
}

// ActionType represents an action to execute on a node during sync
type ActionType string

const (
	ActionCreateConfig       ActionType = "create_config"
	ActionUpdateConfig       ActionType = "update_config"
	ActionDeleteConfig       ActionType = "delete_config"
	ActionUpInterface        ActionType = "up_interface"
	ActionSyncConfig         ActionType = "sync_config"
	ActionDownInterface      ActionType = "down_interface"
	ActionSyncBirdConfig     ActionType = "sync_bird"
	ActionSyncNftablesConfig ActionType = "sync_nftables"
	ActionSyncRoaConfig      ActionType = "sync_roa"
	ActionSyncHosts          ActionType = "sync_hosts"
	ActionSyncSSHKeys        ActionType = "sync_ssh_keys"
	ActionCleanupSSHKeys     ActionType = "cleanup_ssh_keys"
	ActionSyncObfuscators    ActionType = "sync_obfuscators"
	ActionSyncApp            ActionType = "sync_app"
	ActionDeleteApp          ActionType = "delete_app"
)

// SyncAction represents a planned action on a target node
type SyncAction struct {
	NodeName    string     `json:"node_name"`
	Host        string     `json:"host"`
	Type        ActionType `json:"type"`
	Interface   string     `json:"interface"`
	TargetFile  string     `json:"target_file"`
	FileContent string     `json:"file_content,omitempty"`
	Diff        string     `json:"diff,omitempty"`
	Command     string     `json:"command,omitempty"`
	Description string     `json:"description"`
	NeedsApply  bool       `json:"needs_apply"`
	Status      string     `json:"status,omitempty"`      // "pending" | "synced"
	DiffStatus  string     `json:"diff_status,omitempty"` // "create" | "update" | "delete" | "synced"
}

// SyncResult represents the execution result of sync actions
type SyncResult struct {
	NodeName string  `json:"node_name"`
	Action   string  `json:"action"`
	Success  bool    `json:"success"`
	Error    string  `json:"error,omitempty"`
	Output   string  `json:"output,omitempty"`
	Duration float64 `json:"duration_ms"`
}
