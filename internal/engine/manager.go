package engine

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"easy42/internal/agent"
	agentpb "easy42/internal/agent/proto"
	"easy42/internal/apps"
	"easy42/internal/compiler"
	"easy42/internal/config"
	"easy42/internal/crypto"
	"easy42/internal/dns"
	"easy42/internal/roa"
	"easy42/internal/ssh"
	"easy42/internal/telegram"

	"github.com/pkg/sftp"
)

var (
	ErrNodeNotFound     = errors.New("node not found")
	ErrNodeAlreadyExist = errors.New("node with this name or IP already exists")
	ErrLinkAlreadyExist = errors.New("link between these nodes already exists")
	ErrLinkNotFound     = errors.New("link not found")
)

// Manager orchestrates all operations across config, crypto, ssh, and sync
type Manager struct {
	mu                   sync.RWMutex
	store                *config.Store
	stateStore           *config.StateStore
	vault                *crypto.KeyVault
	vaultStateMu         sync.RWMutex
	onVaultStateChange   func(bool)
	pool                 *ssh.ClientPool
	roaManager           *roa.Manager
	agentHub             *agent.Hub
	serverURL            string
	statuses             map[string]*config.NodeStatus
	lastSync             time.Time
	lastResults          []config.SyncResult
	stopCh               chan struct{}
	serverTasksMu        sync.Mutex
	runningTasks         map[string]bool
	prometheusExporter   *PrometheusExporter
	telegramBot          *telegram.BotService
	onEventCreated       func(evt *config.Event)
	pingTableMu          sync.RWMutex
	currentPingTable     *config.PingTableTask
	pingTableCancel      context.CancelFunc
	pingTableSubscribers map[chan *config.PingTableTask]struct{}
	appStatusesMu        sync.RWMutex
	appStatuses          map[string]map[string]AppStatusRecord
	artifactMgr          *apps.ArtifactManager
	artifactTokens       *apps.ArtifactTokenManager
}

// NewManager creates a new Manager instance
func NewManager(store *config.Store) *Manager {
	stateStore := config.NewStateStore(store.DataDir())
	if _, err := stateStore.Load(); err != nil {
		log.Printf("[Manager] Warning: failed to load state from db: %v", err)
	}
	roaManager := roa.NewManager(filepath.Join(store.DataDir(), "cache", "roa"))
	m := &Manager{
		store:                store,
		stateStore:           stateStore,
		vault:                crypto.NewKeyVault(),
		pool:                 ssh.NewClientPool(),
		roaManager:           roaManager,
		agentHub:             agent.NewHub(),
		statuses:             make(map[string]*config.NodeStatus),
		lastResults:          make([]config.SyncResult, 0),
		stopCh:               make(chan struct{}),
		runningTasks:         make(map[string]bool),
		pingTableSubscribers: make(map[chan *config.PingTableTask]struct{}),
		appStatuses:          make(map[string]map[string]AppStatusRecord),
		artifactMgr:          apps.NewArtifactManager(filepath.Join(store.DataDir(), "cache", "artifacts")),
	}
	m.artifactTokens = apps.NewArtifactTokenManager(func() (string, string) {
		if m.store == nil {
			return "", ""
		}
		cfg := m.store.Get()
		if cfg == nil {
			cfg, _ = m.store.Load()
		}
		if cfg != nil {
			return cfg.SessionSecret, cfg.PasswordHash
		}
		return "", ""
	})

	// Persist the agent hub caches (app hashes/files/enabled state, probed
	// WireGuard configs, telemetry, registration metadata) in the shared state
	// database (data.db, see migration 0006_agent_cache.sql) so a server restart
	// does not lose them and make already deployed apps look pending.
	if db, err := stateStore.DB(); err != nil {
		log.Printf("[Manager] Warning: failed to open state database for agent cache: %v", err)
	} else if err := m.agentHub.SetCacheStore(agent.NewCacheStore(db)); err != nil {
		log.Printf("[Manager] Warning: failed to load agent cache: %v", err)
	}
	m.prometheusExporter = NewPrometheusExporter(m)
	m.telegramBot = telegram.NewBotService(m)
	m.telegramBot.SetOnSecretTokenGenerated(func(token string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if cfg := m.store.Get(); cfg != nil {
			cfg.Integrations.TelegramSecretToken = token
			_ = m.store.Save(cfg)
		}
	})
	m.telegramBot.SetOnEvent(func(evt *config.Event) {
		_, _ = m.RecordEvent(evt)
	})
	intSettings := m.GetIntegrationsSettings()
	_ = m.telegramBot.Start(intSettings)
	m.setupAgentMetricsListeners()
	m.setupAgentCronTasksListeners()
	m.setupAgentHostsListeners()
	m.setupAgentSSHKeysListeners()
	m.setupAgentObfuscatorListeners()
	m.loadAppStatuses()
	m.setupAgentAppsListeners()
	m.startRetentionWorker()
	return m
}

// Close stops background routines and releases resources
func (m *Manager) Close() {
	if m.stopCh != nil {
		select {
		case <-m.stopCh:
		default:
			close(m.stopCh)
		}
	}
	if m.telegramBot != nil {
		m.telegramBot.Stop()
	}
	if m.stateStore != nil {
		_ = m.stateStore.Close()
	}
}

// AgentHub returns the agent hub
func (m *Manager) AgentHub() *agent.Hub {
	return m.agentHub
}

// TelegramBot returns the Telegram bot service
func (m *Manager) TelegramBot() *telegram.BotService {
	return m.telegramBot
}

// SetServerURL sets the base server URL for agent configuration
func (m *Manager) SetServerURL(u string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.serverURL = u
}

// GetServerURL returns the base server URL
func (m *Manager) GetServerURL() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.serverURL
}

// ROAManager returns the underlying ROA cache manager
func (m *Manager) ROAManager() *roa.Manager {
	return m.roaManager
}

// Store returns the underlying store
func (m *Manager) Store() *config.Store {
	return m.store
}

// GetArtifactManager returns the artifact manager
func (m *Manager) GetArtifactManager() *apps.ArtifactManager {
	return m.artifactMgr
}

// GetArtifactTokenManager returns the artifact download token manager
func (m *Manager) GetArtifactTokenManager() *apps.ArtifactTokenManager {
	return m.artifactTokens
}

// StateStore returns the underlying state store
func (m *Manager) StateStore() *config.StateStore {
	return m.stateStore
}

// GetNetworkState returns the current recorded state
func (m *Manager) GetNetworkState() *config.NetworkState {
	return m.stateStore.Get()
}

// Vault returns the KeyVault
func (m *Manager) Vault() *crypto.KeyVault {
	return m.vault
}

// SetVaultStateCallback registers a function that is invoked whenever the vault's
// lock state changes. The callback runs synchronously and must not block.
func (m *Manager) SetVaultStateCallback(cb func(unlocked bool)) {
	m.vaultStateMu.Lock()
	m.onVaultStateChange = cb
	m.vaultStateMu.Unlock()
}

func (m *Manager) notifyVaultStateChanged(unlocked bool) {
	m.vaultStateMu.RLock()
	cb := m.onVaultStateChange
	m.vaultStateMu.RUnlock()
	if cb != nil {
		cb(unlocked)
	}
}

func (m *Manager) unlockVaultAndNotify(dek []byte) error {
	if err := m.vault.Unlock(dek); err != nil {
		return err
	}
	log.Printf("[Vault] Key vault unlocked (DEK loaded into memory)")
	m.notifyVaultStateChanged(true)
	return nil
}

func (m *Manager) lockVaultAndNotify(reason string) {
	wasUnlocked := m.vault.IsUnlocked()
	m.vault.Lock()
	if wasUnlocked {
		log.Printf("[Vault] Key vault locked (DEK cleared from memory): %s", reason)
	}
	m.notifyVaultStateChanged(false)
}

// Unlock unlocks the master key vault using the user password
func (m *Manager) Unlock(password string) error {
	cfg := m.store.Get()
	if cfg == nil {
		var err error
		cfg, err = m.store.Load()
		if err != nil {
			return err
		}
	}

	valid, err := crypto.VerifyPassword(password, cfg.PasswordHash)
	if err != nil || !valid {
		return errors.New("invalid password")
	}

	dek, err := crypto.DecryptDEK(password, cfg.EncryptedDEK)
	if err != nil {
		return fmt.Errorf("failed to decrypt DEK: %w", err)
	}
	defer crypto.Memzero(dek)

	return m.unlockVaultAndNotify(dek)
}

// Lock locks the vault
func (m *Manager) Lock() {
	m.lockVaultAndNotify("explicit lock request")
}

// ChangePassword verifies oldPassword, re-encrypts the DEK with newPassword, updates config.json, and unlocks the vault
func (m *Manager) ChangePassword(oldPassword, newPassword string) error {
	newPassword = strings.TrimSpace(newPassword)
	if len(newPassword) < 6 {
		return errors.New("new password must be at least 6 characters")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		var err error
		cfg, err = m.store.Load()
		if err != nil {
			return err
		}
	}

	valid, err := crypto.VerifyPassword(oldPassword, cfg.PasswordHash)
	if err != nil || !valid {
		return errors.New("current password is incorrect")
	}

	dek, err := crypto.DecryptDEK(oldPassword, cfg.EncryptedDEK)
	if err != nil {
		return fmt.Errorf("failed to decrypt DEK: %w", err)
	}
	defer crypto.Memzero(dek)

	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("failed to hash new password: %w", err)
	}

	newEncryptedDEK, err := crypto.EncryptDEK(newPassword, dek)
	if err != nil {
		return fmt.Errorf("failed to re-encrypt DEK: %w", err)
	}

	cfgCopy := *cfg
	cfgCopy.PasswordHash = newHash
	cfgCopy.EncryptedDEK = newEncryptedDEK

	if err := m.store.Save(&cfgCopy); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	// Update vault with DEK
	_ = m.unlockVaultAndNotify(dek)

	return nil
}

// ResetSessionSecret regenerates session_secret in config.json and locks the vault, terminating all sessions
func (m *Manager) ResetSessionSecret() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		var err error
		cfg, err = m.store.Load()
		if err != nil {
			return err
		}
	}

	newSecret, err := crypto.GenerateSessionSecret()
	if err != nil {
		return fmt.Errorf("failed to generate session secret: %w", err)
	}

	cfgCopy := *cfg
	cfgCopy.SessionSecret = newSecret

	if err := m.store.Save(&cfgCopy); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	m.lockVaultAndNotify("session secret reset (logout all)")
	return nil
}

// IsUnlocked checks if the vault is unlocked
func (m *Manager) IsUnlocked() bool {
	return m.vault.IsUnlocked()
}

// GetNodes returns all configured nodes
func (m *Manager) GetNodes() []config.Node {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return nil
	}
	res := make([]config.Node, len(cfg.Nodes))
	copy(res, cfg.Nodes)
	slices.SortFunc(res, func(a, b config.Node) int {
		return strings.Compare(a.Name, b.Name)
	})
	return res
}

// FindNode finds a node by name
func (m *Manager) FindNode(name string) *config.Node {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return nil
	}
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == name {
			cp := cfg.Nodes[i]
			return &cp
		}
	}
	return nil
}

// AddNode adds a new node to the topology
func (m *Manager) AddNode(node config.Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := config.ValidateNode(&node); err != nil {
		return err
	}

	node.IP = strings.TrimSpace(node.IP)
	node.IP6 = strings.TrimSpace(node.IP6)
	if idx := strings.Index(node.IP6, "/"); idx != -1 {
		node.IP6 = strings.TrimSpace(node.IP6[:idx])
	}

	cfg := m.store.Get()
	if node.IsClient {
		node.Host = ""
		node.IsExternal = false
		if node.ClientAllowedIPs == nil {
			node.ClientAllowedIPs = config.DefaultClientAllowedIPs()
		}
	}

	var clientParentNode *config.Node
	newIface := compiler.GetInterfaceName(node.Name, node.IsExternal)
	for i := range cfg.Nodes {
		existing := &cfg.Nodes[i]
		if strings.EqualFold(existing.Name, node.Name) {
			return fmt.Errorf("node with name %s already exists", node.Name)
		}
		if strings.EqualFold(compiler.GetInterfaceName(existing.Name, existing.IsExternal), newIface) {
			return fmt.Errorf("interface name %s conflicts with existing node %s", newIface, existing.Name)
		}
		participatesNew := !node.IsUnmanaged() || (node.IsClient && node.ClientAdvertiseMainIP)
		participatesExisting := !existing.IsUnmanaged() || (existing.IsClient && existing.ClientAdvertiseMainIP)
		if participatesNew && participatesExisting {
			if node.IP != "" && config.CleanCIDR(existing.IP) == config.CleanCIDR(node.IP) {
				return fmt.Errorf("node with IP %s already exists (%s)", node.IP, existing.Name)
			}
			if node.IP6 != "" && existing.IP6 != "" && config.CleanCIDR(existing.IP6) == config.CleanCIDR(node.IP6) {
				return fmt.Errorf("node with IPv6 %s already exists (%s)", node.IP6, existing.Name)
			}
		}
		if node.IsClient && existing.Name == node.ClientParent {
			clientParentNode = existing
		}
	}

	if node.IsClient {
		if clientParentNode == nil {
			return fmt.Errorf("parent internal node %s not found for client node %s", node.ClientParent, node.Name)
		}
		if clientParentNode.IsUnmanaged() {
			return fmt.Errorf("client node %s must belong to an internal node, not %s", node.Name, clientParentNode.Name)
		}
	}

	if !node.IsUnmanaged() {
		// Ensure "none" entrypoint exists at the end
		var nones []config.Entrypoint
		var normals []config.Entrypoint
		for _, ep := range node.Entrypoints {
			if ep.IsNone() {
				nones = append(nones, ep)
			} else {
				normals = append(normals, ep)
			}
		}
		if len(nones) == 0 {
			nones = append(nones, config.Entrypoint{
				IP:   "",
				Tags: []string{"nat"},
			})
		}
		node.Entrypoints = append(normals, nones...)
	}

	if node.Table <= 0 {
		node.Table = 254
	}

	node.ModifiedAt = time.Now().UTC()

	var autoLink *config.Link
	if node.IsClient {
		parentPolicy := config.PolicyAccess
		if node.ClientAdvertiseMainIP {
			parentPolicy = config.PolicyDefault
		}
		link, err := m.buildLink(cfg, clientParentNode, &node, 0, 0, nil, 0, 0, &config.Link{
			AssignIPv4: true,
			DisableBFD: true,
			From: config.LinkEnd{
				Name:   clientParentNode.Name,
				Policy: parentPolicy,
			},
			To: config.LinkEnd{
				Name: node.Name,
			},
		})
		if err != nil {
			return fmt.Errorf("failed to create link for client node %s: %w", node.Name, err)
		}
		link.ModifiedAt = node.ModifiedAt
		autoLink = link
	}

	cfg.Nodes = append(cfg.Nodes, node)
	if autoLink != nil {
		cfg.Links = append(cfg.Links, *autoLink)
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if node.HasRoutableMainIP() {
		m.triggerDNSUpdateForNode(cfg.DNS, node, "")
		go m.SyncHostsToAgents()
	}
	return nil
}

// UpdateNode updates an existing node
func (m *Manager) UpdateNode(name string, updated config.Node, expectedUpdatedAt ...*time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, _ = m.store.CheckFileModified()
	cfg := m.store.Get()
	idx := -1
	for i, n := range cfg.Nodes {
		if n.Name == name {
			idx = i
			break
		}
	}
	if idx == -1 {
		return ErrNodeNotFound
	}

	oldNode := cfg.Nodes[idx]
	if err := checkCASTimestamp(oldNode.ModifiedAt, expectedUpdatedAt...); err != nil {
		return err
	}
	if oldNode.IsClient {
		updated.IsClient = true
		updated.IsExternal = false
		updated.Host = ""
		if strings.TrimSpace(updated.ClientParent) == "" {
			updated.ClientParent = oldNode.ClientParent
		} else if updated.ClientParent != oldNode.ClientParent {
			return fmt.Errorf("cannot change client_parent of existing client node %s", name)
		}
		if updated.ClientAllowedIPs == nil {
			updated.ClientAllowedIPs = oldNode.ClientAllowedIPs
		}
	}
	if updated.Host == "" && !updated.IsUnmanaged() {
		updated.Host = oldNode.Host
	}
	if updated.IP == "" && !updated.IsUnmanaged() {
		updated.IP = oldNode.IP
	}

	if err := config.ValidateNode(&updated); err != nil {
		return err
	}

	// Check name uniqueness and interface uniqueness if changed
	if updated.Name != name {
		newIface := compiler.GetInterfaceName(updated.Name, updated.IsExternal)
		for _, n := range cfg.Nodes {
			if strings.EqualFold(n.Name, updated.Name) {
				return ErrNodeAlreadyExist
			}
			if n.Name != name && strings.EqualFold(compiler.GetInterfaceName(n.Name, n.IsExternal), newIface) {
				return fmt.Errorf("interface name %s conflicts with existing node %s", newIface, n.Name)
			}
		}
	}

	updated.IP = strings.TrimSpace(updated.IP)
	updated.IP6 = strings.TrimSpace(updated.IP6)
	if idx := strings.Index(updated.IP6, "/"); idx != -1 {
		updated.IP6 = strings.TrimSpace(updated.IP6[:idx])
	}
	if !updated.IsUnmanaged() || (updated.IsClient && updated.ClientAdvertiseMainIP) {
		for _, existing := range cfg.Nodes {
			if existing.Name == name {
				continue
			}
			if existing.IsUnmanaged() && !(existing.IsClient && existing.ClientAdvertiseMainIP) {
				continue
			}
			if updated.IP != "" && existing.IP != "" && config.CleanCIDR(existing.IP) == config.CleanCIDR(updated.IP) {
				return fmt.Errorf("node with IP %s already exists (%s)", updated.IP, existing.Name)
			}
			if updated.IP6 != "" && existing.IP6 != "" && config.CleanCIDR(existing.IP6) == config.CleanCIDR(updated.IP6) {
				return fmt.Errorf("node with IPv6 %s already exists (%s)", updated.IP6, existing.Name)
			}
		}
	}

	if !updated.IsUnmanaged() {
		// Ensure "none" endpoint exists at the end
		var nones []config.Entrypoint
		var normals []config.Entrypoint
		for _, ep := range updated.Entrypoints {
			if ep.IsNone() {
				nones = append(nones, ep)
			} else {
				normals = append(normals, ep)
			}
		}
		if len(nones) == 0 {
			nones = append(nones, config.Entrypoint{
				IP:   "",
				Tags: []string{"nat"},
			})
		}
		updated.Entrypoints = append(normals, nones...)
	}

	if updated.Table <= 0 {
		updated.Table = 254
	}

	now := time.Now().UTC()
	updated.ModifiedAt = now

	nameChanged := updated.Name != name
	ipChanged := updated.IP != oldNode.IP || updated.IP6 != oldNode.IP6
	if updated.Name != name {
		m.applyNodeRenameLocked(cfg, name, updated.Name, updated.IsExternal, now)
	}

	if updated.IP != oldNode.IP {
		if _, err := compiler.DeriveIPv6LinkLocal(updated.IP); err == nil {
			for i := range cfg.Links {
				if cfg.Links[i].IsManual() || cfg.Links[i].IsVirtual() {
					continue
				}
				isFrom := cfg.Links[i].From.Name == updated.Name
				isTo := cfg.Links[i].To.Name == updated.Name
				if !isFrom && !isTo {
					continue
				}
				otherName := cfg.Links[i].To.Name
				if isTo {
					otherName = cfg.Links[i].From.Name
				}
				var otherNode *config.Node
				for j := range cfg.Nodes {
					if cfg.Nodes[j].Name == otherName {
						otherNode = &cfg.Nodes[j]
						break
					}
				}
				if (otherNode != nil && otherNode.IsClient) || updated.IsClient {
					continue
				}
				s := compiler.ExtractInterfaceSuffix(cfg.Links[i].From.Interface, cfg.Links[i].To.Name, isFrom && otherNode != nil && otherNode.IsExternal || isTo && updated.IsExternal)
				if s == "" {
					s = compiler.ExtractInterfaceSuffix(cfg.Links[i].To.Interface, cfg.Links[i].From.Name, isTo && otherNode != nil && otherNode.IsExternal || isFrom && updated.IsExternal)
				}
				linkIdx := compiler.LinkIndexFromSuffix(s)
				if newAddr, err := compiler.DeriveIPv6LinkLocal(updated.IP, linkIdx); err == nil {
					if isFrom {
						cfg.Links[i].From.Address = newAddr
					}
					if isTo {
						cfg.Links[i].To.Address = newAddr
					}
					cfg.Links[i].ModifiedAt = now
				}
			}
		}
		for i := range cfg.Links {
			if cfg.Links[i].AssignIPv4 {
				isFrom := cfg.Links[i].From.Name == updated.Name
				isTo := cfg.Links[i].To.Name == updated.Name
				if isFrom || isTo {
					otherName := cfg.Links[i].To.Name
					if isTo {
						otherName = cfg.Links[i].From.Name
					}
					var otherNode *config.Node
					for _, n := range cfg.Nodes {
						if n.Name == otherName {
							otherNode = &n
							break
						}
					}
					fromMainIP := updated.IP
					if fromMainIP == "" {
						fromMainIP = updated.ExternalIP
					}
					toMainIP := ""
					if otherNode != nil {
						toMainIP = otherNode.IP
						if toMainIP == "" {
							toMainIP = otherNode.ExternalIP
						}
					}
					if isTo {
						fromMainIP, toMainIP = toMainIP, fromMainIP
					}

					s := compiler.ExtractInterfaceSuffix(cfg.Links[i].From.Interface, cfg.Links[i].To.Name, otherNode != nil && otherNode.IsExternal)
					if s == "" && otherNode != nil {
						s = compiler.ExtractInterfaceSuffix(cfg.Links[i].To.Interface, cfg.Links[i].From.Name, updated.IsExternal)
					}
					idx := compiler.LinkIndexFromSuffix(s)

					if fromMainIP != "" && toMainIP != "" {
						if a1, a2, err := compiler.DeriveIPv4LinkLocal(fromMainIP, toMainIP, idx); err == nil {
							cfg.Links[i].From.Address4 = a1
							cfg.Links[i].To.Address4 = a2
							cfg.Links[i].ModifiedAt = now
						}
					}
				}
			}
		}
	}

	if oldNode.IsClient {
		var parentNode *config.Node
		for i := range cfg.Nodes {
			if cfg.Nodes[i].Name == updated.ClientParent {
				parentNode = &cfg.Nodes[i]
				break
			}
		}
		for i := range cfg.Links {
			l := &cfg.Links[i]
			var clientEnd, parentEnd *config.LinkEnd
			if l.From.Name == updated.Name && l.To.Name == updated.ClientParent {
				clientEnd = &l.From
				parentEnd = &l.To
			} else if l.To.Name == updated.Name && l.From.Name == updated.ClientParent {
				clientEnd = &l.To
				parentEnd = &l.From
			} else {
				continue
			}

			// Toggle internal node link policy between "access" and "default" (preserve custom policies)
			if !oldNode.ClientAdvertiseMainIP && updated.ClientAdvertiseMainIP {
				if parentEnd.Policy == "" || parentEnd.Policy == config.PolicyAccess {
					parentEnd.Policy = config.PolicyDefault
				}
			} else if oldNode.ClientAdvertiseMainIP && !updated.ClientAdvertiseMainIP {
				if parentEnd.Policy == "" || parentEnd.Policy == config.PolicyDefault {
					parentEnd.Policy = config.PolicyAccess
				}
			}

			// Sync client node end IPv4 tunnel address
			if updated.ClientAdvertiseMainIP && config.CleanCIDR(updated.IP) != "" {
				clientEnd.Address4 = config.CleanCIDR(updated.IP) + "/32"
			} else {
				parentMainIP := ""
				if parentNode != nil {
					parentMainIP = parentNode.IP
					if parentMainIP == "" {
						parentMainIP = parentNode.ExternalIP
					}
				}
				clientMainIP := config.CleanCIDR(updated.IP)
				if clientMainIP == "" {
					clientMainIP = updated.Name
				}
				if parentMainIP != "" && clientMainIP != "" {
					if _, aClient, err := compiler.DeriveIPv4LinkLocal(parentMainIP, clientMainIP, 0); err == nil {
						clientEnd.Address4 = aClient
					}
				}
			}

			// Sync client node end IPv6 tunnel address
			if updated.ClientAdvertiseMainIP && config.CleanCIDR(updated.IP6) != "" {
				clientEnd.Address = config.CleanCIDR(updated.IP6) + "/128"
			} else if !strings.HasSuffix(clientEnd.Address, "/127") {
				if ula1, ula2, err := compiler.GenerateRandomClientIPv6ULA127(); err == nil {
					parentEnd.Address = ula1
					clientEnd.Address = ula2
				}
			}

			l.ModifiedAt = now
			break
		}
	}

	// Preserve coordinates if not specified in updated node
	if updated.X == nil && oldNode.X != nil {
		updated.X = oldNode.X
	}
	if updated.Y == nil && oldNode.Y != nil {
		updated.Y = oldNode.Y
	}

	// Preserve agent fields if not explicitly specified in updated node
	if updated.AgentToken == "" && oldNode.AgentToken != "" {
		updated.AgentToken = oldNode.AgentToken
	}
	if updated.Mode == "" && oldNode.Mode != "" {
		updated.Mode = oldNode.Mode
	}
	if updated.AgentVersion == "" && oldNode.AgentVersion != "" {
		updated.AgentVersion = oldNode.AgentVersion
	}
	if updated.AgentLastSeen.IsZero() && !oldNode.AgentLastSeen.IsZero() {
		updated.AgentLastSeen = oldNode.AgentLastSeen
	}

	cfg.Nodes[idx] = updated

	// Re-resolve endpoints for connected links
	for i := range cfg.Links {
		if cfg.Links[i].From.Name == updated.Name || cfg.Links[i].To.Name == updated.Name {
			var fromN, toN *config.Node
			if cfg.Links[i].From.Name == updated.Name {
				fromN = &cfg.Nodes[idx]
				for j := range cfg.Nodes {
					if cfg.Nodes[j].Name == cfg.Links[i].To.Name {
						toN = &cfg.Nodes[j]
						break
					}
				}
			} else {
				toN = &cfg.Nodes[idx]
				for j := range cfg.Nodes {
					if cfg.Nodes[j].Name == cfg.Links[i].From.Name {
						fromN = &cfg.Nodes[j]
						break
					}
				}
			}
			if fromN != nil && toN != nil {
				fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromN, toN, cfg.Links[i].To.Tag, nil, cfg.Links[i].To.ListenPort)
				toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toN, fromN, cfg.Links[i].From.Tag, nil, cfg.Links[i].From.ListenPort)
				cfg.Links[i].From.Endpoint = fromEP
				cfg.Links[i].To.Endpoint = toEP
				if fromEP != "" && !fromN.IsExternal {
					cfg.Links[i].From.PersistentKeepalive = 25
				} else {
					cfg.Links[i].From.PersistentKeepalive = 0
				}
				if toEP != "" && !toN.IsExternal {
					cfg.Links[i].To.PersistentKeepalive = 25
				} else {
					cfg.Links[i].To.PersistentKeepalive = 0
				}
				cfg.Links[i].ModifiedAt = now
			}
		}
	}

	if err := m.store.Save(cfg); err != nil {
		return err
	}

	if nameChanged {
		m.triggerDNSUpdateForNode(cfg.DNS, updated, name)
	} else if ipChanged {
		m.triggerDNSUpdateForNode(cfg.DNS, updated, "")
	}

	go m.SyncHostsToAgents()

	return nil
}

// applyNodeRenameLocked updates all references to a node name across config, links, interface names, and state.
// Caller must hold m.mu Lock.
func (m *Manager) applyNodeRenameLocked(cfg *config.Config, oldName, newName string, isExternal bool, now time.Time) {
	for i := range cfg.Nodes {
		if cfg.Nodes[i].IsClient && cfg.Nodes[i].ClientParent == oldName {
			cfg.Nodes[i].ClientParent = newName
			cfg.Nodes[i].ModifiedAt = now
		}
	}
	oldIfaceInternal := compiler.GetInterfaceName(oldName, false)
	oldIfaceExternal := compiler.GetInterfaceName(oldName, true)
	newIface := compiler.GetInterfaceName(newName, isExternal)
	newIfaceInternal := compiler.GetInterfaceName(newName, false)
	newIfaceExternal := compiler.GetInterfaceName(newName, true)

	replaceIface := func(iface string) string {
		if iface == oldIfaceInternal || iface == "wg42"+oldName {
			return newIfaceInternal
		}
		if iface == oldIfaceExternal || iface == "wg42-"+oldName {
			return newIfaceExternal
		}
		if strings.HasPrefix(iface, "wg42-") && strings.TrimPrefix(iface, "wg42-") == oldName {
			return newIfaceExternal
		}
		if strings.HasPrefix(iface, "wg42") && strings.TrimPrefix(iface, "wg42") == oldName {
			return newIfaceInternal
		}
		if strings.Contains(iface, oldName) {
			return strings.ReplaceAll(iface, oldName, newName)
		}
		return iface
	}

	// Update node name and interface in Nodes list
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == oldName {
			cfg.Nodes[i].Name = newName
			cfg.Nodes[i].ModifiedAt = now
		}
		if cfg.Nodes[i].Interface != "" {
			replaced := replaceIface(cfg.Nodes[i].Interface)
			if replaced != cfg.Nodes[i].Interface {
				cfg.Nodes[i].Interface = replaced
				cfg.Nodes[i].ModifiedAt = now
			}
		}
		for tIdx := range cfg.Nodes[i].Tags {
			if cfg.Nodes[i].Tags[tIdx] == oldName {
				cfg.Nodes[i].Tags[tIdx] = newName
				cfg.Nodes[i].ModifiedAt = now
			}
		}
	}

	// Update all links: From.Name, To.Name, From.Interface, To.Interface, and Tags
	for i := range cfg.Links {
		// Update endpoint names
		if cfg.Links[i].From.Name == oldName {
			cfg.Links[i].From.Name = newName
			cfg.Links[i].ModifiedAt = now
		}
		if cfg.Links[i].To.Name == oldName {
			cfg.Links[i].To.Name = newName
			cfg.Links[i].ModifiedAt = now
		}

		// Update From.Interface: if To is the renamed node, use new peer interface name
		if cfg.Links[i].To.Name == newName {
			s := compiler.ExtractInterfaceSuffix(cfg.Links[i].From.Interface, oldName, isExternal)
			cfg.Links[i].From.Interface = compiler.GetInterfaceNameWithSuffix(newName, s, isExternal)
			cfg.Links[i].ModifiedAt = now
		} else {
			newFromIface := replaceIface(cfg.Links[i].From.Interface)
			if newFromIface != cfg.Links[i].From.Interface {
				cfg.Links[i].From.Interface = newFromIface
				cfg.Links[i].ModifiedAt = now
			}
		}

		// Update To.Interface: if From is the renamed node, use new peer interface name
		if cfg.Links[i].From.Name == newName {
			s := compiler.ExtractInterfaceSuffix(cfg.Links[i].To.Interface, oldName, isExternal)
			cfg.Links[i].To.Interface = compiler.GetInterfaceNameWithSuffix(newName, s, isExternal)
			cfg.Links[i].ModifiedAt = now
		} else {
			newToIface := replaceIface(cfg.Links[i].To.Interface)
			if newToIface != cfg.Links[i].To.Interface {
				cfg.Links[i].To.Interface = newToIface
				cfg.Links[i].ModifiedAt = now
			}
		}

		// Update link tags if matching oldName
		for tIdx := range cfg.Links[i].Tags {
			if cfg.Links[i].Tags[tIdx] == oldName {
				cfg.Links[i].Tags[tIdx] = newName
				cfg.Links[i].ModifiedAt = now
			}
		}
	}

	// Update SSH key rule selectors if matching oldName
	renameSSHKeyRuleRefsLocked(cfg, oldName, newName)

	// Update block nodes if matching oldName
	for bIdx := range cfg.Blocks {
		for nIdx := range cfg.Blocks[bIdx].Nodes {
			if cfg.Blocks[bIdx].Nodes[nIdx] == oldName {
				cfg.Blocks[bIdx].Nodes[nIdx] = newName
			}
		}
	}

	// Update runtime statuses map
	if st, ok := m.statuses[oldName]; ok {
		st.Name = newName
		m.statuses[newName] = st
		delete(m.statuses, oldName)
	}

	// Update state store if present
	if m.stateStore != nil {
		oldIfaces := []string{
			oldIfaceInternal,
			oldIfaceExternal,
			"wg42" + oldName,
			"wg42-" + oldName,
		}
		_ = m.stateStore.RenameNode(oldName, newName, oldIfaces, newIface)
	}
}

// RenameNode renames an existing node across configuration, links, interfaces, and state
func (m *Manager) RenameNode(oldName, newName string, expectedUpdatedAt ...*time.Time) (*config.Node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)

	if oldName == "" {
		return nil, errors.New("current node name cannot be empty")
	}
	if newName == "" {
		return nil, errors.New("new node name cannot be empty")
	}

	_, _ = m.store.CheckFileModified()
	cfg := m.store.Get()
	if cfg == nil {
		return nil, ErrNodeNotFound
	}

	idx := -1
	for i, n := range cfg.Nodes {
		if n.Name == oldName {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, ErrNodeNotFound
	}

	targetNode := cfg.Nodes[idx]
	if err := checkCASTimestamp(targetNode.ModifiedAt, expectedUpdatedAt...); err != nil {
		return nil, err
	}

	if newName == oldName {
		cp := targetNode
		return &cp, nil
	}

	if newName == "" {
		if targetNode.IsExternal {
			return nil, errors.New("external peer name cannot be empty")
		}
		return nil, errors.New("node name cannot be empty")
	}

	// Validate allowed characters (letters, digits, hyphen, underscore)
	for _, ch := range newName {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
			return nil, errors.New("node name may only contain alphanumeric characters, hyphens, and underscores")
		}
	}

	// Check if new name already exists or generated interface conflicts
	newIface := compiler.GetInterfaceName(newName, targetNode.IsExternal)
	for _, n := range cfg.Nodes {
		if strings.EqualFold(n.Name, newName) {
			return nil, fmt.Errorf("node with name %s already exists", newName)
		}
		if n.Name != oldName && strings.EqualFold(compiler.GetInterfaceName(n.Name, n.IsExternal), newIface) {
			return nil, fmt.Errorf("interface name %s conflicts with existing node %s", newIface, n.Name)
		}
	}

	now := time.Now().UTC()
	m.applyNodeRenameLocked(cfg, oldName, newName, targetNode.IsExternal, now)

	// Re-resolve endpoints for connected links
	for i := range cfg.Links {
		if cfg.Links[i].From.Name == newName || cfg.Links[i].To.Name == newName {
			var fromN, toN *config.Node
			for j := range cfg.Nodes {
				if cfg.Nodes[j].Name == cfg.Links[i].From.Name {
					fromN = &cfg.Nodes[j]
				}
				if cfg.Nodes[j].Name == cfg.Links[i].To.Name {
					toN = &cfg.Nodes[j]
				}
			}
			if fromN != nil && toN != nil {
				fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromN, toN, cfg.Links[i].To.Tag, nil, cfg.Links[i].To.ListenPort)
				toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toN, fromN, cfg.Links[i].From.Tag, nil, cfg.Links[i].From.ListenPort)
				cfg.Links[i].From.Endpoint = fromEP
				cfg.Links[i].To.Endpoint = toEP
				if fromEP != "" && !fromN.IsExternal {
					cfg.Links[i].From.PersistentKeepalive = 25
				} else {
					cfg.Links[i].From.PersistentKeepalive = 0
				}
				if toEP != "" && !toN.IsExternal {
					cfg.Links[i].To.PersistentKeepalive = 25
				} else {
					cfg.Links[i].To.PersistentKeepalive = 0
				}
				cfg.Links[i].ModifiedAt = now
			}
		}
	}

	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}

	for _, n := range cfg.Nodes {
		if n.Name == newName {
			cp := n
			m.triggerDNSUpdateForNode(cfg.DNS, cp, oldName)
			go m.SyncHostsToAgents()
			return &cp, nil
		}
	}
	retNode := cfg.Nodes[idx]
	m.triggerDNSUpdateForNode(cfg.DNS, retNode, oldName)
	go m.SyncHostsToAgents()
	return &retNode, nil
}

// UpdateNodePosition updates the graph coordinates (x, y) of a node
func (m *Manager) UpdateNodePosition(name string, x float64, y float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return ErrNodeNotFound
	}
	idx := -1
	for i, n := range cfg.Nodes {
		if n.Name == name {
			idx = i
			break
		}
	}
	if idx == -1 {
		return ErrNodeNotFound
	}

	cfg.Nodes[idx].X = &x
	cfg.Nodes[idx].Y = &y
	cfg.Nodes[idx].ModifiedAt = time.Now().UTC()

	return m.store.Save(cfg)
}

// DeleteNode removes a node and all its connected links
func (m *Manager) DeleteNode(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	deletedNames := map[string]bool{name: true}
	for _, n := range cfg.Nodes {
		if n.IsClient && n.ClientParent == name {
			deletedNames[n.Name] = true
		}
	}

	var deletedHost string
	newNodes := make([]config.Node, 0)
	for _, n := range cfg.Nodes {
		if !deletedNames[n.Name] {
			newNodes = append(newNodes, n)
		} else if n.Name == name {
			deletedHost = n.Host
		}
	}
	cfg.Nodes = newNodes

	// Remove links connected to deleted node(s)
	newLinks := make([]config.Link, 0)
	for _, l := range cfg.Links {
		if !deletedNames[l.From.Name] && !deletedNames[l.To.Name] {
			newLinks = append(newLinks, l)
		}
	}
	cfg.Links = newLinks

	// Drop the deleted node(s) from SSH key rule selectors (and rules left without
	// any destination).
	for delName := range deletedNames {
		pruneSSHKeyRulesForNodeLocked(cfg, delName)
	}

	// Remove deleted node(s) from any blocks
	for bIdx := range cfg.Blocks {
		var updatedBlockNodes []string
		for _, nodeName := range cfg.Blocks[bIdx].Nodes {
			if !deletedNames[nodeName] {
				updatedBlockNodes = append(updatedBlockNodes, nodeName)
			}
		}
		cfg.Blocks[bIdx].Nodes = updatedBlockNodes
	}

	// Purge in-memory statuses, agent connections/caches, and sync results
	for delName := range deletedNames {
		delete(m.statuses, delName)
		_ = m.stateStore.RemoveNode(delName)
		if m.agentHub != nil {
			m.agentHub.RemoveNode(delName)
		}
	}

	newResults := make([]config.SyncResult, 0, len(m.lastResults))
	for _, res := range m.lastResults {
		if !deletedNames[res.NodeName] {
			newResults = append(newResults, res)
		}
	}
	m.lastResults = newResults

	// Close SSH connections if host is no longer used by any other node
	if deletedHost != "" {
		hostStillUsed := false
		for _, n := range newNodes {
			if n.Host == deletedHost {
				hostStillUsed = true
				break
			}
		}
		if !hostStillUsed && m.pool != nil {
			m.pool.CloseHost(deletedHost)
		}
	}

	_ = m.stateStore.RemoveNode(name)

	if err := m.store.Save(cfg); err != nil {
		return err
	}
	for delName := range deletedNames {
		m.triggerDNSDeleteForNode(cfg.DNS, delName)
	}
	go m.SyncHostsToAgents()
	go m.SyncSSHKeysToNodes()
	return nil
}

// GetLinks returns all links with resolved endpoints populated
func (m *Manager) GetLinks() []config.Link {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return nil
	}
	nodeMap := make(map[string]*config.Node, len(cfg.Nodes))
	for i := range cfg.Nodes {
		nodeMap[cfg.Nodes[i].Name] = &cfg.Nodes[i]
	}

	res := make([]config.Link, len(cfg.Links))
	for i := range cfg.Links {
		res[i] = cfg.Links[i]
		fromNode := nodeMap[res[i].From.Name]
		toNode := nodeMap[res[i].To.Name]
		res[i].From.ResolvedEndpoint = compiler.ResolveLinkEndpoint(fromNode, toNode, &res[i].From, &res[i].To)
		res[i].To.ResolvedEndpoint = compiler.ResolveLinkEndpoint(toNode, fromNode, &res[i].To, &res[i].From)
		if toNode != nil && toNode.IsExternal {
			res[i].To.Endpoint = res[i].To.ResolvedEndpoint
		}
		if fromNode != nil && fromNode.IsExternal {
			res[i].From.Endpoint = res[i].From.ResolvedEndpoint
		}
	}
	return res
}

// AddLink creates a new WireGuard link between two nodes with keypairs and parameters.
// buildLink creates and configures a Link between two nodes with keypairs, addresses, ports, endpoints, and MTU.
// Must be called with m.mu held and vault unlocked.
func (m *Manager) buildLink(cfg *config.Config, n1, n2 *config.Node, listenPort1, listenPort2 int, tags []string, customMTU1, customMTU2 int, linkParams ...*config.Link) (*config.Link, error) {
	// Lexicographical ordering: from.Name < to.Name
	fromNode, toNode := n1, n2
	fromPort, toPort := listenPort1, listenPort2
	fromCustomMTU, toCustomMTU := customMTU1, customMTU2
	if strings.Compare(fromNode.Name, toNode.Name) > 0 {
		fromNode, toNode = toNode, fromNode
		fromPort, toPort = toPort, fromPort
		fromCustomMTU, toCustomMTU = toCustomMTU, fromCustomMTU
	}

	if fromNode.IsUnmanaged() && toNode.IsUnmanaged() {
		return nil, errors.New("cannot link two unmanaged nodes")
	}

	var customFromEnd, customToEnd *config.LinkEnd
	linkType := config.LinkTypeWireGuard
	assignIPv4 := false
	disableBFD := false
	linkDisabled := false
	linkNote := ""
	if len(linkParams) > 0 && linkParams[0] != nil {
		lp := linkParams[0]
		assignIPv4 = lp.AssignIPv4
		disableBFD = lp.DisableBFD
		linkDisabled = lp.Disabled
		if lp.Note != "" {
			linkNote = lp.Note
		}
		if lp.Type != "" {
			linkType = lp.Type
		}
		if lp.From.Name == fromNode.Name {
			customFromEnd = &lp.From
			customToEnd = &lp.To
		} else if lp.To.Name == fromNode.Name {
			customFromEnd = &lp.To
			customToEnd = &lp.From
		}
	}
	if customFromEnd != nil && customFromEnd.Type != "" {
		linkType = customFromEnd.Type
	} else if customToEnd != nil && customToEnd.Type != "" {
		linkType = customToEnd.Type
	}
	isManual := (linkType == config.LinkTypeManual)
	isVirtual := (linkType == config.LinkTypeVirtual)

	var encPrivFrom, pubKeyFrom string
	var encPrivTo, pubKeyTo string
	var encPsk string

	if !isManual && !isVirtual {
		if fromNode.IsExternal {
			if customFromEnd != nil && customFromEnd.PublicKey != "" {
				pubKeyFrom = customFromEnd.PublicKey
			}
		} else {
			kpFrom, err := crypto.GenerateWgKeyPair()
			if err != nil {
				return nil, fmt.Errorf("failed to generate keypair for %s: %w", fromNode.Name, err)
			}
			encPriv, err := m.vault.EncryptField(kpFrom.PrivateKey)
			if err != nil {
				return nil, err
			}
			encPrivFrom = encPriv
			pubKeyFrom = kpFrom.PublicKey
		}

		if toNode.IsExternal {
			if customToEnd != nil && customToEnd.PublicKey != "" {
				pubKeyTo = customToEnd.PublicKey
			}
		} else {
			kpTo, err := crypto.GenerateWgKeyPair()
			if err != nil {
				return nil, fmt.Errorf("failed to generate keypair for %s: %w", toNode.Name, err)
			}
			encPriv, err := m.vault.EncryptField(kpTo.PrivateKey)
			if err != nil {
				return nil, err
			}
			encPrivTo = encPriv
			pubKeyTo = kpTo.PublicKey
		}

		var lp *config.Link
		if len(linkParams) > 0 && linkParams[0] != nil {
			lp = linkParams[0]
		}

		customPsk := ""
		if lp != nil && lp.Psk != "" {
			customPsk = strings.TrimSpace(lp.Psk)
		} else if customFromEnd != nil && customFromEnd.Psk != "" {
			customPsk = strings.TrimSpace(customFromEnd.Psk)
		} else if customToEnd != nil && customToEnd.Psk != "" {
			customPsk = strings.TrimSpace(customToEnd.Psk)
		}

		if isClearPsk(customPsk) {
			encPsk = ""
		} else if isGeneratePsk(customPsk) {
			rawPsk, err := crypto.GenerateWgPsk()
			if err != nil {
				return nil, fmt.Errorf("failed to generate PSK: %w", err)
			}
			encrypted, err := m.vault.EncryptField(rawPsk)
			if err != nil {
				return nil, err
			}
			encPsk = encrypted
		} else if customPsk != "" {
			if dec, err := m.vault.DecryptField(customPsk); err == nil && crypto.ValidateWgKey(dec) == nil {
				encPsk = customPsk
			} else {
				if err := crypto.ValidateWgKey(customPsk); err != nil {
					return nil, fmt.Errorf("invalid custom PSK: %w", err)
				}
				encrypted, err := m.vault.EncryptField(customPsk)
				if err != nil {
					return nil, err
				}
				encPsk = encrypted
			}
		} else {
			rawPsk, err := crypto.GenerateWgPsk()
			if err != nil {
				return nil, fmt.Errorf("failed to generate PSK: %w", err)
			}
			encrypted, err := m.vault.EncryptField(rawPsk)
			if err != nil {
				return nil, err
			}
			encPsk = encrypted
		}
	}

	fromAddr := ""
	toAddr := ""
	fromNeighborAddr := ""
	toNeighborAddr := ""
	fromIface := ""
	toIface := ""

	if customFromEnd != nil {
		fromIface = strings.TrimSpace(customFromEnd.Interface)
		fromAddr = strings.TrimSpace(customFromEnd.Address)
		fromNeighborAddr = strings.TrimSpace(customFromEnd.NeighborAddress)
	}
	if customToEnd != nil {
		toIface = strings.TrimSpace(customToEnd.Interface)
		toAddr = strings.TrimSpace(customToEnd.Address)
		toNeighborAddr = strings.TrimSpace(customToEnd.NeighborAddress)
	}

	if isManual {
		if fromIface == "" && !fromNode.IsExternal {
			return nil, fmt.Errorf("interface name is required for node %s in manual link", fromNode.Name)
		}
		if toIface == "" && !toNode.IsExternal {
			return nil, fmt.Errorf("interface name is required for node %s in manual link", toNode.Name)
		}
		// Cross-fill local IPs if only the peer's neighbor IP was supplied (legacy input)
		if fromAddr == "" && toNeighborAddr != "" {
			fromAddr = toNeighborAddr
		}
		if toAddr == "" && fromNeighborAddr != "" {
			toAddr = fromNeighborAddr
		}
		if fromAddr == "" {
			return nil, fmt.Errorf("local IP address is required for node %s in manual link", fromNode.Name)
		}
		if toAddr == "" {
			return nil, fmt.Errorf("local IP address is required for node %s in manual link", toNode.Name)
		}
		// NeighborAddress is a system-managed derivative: always mirror the peer's local address
		fromNeighborAddr = toAddr
		toNeighborAddr = fromAddr
	} else if isVirtual {
		// Virtual links do not auto-generate link-local addresses
	} else if fromNode.IsClient || toNode.IsClient {
		if fromAddr == "" || toAddr == "" {
			ula1, ula2, err := compiler.GenerateRandomClientIPv6ULA127()
			if err != nil {
				return nil, err
			}
			if fromNode.IsClient {
				if toAddr == "" {
					toAddr = ula1
				}
				if fromAddr == "" {
					if fromNode.ClientAdvertiseMainIP && config.CleanCIDR(fromNode.IP6) != "" {
						fromAddr = config.CleanCIDR(fromNode.IP6) + "/128"
					} else {
						fromAddr = ula2
					}
				}
			} else {
				if fromAddr == "" {
					fromAddr = ula1
				}
				if toAddr == "" {
					if toNode.ClientAdvertiseMainIP && config.CleanCIDR(toNode.IP6) != "" {
						toAddr = config.CleanCIDR(toNode.IP6) + "/128"
					} else {
						toAddr = ula2
					}
				}
			}
		}
	}

	usedIfacesFrom := make(map[string]bool)
	usedIfacesTo := make(map[string]bool)
	wgIfacesFrom := make(map[string]bool)
	wgIfacesTo := make(map[string]bool)
	for _, l := range cfg.Links {
		if l.From.Name == fromNode.Name {
			usedIfacesFrom[l.From.Interface] = true
			if !l.IsManual() && !l.IsVirtual() {
				wgIfacesFrom[l.From.Interface] = true
			}
		}
		if l.To.Name == fromNode.Name {
			usedIfacesFrom[l.To.Interface] = true
			if !l.IsManual() && !l.IsVirtual() {
				wgIfacesFrom[l.To.Interface] = true
			}
		}
		if l.From.Name == toNode.Name {
			usedIfacesTo[l.From.Interface] = true
			if !l.IsManual() && !l.IsVirtual() {
				wgIfacesTo[l.From.Interface] = true
			}
		}
		if l.To.Name == toNode.Name {
			usedIfacesTo[l.To.Interface] = true
			if !l.IsManual() && !l.IsVirtual() {
				wgIfacesTo[l.To.Interface] = true
			}
		}
	}

	var linkIndex int
	if !isManual && !isVirtual {
		// Find the lowest deterministic index k (0, 1, 2...) such that default interface names don't collide
		var candFromIface, candToIface string
		for k := 0; ; k++ {
			s := ""
			if k > 0 {
				s = fmt.Sprintf("%d", k)
			}
			candFrom := compiler.GetInterfaceNameWithSuffix(toNode.Name, s, toNode.IsExternal)
			candTo := compiler.GetInterfaceNameWithSuffix(fromNode.Name, s, fromNode.IsExternal)
			if !usedIfacesFrom[candFrom] && !usedIfacesTo[candTo] {
				candFromIface = candFrom
				candToIface = candTo
				linkIndex = k
				break
			}
		}

		if fromIface == "" {
			fromIface = candFromIface
		}
		if toIface == "" {
			toIface = candToIface
		}
	}

	if !isManual && !isVirtual && !fromNode.IsClient && !toNode.IsClient {
		if fromAddr == "" && fromNode.IP != "" {
			fromAddr, _ = compiler.DeriveIPv6LinkLocal(fromNode.IP, linkIndex)
		}
		if fromAddr == "" {
			fromAddr = fmt.Sprintf("fe80::%x/64", 1+linkIndex*2)
		}

		if toAddr == "" && toNode.IP != "" {
			toAddr, _ = compiler.DeriveIPv6LinkLocal(toNode.IP, linkIndex)
		}
		if toAddr == "" {
			toAddr = fmt.Sprintf("fe80::%x/64", 2+linkIndex*2)
		}
	}

	if isManual {
		for _, l := range cfg.Links {
			samePair := (l.From.Name == fromNode.Name && l.To.Name == toNode.Name) ||
				(l.From.Name == toNode.Name && l.To.Name == fromNode.Name)
			if !samePair {
				continue
			}
			var existingFromIface, existingToIface string
			if l.From.Name == fromNode.Name {
				existingFromIface = l.From.Interface
				existingToIface = l.To.Interface
			} else {
				existingFromIface = l.To.Interface
				existingToIface = l.From.Interface
			}
			if !fromNode.IsExternal && fromIface != "" && existingFromIface == fromIface {
				return nil, fmt.Errorf("interface %s already exists on node %s", fromIface, fromNode.Name)
			}
			if !toNode.IsExternal && toIface != "" && existingToIface == toIface {
				return nil, fmt.Errorf("interface %s already exists on node %s", toIface, toNode.Name)
			}
		}

		if !fromNode.IsExternal && fromIface != "" && wgIfacesFrom[fromIface] {
			return nil, fmt.Errorf("interface %s already exists on node %s", fromIface, fromNode.Name)
		}
		if !toNode.IsExternal && toIface != "" && wgIfacesTo[toIface] {
			return nil, fmt.Errorf("interface %s already exists on node %s", toIface, toNode.Name)
		}
	} else if !isVirtual {
		if !fromNode.IsExternal && fromIface != "" && usedIfacesFrom[fromIface] {
			return nil, fmt.Errorf("interface %s already exists on node %s", fromIface, fromNode.Name)
		}
		if !toNode.IsExternal && toIface != "" && usedIfacesTo[toIface] {
			return nil, fmt.Errorf("interface %s already exists on node %s", toIface, toNode.Name)
		}
	}

	fromEP := ""
	toEP := ""
	fromKeepalive := 0
	toKeepalive := 0
	var epTo, epFrom *config.Entrypoint

	fromTag := ""
	toTag := ""
	if customFromEnd != nil {
		fromTag = strings.TrimSpace(customFromEnd.Tag)
		if fromTag == "__CLEAR__" || fromTag == "<clear>" {
			fromTag = ""
		}
	}
	if customToEnd != nil {
		toTag = strings.TrimSpace(customToEnd.Tag)
		if toTag == "__CLEAR__" || toTag == "<clear>" {
			toTag = ""
		}
	}

	if isManual || isVirtual {
		if customFromEnd != nil {
			fromPort = customFromEnd.ListenPort
			fromEP = customFromEnd.Endpoint
			fromKeepalive = customFromEnd.PersistentKeepalive
		} else {
			fromPort = 0
		}
		if customToEnd != nil {
			toPort = customToEnd.ListenPort
			toEP = customToEnd.Endpoint
			toKeepalive = customToEnd.PersistentKeepalive
		} else {
			toPort = 0
		}
	} else {
		baseFromPort := 0
		if toNode.IP != "" {
			baseFromPort = compiler.DerivePortFromIP(toNode.IP)
		} else if toNode.IsClient {
			baseFromPort = compiler.DerivePortFromIP(toNode.Name)
		} else {
			baseFromPort = 51820
		}
		baseToPort := 0
		if fromNode.IP != "" {
			baseToPort = compiler.DerivePortFromIP(fromNode.IP)
		} else if fromNode.IsClient {
			baseToPort = compiler.DerivePortFromIP(fromNode.Name)
		} else {
			baseToPort = 51820
		}

		isPortUsedOnNode := func(nodeName string, port int) bool {
			for _, l := range cfg.Links {
				if l.From.Name == nodeName && l.From.ListenPort == port {
					return true
				}
				if l.To.Name == nodeName && l.To.ListenPort == port {
					return true
				}
			}
			return false
		}

		if customFromEnd != nil && customFromEnd.ListenPort > 0 {
			fromPort = customFromEnd.ListenPort
		}
		if customToEnd != nil && customToEnd.ListenPort > 0 {
			toPort = customToEnd.ListenPort
		}
		if fromPort == 0 && !fromNode.IsUnmanaged() {
			fromPort = baseFromPort + linkIndex
			for isPortUsedOnNode(fromNode.Name, fromPort) && fromPort < 65535 {
				fromPort++
			}
		}
		if toPort == 0 && !toNode.IsUnmanaged() {
			toPort = baseToPort + linkIndex
			for isPortUsedOnNode(toNode.Name, toPort) && toPort < 65535 {
				toPort++
			}
		}

		if customFromEnd != nil && customFromEnd.Endpoint != "" {
			fromEP = customFromEnd.Endpoint
		}
		if customToEnd != nil && customToEnd.Endpoint != "" {
			toEP = customToEnd.Endpoint
		}

		if fromNode.IsUnmanaged() {
			// fromNode is unmanaged (external or client), connecting to toNode (managed internal)
			fromEP, _, epTo = compiler.ResolvePeerEndpointWithTag(fromNode, toNode, toTag, nil, toPort)
			if toEP == "" {
				toEP, _, epFrom = compiler.ResolvePeerEndpointWithTag(toNode, fromNode, fromTag, nil, fromPort)
			}
			if toEP == "" && customFromEnd != nil && customFromEnd.Endpoint != "" && customFromEnd.Endpoint != fromEP {
				toEP = customFromEnd.Endpoint
			}
		} else if toNode.IsUnmanaged() {
			// toNode is unmanaged (external or client), connecting to fromNode (managed internal)
			toEP, _, epFrom = compiler.ResolvePeerEndpointWithTag(toNode, fromNode, fromTag, nil, fromPort)
			if fromEP == "" {
				fromEP, _, epTo = compiler.ResolvePeerEndpointWithTag(fromNode, toNode, toTag, nil, toPort)
			}
			if fromEP == "" && customToEnd != nil && customToEnd.Endpoint != "" && customToEnd.Endpoint != toEP {
				fromEP = customToEnd.Endpoint
			}
		} else {
			fromEP, _, epTo = compiler.ResolvePeerEndpointWithTag(fromNode, toNode, toTag, nil, toPort)
			toEP, _, epFrom = compiler.ResolvePeerEndpointWithTag(toNode, fromNode, fromTag, nil, fromPort)
		}

		if fromEP != "" && !fromNode.IsExternal {
			fromKeepalive = 25
		}
		if toEP != "" && !toNode.IsExternal {
			toKeepalive = 25
		}
		if customFromEnd != nil && customFromEnd.PersistentKeepalive > 0 {
			fromKeepalive = customFromEnd.PersistentKeepalive
		}
		if customToEnd != nil && customToEnd.PersistentKeepalive > 0 {
			toKeepalive = customToEnd.PersistentKeepalive
		}
	}

	// Determine LinkEnd MTU: used entrypoint mtu minus 80 (wg overhead)
	resolveUsedMTU := func(primaryEP, fallbackEP *config.Entrypoint, selfNode, peerNode *config.Node) int {
		var ep *config.Entrypoint
		if primaryEP != nil && !primaryEP.IsNone() {
			ep = primaryEP
		} else if fallbackEP != nil && !fallbackEP.IsNone() {
			ep = fallbackEP
		} else {
			if selfNode != nil {
				for i := range selfNode.Entrypoints {
					if !selfNode.Entrypoints[i].IsNone() {
						ep = &selfNode.Entrypoints[i]
						break
					}
				}
			}
			if ep == nil && peerNode != nil {
				for i := range peerNode.Entrypoints {
					if !peerNode.Entrypoints[i].IsNone() {
						ep = &peerNode.Entrypoints[i]
						break
					}
				}
			}
		}

		baseMTU := 1500
		if ep != nil && ep.MTU > 0 {
			baseMTU = ep.MTU
		}
		return baseMTU - 80
	}

	var fromMTU, toMTU int
	if isManual {
		fromMTU = 1500
		toMTU = 1500
	} else if isVirtual {
		fromMTU = 0
		toMTU = 0
	} else {
		fromMTU = resolveUsedMTU(epTo, epFrom, fromNode, toNode)
		toMTU = resolveUsedMTU(epFrom, epTo, toNode, fromNode)
	}
	if fromCustomMTU > 0 {
		fromMTU = fromCustomMTU
	}
	if toCustomMTU > 0 {
		toMTU = toCustomMTU
	}
	if customFromEnd != nil && customFromEnd.MTU > 0 {
		fromMTU = customFromEnd.MTU
	}
	if customToEnd != nil && customToEnd.MTU > 0 {
		toMTU = customToEnd.MTU
	}

	fromUseIP := false
	if customFromEnd != nil {
		fromUseIP = customFromEnd.UseIp
	}
	toUseIP := false
	if customToEnd != nil {
		toUseIP = customToEnd.UseIp
	}

	fromPolicy := ""
	if customFromEnd != nil && customFromEnd.Policy != "" {
		fromPolicy = customFromEnd.Policy
	} else if toNode.IsExternal {
		fromPolicy = config.PolicyDN42
	} else if !isVirtual {
		fromPolicy = config.PolicyDefault
	}

	toPolicy := ""
	if customToEnd != nil && customToEnd.Policy != "" {
		toPolicy = customToEnd.Policy
	} else if fromNode.IsExternal {
		toPolicy = config.PolicyDN42
	} else if !isVirtual {
		toPolicy = config.PolicyDefault
	}

	fromCost := 0
	if customFromEnd != nil && customFromEnd.Cost != 0 {
		fromCost = customFromEnd.Cost
	}
	toCost := 0
	if customToEnd != nil && customToEnd.Cost != 0 {
		toCost = customToEnd.Cost
	}

	fromFwmark := ""
	if customFromEnd != nil && strings.TrimSpace(customFromEnd.Fwmark) != "" {
		fromFwmark = strings.TrimSpace(customFromEnd.Fwmark)
	}
	toFwmark := ""
	if customToEnd != nil && strings.TrimSpace(customToEnd.Fwmark) != "" {
		toFwmark = strings.TrimSpace(customToEnd.Fwmark)
	}

	fromMark := ""
	if customFromEnd != nil && strings.TrimSpace(customFromEnd.Mark) != "" {
		fromMark = strings.TrimSpace(customFromEnd.Mark)
	}
	toMark := ""
	if customToEnd != nil && strings.TrimSpace(customToEnd.Mark) != "" {
		toMark = strings.TrimSpace(customToEnd.Mark)
	}

	var fromPref, toPref *int
	if customFromEnd != nil && customFromEnd.Preference != nil {
		fromPref = customFromEnd.Preference
	}
	if customToEnd != nil && customToEnd.Preference != nil {
		toPref = customToEnd.Preference
	}

	fromRoutingPolicy := ""
	if customFromEnd != nil && customFromEnd.RoutingPolicy != "" {
		fromRoutingPolicy = config.NormalizeRoutingPolicy(customFromEnd.RoutingPolicy)
	}
	toRoutingPolicy := ""
	if customToEnd != nil && customToEnd.RoutingPolicy != "" {
		toRoutingPolicy = config.NormalizeRoutingPolicy(customToEnd.RoutingPolicy)
	}

	fromAddPaths := ""
	if customFromEnd != nil && customFromEnd.AddPaths != "" {
		if strings.EqualFold(customFromEnd.AddPaths, "inherit") {
			fromAddPaths = ""
		} else {
			fromAddPaths = config.NormalizeAddPaths(customFromEnd.AddPaths)
		}
	}
	toAddPaths := ""
	if customToEnd != nil && customToEnd.AddPaths != "" {
		if strings.EqualFold(customToEnd.AddPaths, "inherit") {
			toAddPaths = ""
		} else {
			toAddPaths = config.NormalizeAddPaths(customToEnd.AddPaths)
		}
	}

	fromNote := ""
	if customFromEnd != nil {
		fromNote = customFromEnd.Note
	}
	toNote := ""
	if customToEnd != nil {
		toNote = customToEnd.Note
	}

	var fromAddr4, toAddr4 string
	if assignIPv4 {
		fromMainIP := fromNode.IP
		if fromMainIP == "" {
			fromMainIP = fromNode.ExternalIP
		}
		if fromMainIP == "" && fromNode.IsClient {
			fromMainIP = fromNode.Name
		}
		toMainIP := toNode.IP
		if toMainIP == "" {
			toMainIP = toNode.ExternalIP
		}
		if toMainIP == "" && toNode.IsClient {
			toMainIP = toNode.Name
		}
		if fromMainIP != "" && toMainIP != "" {
			usedAddr4 := make(map[string]bool)
			for _, l := range cfg.Links {
				if l.From.Address4 != "" {
					usedAddr4[l.From.Address4] = true
				}
				if l.To.Address4 != "" {
					usedAddr4[l.To.Address4] = true
				}
			}
			for attempt := linkIndex; attempt < linkIndex+1000; attempt++ {
				if a1, a2, err := compiler.DeriveIPv4LinkLocal(fromMainIP, toMainIP, attempt); err == nil {
					if !usedAddr4[a1] && !usedAddr4[a2] {
						fromAddr4 = a1
						toAddr4 = a2
						break
					}
				} else {
					break
				}
			}
		}
		if fromNode.IsClient && fromNode.ClientAdvertiseMainIP && config.CleanCIDR(fromNode.IP) != "" {
			fromAddr4 = config.CleanCIDR(fromNode.IP) + "/32"
		}
		if toNode.IsClient && toNode.ClientAdvertiseMainIP && config.CleanCIDR(toNode.IP) != "" {
			toAddr4 = config.CleanCIDR(toNode.IP) + "/32"
		}
	}
	if customFromEnd != nil && customFromEnd.Address4 != "" {
		fromAddr4 = customFromEnd.Address4
	}
	if customToEnd != nil && customToEnd.Address4 != "" {
		toAddr4 = customToEnd.Address4
	}

	link := &config.Link{
		Type:       linkType,
		AssignIPv4: assignIPv4,
		DisableBFD: disableBFD,
		Disabled:   linkDisabled,
		Note:       linkNote,
		Psk:        encPsk,
		From: config.LinkEnd{
			Name:                fromNode.Name,
			Type:                linkType,
			Interface:           fromIface,
			Address:             fromAddr,
			Address4:            fromAddr4,
			NeighborAddress:     fromNeighborAddr,
			ListenPort:          fromPort,
			Tag:                 fromTag,
			Endpoint:            fromEP,
			PrivateKey:          encPrivFrom,
			PublicKey:           pubKeyFrom,
			Psk:                 encPsk,
			PersistentKeepalive: fromKeepalive,
			MTU:                 fromMTU,
			UseIp:               fromUseIP,
			Policy:              fromPolicy,
			RoutingPolicy:       fromRoutingPolicy,
			AddPaths:            fromAddPaths,
			Cost:                fromCost,
			Fwmark:              fromFwmark,
			Preference:          fromPref,
			Mark:                fromMark,
			Note:                fromNote,
		},
		To: config.LinkEnd{
			Name:                toNode.Name,
			Type:                linkType,
			Interface:           toIface,
			Address:             toAddr,
			Address4:            toAddr4,
			NeighborAddress:     toNeighborAddr,
			ListenPort:          toPort,
			Tag:                 toTag,
			Endpoint:            toEP,
			PrivateKey:          encPrivTo,
			PublicKey:           pubKeyTo,
			Psk:                 encPsk,
			PersistentKeepalive: toKeepalive,
			MTU:                 toMTU,
			UseIp:               toUseIP,
			Policy:              toPolicy,
			RoutingPolicy:       toRoutingPolicy,
			AddPaths:            toAddPaths,
			Cost:                toCost,
			Fwmark:              toFwmark,
			Preference:          toPref,
			Mark:                toMark,
			Note:                toNote,
		},
		Tags:       tags,
		ModifiedAt: time.Now().UTC(),
	}

	if customFromEnd != nil {
		link.From.Obfuscator = customFromEnd.Obfuscator
		link.From.ObfuscatorParameters = customFromEnd.ObfuscatorParameters.Clone()
	}
	if customToEnd != nil {
		link.To.Obfuscator = customToEnd.Obfuscator
		link.To.ObfuscatorParameters = customToEnd.ObfuscatorParameters.Clone()
	}

	if !isManual && !isVirtual {
		if err := m.prepareLinkObfuscator(cfg, link, fromNode, toNode, true); err != nil {
			return nil, err
		}
		link.From.ResolvedEndpoint = compiler.ResolveLinkEndpoint(fromNode, toNode, &link.From, &link.To)
		link.To.ResolvedEndpoint = compiler.ResolveLinkEndpoint(toNode, fromNode, &link.To, &link.From)
	}

	return link, nil
}

// AddLink adds a new WireGuard link between two nodes.
// Optional customMTU can specify [fromMTU, toMTU] (relative to node1Name, node2Name).
func (m *Manager) AddLink(node1Name, node2Name string, listenPort1, listenPort2 int, tags []string, customMTU ...int) (*config.Link, error) {
	var fromEnd, toEnd *config.LinkEnd
	if listenPort1 > 0 {
		fromEnd = &config.LinkEnd{Name: node1Name, ListenPort: listenPort1}
	}
	if listenPort2 > 0 {
		toEnd = &config.LinkEnd{Name: node2Name, ListenPort: listenPort2}
	}
	return m.AddLinkAdvanced(node1Name, node2Name, fromEnd, toEnd, tags, customMTU...)
}

// AddLinkAdvanced creates a link with full custom LinkEnd properties (useful for external peering)
func (m *Manager) AddLinkAdvanced(node1Name, node2Name string, fromEnd, toEnd *config.LinkEnd, tags []string, customMTU ...int) (*config.Link, error) {
	assignIPv4 := false
	if fromEnd != nil && fromEnd.Address4 != "" {
		assignIPv4 = true
	}
	if toEnd != nil && toEnd.Address4 != "" {
		assignIPv4 = true
	}
	return m.AddLinkWithOptions(node1Name, node2Name, fromEnd, toEnd, tags, assignIPv4, customMTU...)
}

// AddLinkWithOptions creates a link with full custom LinkEnd properties and link-level options (such as assignIPv4)
func (m *Manager) AddLinkWithOptions(node1Name, node2Name string, fromEnd, toEnd *config.LinkEnd, tags []string, assignIPv4 bool, customMTU ...int) (*config.Link, error) {
	return m.AddLinkWithAllOptions(node1Name, node2Name, fromEnd, toEnd, tags, assignIPv4, false, customMTU...)
}

// AddLinkWithAllOptions creates a link with full custom LinkEnd properties and link-level options (such as assignIPv4, disableBFD)
func (m *Manager) AddLinkWithAllOptions(node1Name, node2Name string, fromEnd, toEnd *config.LinkEnd, tags []string, assignIPv4 bool, disableBFD bool, customMTU ...int) (*config.Link, error) {
	return m.AddLinkWithAllOptionsAndNote(node1Name, node2Name, fromEnd, toEnd, tags, assignIPv4, disableBFD, "", customMTU...)
}

// AddLinkWithAllOptionsAndNote creates a link with full custom LinkEnd properties, link-level options, and note
func (m *Manager) AddLinkWithAllOptionsAndNote(node1Name, node2Name string, fromEnd, toEnd *config.LinkEnd, tags []string, assignIPv4 bool, disableBFD bool, note string, customMTU ...int) (*config.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	isManual := (fromEnd != nil && fromEnd.IsManual()) || (toEnd != nil && toEnd.IsManual())
	isVirtual := (fromEnd != nil && fromEnd.IsVirtual()) || (toEnd != nil && toEnd.IsVirtual())
	if !isManual && !isVirtual && !m.vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}

	cfg := m.store.Get()
	var n1, n2 *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == node1Name {
			n1 = &cfg.Nodes[i]
		}
		if cfg.Nodes[i].Name == node2Name {
			n2 = &cfg.Nodes[i]
		}
	}
	if n1 == nil || n2 == nil {
		return nil, errors.New("one or both nodes not found")
	}

	customMTU1 := 0
	customMTU2 := 0
	if len(customMTU) >= 1 && customMTU[0] > 0 {
		customMTU1 = customMTU[0]
	}
	if len(customMTU) >= 2 && customMTU[1] > 0 {
		customMTU2 = customMTU[1]
	}

	if n1.IsClient || n2.IsClient {
		return nil, errors.New("cannot manually create link for a client node (managed automatically with its parent node)")
	}

	// Lexicographical ordering: from.Name < to.Name
	fromName, toName := n1.Name, n2.Name
	if strings.Compare(fromName, toName) > 0 {
		fromName, toName = toName, fromName
	}

	var lp *config.Link
	if fromEnd != nil || toEnd != nil || assignIPv4 || disableBFD || note != "" || isVirtual {
		lp = &config.Link{
			AssignIPv4: assignIPv4,
			DisableBFD: disableBFD,
			Note:       note,
		}
		if isManual {
			lp.Type = config.LinkTypeManual
		} else if isVirtual {
			lp.Type = config.LinkTypeVirtual
		}
		if fromEnd != nil {
			lp.From = *fromEnd
			if lp.From.Name == "" {
				lp.From.Name = node1Name
			}
			if fromEnd.Type != "" {
				lp.Type = fromEnd.Type
			}
		}
		if toEnd != nil {
			lp.To = *toEnd
			if lp.To.Name == "" {
				lp.To.Name = node2Name
			}
			if toEnd.Type != "" {
				lp.Type = toEnd.Type
			}
		}
	}

	listenPort1 := 0
	listenPort2 := 0
	if fromEnd != nil {
		listenPort1 = fromEnd.ListenPort
	}
	if toEnd != nil {
		listenPort2 = toEnd.ListenPort
	}

	link, err := m.buildLink(cfg, n1, n2, listenPort1, listenPort2, tags, customMTU1, customMTU2, lp)
	if err != nil {
		return nil, err
	}

	cfg.Links = append(cfg.Links, *link)
	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}

	return link, nil
}

// CreateFullMesh creates missing links between specified nodes (or all nodes if nil/empty)
// using default ports and MTU.
func (m *Manager) CreateFullMesh(nodeNames []string) ([]*config.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}

	cfg := m.store.Get()
	var targetNodes []*config.Node

	if len(nodeNames) == 0 {
		for i := range cfg.Nodes {
			if !cfg.Nodes[i].IsExternal {
				targetNodes = append(targetNodes, &cfg.Nodes[i])
			}
		}
	} else {
		nodeMap := make(map[string]*config.Node)
		for i := range cfg.Nodes {
			nodeMap[cfg.Nodes[i].Name] = &cfg.Nodes[i]
		}
		for _, name := range nodeNames {
			if n, ok := nodeMap[name]; ok {
				if !n.IsUnmanaged() {
					targetNodes = append(targetNodes, n)
				}
			}
		}
	}

	if len(targetNodes) < 2 {
		return nil, errors.New("at least two nodes are required to create a mesh")
	}

	var addedLinks []*config.Link
	now := time.Now().UTC()

	for i := 0; i < len(targetNodes); i++ {
		for j := i + 1; j < len(targetNodes); j++ {
			n1 := targetNodes[i]
			n2 := targetNodes[j]

			// Lexicographical ordering
			fromName, toName := n1.Name, n2.Name
			if strings.Compare(fromName, toName) > 0 {
				fromName, toName = toName, fromName
			}

			// Check if link already exists
			exists := false
			for _, l := range cfg.Links {
				if l.From.Name == fromName && l.To.Name == toName {
					exists = true
					break
				}
			}
			if exists {
				continue
			}

			// Generate default ports
			fromPort := compiler.DerivePortFromIP(n2.IP)
			toPort := compiler.DerivePortFromIP(n1.IP)

			link, err := m.buildLink(cfg, n1, n2, fromPort, toPort, nil, 0, 0)
			if err != nil {
				return nil, err
			}
			link.ModifiedAt = now
			cfg.Links = append(cfg.Links, *link)
			addedLinks = append(addedLinks, link)
		}
	}

	if len(addedLinks) > 0 {
		if err := m.store.Save(cfg); err != nil {
			return nil, err
		}
	}

	return addedLinks, nil
}

// UpdateLink updates parameters (listen ports, custom MTUs, tags) of an existing WireGuard link
func (m *Manager) UpdateLink(node1Name, node2Name string, listenPort1, listenPort2 int, tags []string, customMTU ...int) (*config.Link, error) {
	customMTU1 := 0
	customMTU2 := 0
	if len(customMTU) >= 1 && customMTU[0] > 0 {
		customMTU1 = customMTU[0]
	}
	if len(customMTU) >= 2 && customMTU[1] > 0 {
		customMTU2 = customMTU[1]
	}
	return m.UpdateLinkWithCAS(node1Name, node2Name, listenPort1, listenPort2, tags, customMTU1, customMTU2, nil)
}

func (m *Manager) UpdateLinkWithCAS(node1Name, node2Name string, listenPort1, listenPort2 int, tags []string, customMTU1, customMTU2 int, expectedUpdatedAt *time.Time) (*config.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, _ = m.store.CheckFileModified()
	cfg := m.store.Get()
	var n1, n2 *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == node1Name {
			n1 = &cfg.Nodes[i]
		}
		if cfg.Nodes[i].Name == node2Name {
			n2 = &cfg.Nodes[i]
		}
	}
	if n1 == nil || n2 == nil {
		return nil, errors.New("one or both nodes not found")
	}

	// Lexicographical ordering: from.Name < to.Name
	fromNode, toNode := n1, n2
	fromPort, toPort := listenPort1, listenPort2
	fromCustomMTU, toCustomMTU := customMTU1, customMTU2
	if strings.Compare(fromNode.Name, toNode.Name) > 0 {
		fromNode, toNode = toNode, fromNode
		fromPort, toPort = toPort, fromPort
		fromCustomMTU, toCustomMTU = toCustomMTU, fromCustomMTU
	}

	linkIdx := -1
	for i, l := range cfg.Links {
		if l.From.Name == fromNode.Name && l.To.Name == toNode.Name {
			linkIdx = i
			break
		}
	}
	if linkIdx == -1 {
		return nil, ErrLinkNotFound
	}
	if err := checkCASTimestamp(cfg.Links[linkIdx].ModifiedAt, expectedUpdatedAt); err != nil {
		return nil, err
	}

	link := &cfg.Links[linkIdx]

	if fromPort > 0 {
		link.From.ListenPort = fromPort
	}
	if toPort > 0 {
		link.To.ListenPort = toPort
	}
	if fromCustomMTU > 0 {
		link.From.MTU = fromCustomMTU
	}
	if toCustomMTU > 0 {
		link.To.MTU = toCustomMTU
	}
	if tags != nil {
		link.Tags = tags
	}

	isExternalLink := fromNode.IsExternal || toNode.IsExternal
	if !isExternalLink {
		// Re-resolve endpoints and keepalives with updated ports
		fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromNode, toNode, link.To.Tag, nil, link.To.ListenPort)
		toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toNode, fromNode, link.From.Tag, nil, link.From.ListenPort)
		link.From.Endpoint = fromEP
		link.To.Endpoint = toEP
		if fromEP != "" {
			link.From.PersistentKeepalive = 25
		} else {
			link.From.PersistentKeepalive = 0
		}
		if toEP != "" {
			link.To.PersistentKeepalive = 25
		} else {
			link.To.PersistentKeepalive = 0
		}
	} else if toNode.IsExternal {
		toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toNode, fromNode, link.From.Tag, nil, link.From.ListenPort)
		if toEP != "" {
			link.To.Endpoint = toEP
		}
	} else if fromNode.IsExternal {
		fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromNode, toNode, link.To.Tag, nil, link.To.ListenPort)
		if fromEP != "" {
			link.From.Endpoint = fromEP
		}
	}
	link.ModifiedAt = time.Now().UTC()
	if link.From.ObfuscatorEnabled() || link.To.ObfuscatorEnabled() {
		if err := m.prepareLinkObfuscator(cfg, link, fromNode, toNode, false); err != nil {
			return nil, err
		}
	}
	link.From.ResolvedEndpoint = compiler.ResolveLinkEndpoint(fromNode, toNode, &link.From, &link.To)
	link.To.ResolvedEndpoint = compiler.ResolveLinkEndpoint(toNode, fromNode, &link.To, &link.From)

	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}

	return link, nil
}

// UpdateLinkAdvanced updates any parameters of an existing link, including addresses, endpoints, and public keys
func (m *Manager) UpdateLinkAdvanced(node1Name, node2Name string, customFrom, customTo *config.LinkEnd, tags []string) (*config.Link, error) {
	return m.UpdateLinkWithOptions(node1Name, node2Name, customFrom, customTo, tags, nil)
}

// UpdateLinkWithOptions updates parameters of an existing link, including assignIPv4 and disableBFD options
func (m *Manager) UpdateLinkWithOptions(node1Name, node2Name string, customFrom, customTo *config.LinkEnd, tags []string, assignIPv4 *bool, disableBFD ...*bool) (*config.Link, error) {
	var bfd *bool
	if len(disableBFD) > 0 {
		bfd = disableBFD[0]
	}
	return m.UpdateLinkWithAllOptions(node1Name, node2Name, customFrom, customTo, tags, assignIPv4, bfd, nil)
}

// UpdateLinkWithAllOptions updates parameters of an existing link, including assignIPv4, disableBFD, note, and disabled options
func (m *Manager) UpdateLinkWithAllOptions(node1Name, node2Name string, customFrom, customTo *config.LinkEnd, tags []string, assignIPv4 *bool, disableBFD *bool, note *string, disabled ...*bool) (*config.Link, error) {
	var dis *bool
	if len(disabled) > 0 {
		dis = disabled[0]
	}
	return m.UpdateLinkWithAllOptionsCAS(node1Name, node2Name, customFrom, customTo, tags, assignIPv4, disableBFD, note, dis, nil)
}

func (m *Manager) UpdateLinkWithAllOptionsCAS(node1Name, node2Name string, customFrom, customTo *config.LinkEnd, tags []string, assignIPv4 *bool, disableBFD *bool, note *string, disabled *bool, expectedUpdatedAt *time.Time) (*config.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, _ = m.store.CheckFileModified()
	cfg := m.store.Get()
	var n1, n2 *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == node1Name {
			n1 = &cfg.Nodes[i]
		}
		if cfg.Nodes[i].Name == node2Name {
			n2 = &cfg.Nodes[i]
		}
	}
	if n1 == nil || n2 == nil {
		return nil, errors.New("one or both nodes not found")
	}

	fromNode, toNode := n1, n2
	fromEnd, toEnd := customFrom, customTo
	if strings.Compare(fromNode.Name, toNode.Name) > 0 {
		fromNode, toNode = toNode, fromNode
		fromEnd, toEnd = toEnd, fromEnd
	}

	target1 := ""
	target2 := ""
	if customFrom != nil && customFrom.Interface != "" {
		target1 = customFrom.Interface
	}
	if customTo != nil && customTo.Interface != "" {
		target2 = customTo.Interface
	}

	linkIdx := -1
	singleCandidateIdx := -1
	candidateCount := 0
	for i, l := range cfg.Links {
		if l.From.Name == fromNode.Name && l.To.Name == toNode.Name {
			candidateCount++
			singleCandidateIdx = i
			if target1 != "" || target2 != "" {
				match := (target1 == "" || l.From.Interface == target1 || l.To.Interface == target1) &&
					(target2 == "" || l.From.Interface == target2 || l.To.Interface == target2)
				if !match {
					continue
				}
			}
			linkIdx = i
			break
		}
	}
	if linkIdx == -1 && candidateCount == 1 {
		linkIdx = singleCandidateIdx
	}
	if linkIdx == -1 {
		return nil, ErrLinkNotFound
	}

	link := &cfg.Links[linkIdx]
	if err := checkCASTimestamp(link.ModifiedAt, expectedUpdatedAt); err != nil {
		return nil, err
	}

	if fromEnd != nil {
		if fromEnd.Type != "" {
			link.From.Type = fromEnd.Type
		}
		if fromEnd.Interface != "" {
			link.From.Interface = fromEnd.Interface
		}
		if fromEnd.ListenPort > 0 {
			link.From.ListenPort = fromEnd.ListenPort
		}
		if fromEnd.Tag != "" {
			if fromEnd.Tag == "__CLEAR__" || fromEnd.Tag == "<clear>" {
				link.From.Tag = ""
			} else {
				link.From.Tag = strings.TrimSpace(fromEnd.Tag)
			}
		}
		if fromEnd.Address != "" {
			link.From.Address = fromEnd.Address
		}
		if fromEnd.Endpoint != "" {
			link.From.Endpoint = fromEnd.Endpoint
		}
		if fromEnd.MTU > 0 {
			link.From.MTU = fromEnd.MTU
		}
		if fromEnd.PersistentKeepalive >= 0 {
			link.From.PersistentKeepalive = fromEnd.PersistentKeepalive
		}
		if fromNode.IsExternal && fromEnd.PublicKey != "" {
			link.From.PublicKey = fromEnd.PublicKey
		}
		link.From.UseIp = fromEnd.UseIp
		if fromEnd.Policy != "" {
			link.From.Policy = fromEnd.Policy
		}
		if fromEnd.Cost != 0 {
			link.From.Cost = fromEnd.Cost
		}
		if fromEnd.Fwmark != "" {
			link.From.Fwmark = strings.TrimSpace(fromEnd.Fwmark)
		}
		if fromEnd.Preference != nil {
			link.From.Preference = fromEnd.Preference
		}
		if fromEnd.Mark != "" {
			link.From.Mark = strings.TrimSpace(fromEnd.Mark)
		}
		if fromEnd.RoutingPolicy != "" {
			if strings.EqualFold(fromEnd.RoutingPolicy, "inherit") {
				link.From.RoutingPolicy = ""
			} else {
				link.From.RoutingPolicy = config.NormalizeRoutingPolicy(fromEnd.RoutingPolicy)
			}
		}
		if fromEnd.AddPaths != "" {
			if strings.EqualFold(fromEnd.AddPaths, "inherit") {
				link.From.AddPaths = ""
			} else {
				link.From.AddPaths = config.NormalizeAddPaths(fromEnd.AddPaths)
			}
		}
		if fromEnd.Note != "" {
			if fromEnd.Note == "__CLEAR__" || fromEnd.Note == "<clear>" {
				link.From.Note = ""
			} else {
				link.From.Note = fromEnd.Note
			}
		}
		if fromEnd.Obfuscator != "" {
			link.From.Obfuscator = config.NormalizeObfuscatorRole(fromEnd.Obfuscator)
			if !link.From.ObfuscatorEnabled() {
				link.From.ObfuscatorParameters = nil
			}
		}
		if fromEnd.ObfuscatorParameters != nil {
			link.From.ObfuscatorParameters = fromEnd.ObfuscatorParameters.Clone()
		}
	}

	if toEnd != nil {
		if toEnd.Type != "" {
			link.To.Type = toEnd.Type
		}
		if toEnd.Interface != "" {
			link.To.Interface = toEnd.Interface
		}
		if toEnd.ListenPort > 0 {
			link.To.ListenPort = toEnd.ListenPort
		}
		if toEnd.Tag != "" {
			if toEnd.Tag == "__CLEAR__" || toEnd.Tag == "<clear>" {
				link.To.Tag = ""
			} else {
				link.To.Tag = strings.TrimSpace(toEnd.Tag)
			}
		}
		if toEnd.Address != "" {
			link.To.Address = toEnd.Address
		}
		if toEnd.Endpoint != "" {
			link.To.Endpoint = toEnd.Endpoint
		}
		if toEnd.MTU > 0 {
			link.To.MTU = toEnd.MTU
		}
		if toEnd.PersistentKeepalive >= 0 {
			link.To.PersistentKeepalive = toEnd.PersistentKeepalive
		}
		if toNode.IsExternal && toEnd.PublicKey != "" {
			link.To.PublicKey = toEnd.PublicKey
		}
		link.To.UseIp = toEnd.UseIp
		if toEnd.Policy != "" {
			link.To.Policy = toEnd.Policy
		}
		if toEnd.Cost != 0 {
			link.To.Cost = toEnd.Cost
		}
		if toEnd.Fwmark != "" {
			link.To.Fwmark = strings.TrimSpace(toEnd.Fwmark)
		}
		if toEnd.Preference != nil {
			link.To.Preference = toEnd.Preference
		}
		if toEnd.Mark != "" {
			link.To.Mark = strings.TrimSpace(toEnd.Mark)
		}
		if toEnd.RoutingPolicy != "" {
			if strings.EqualFold(toEnd.RoutingPolicy, "inherit") {
				link.To.RoutingPolicy = ""
			} else {
				link.To.RoutingPolicy = config.NormalizeRoutingPolicy(toEnd.RoutingPolicy)
			}
		}
		if toEnd.AddPaths != "" {
			if strings.EqualFold(toEnd.AddPaths, "inherit") {
				link.To.AddPaths = ""
			} else {
				link.To.AddPaths = config.NormalizeAddPaths(toEnd.AddPaths)
			}
		}
		if toEnd.Note != "" {
			if toEnd.Note == "__CLEAR__" || toEnd.Note == "<clear>" {
				link.To.Note = ""
			} else {
				link.To.Note = toEnd.Note
			}
		}
		if toEnd.Obfuscator != "" {
			link.To.Obfuscator = config.NormalizeObfuscatorRole(toEnd.Obfuscator)
			if !link.To.ObfuscatorEnabled() {
				link.To.ObfuscatorParameters = nil
			}
		}
		if toEnd.ObfuscatorParameters != nil {
			link.To.ObfuscatorParameters = toEnd.ObfuscatorParameters.Clone()
		}
	}

	if (fromEnd != nil && isClearPsk(fromEnd.Psk)) || (toEnd != nil && isClearPsk(toEnd.Psk)) {
		link.Psk = ""
		link.From.Psk = ""
		link.To.Psk = ""
	} else if (fromEnd != nil && isGeneratePsk(fromEnd.Psk)) || (toEnd != nil && isGeneratePsk(toEnd.Psk)) {
		rawPsk, err := crypto.GenerateWgPsk()
		if err != nil {
			return nil, fmt.Errorf("failed to generate PSK: %w", err)
		}
		encPsk, err := m.vault.EncryptField(rawPsk)
		if err != nil {
			return nil, err
		}
		link.Psk = encPsk
		link.From.Psk = encPsk
		link.To.Psk = encPsk
	} else {
		pskCandidate := ""
		if fromEnd != nil && fromEnd.Psk != "" && fromEnd.Psk != link.Psk && fromEnd.Psk != link.From.Psk && fromEnd.Psk != link.To.Psk {
			pskCandidate = strings.TrimSpace(fromEnd.Psk)
		} else if toEnd != nil && toEnd.Psk != "" && toEnd.Psk != link.Psk && toEnd.Psk != link.From.Psk && toEnd.Psk != link.To.Psk {
			pskCandidate = strings.TrimSpace(toEnd.Psk)
		}

		if pskCandidate != "" {
			if dec, err := m.vault.DecryptField(pskCandidate); err == nil && crypto.ValidateWgKey(dec) == nil {
				link.Psk = pskCandidate
				link.From.Psk = pskCandidate
				link.To.Psk = pskCandidate
			} else {
				if err := crypto.ValidateWgKey(pskCandidate); err != nil {
					return nil, fmt.Errorf("invalid PSK: %w", err)
				}
				encPsk, err := m.vault.EncryptField(pskCandidate)
				if err != nil {
					return nil, err
				}
				link.Psk = encPsk
				link.From.Psk = encPsk
				link.To.Psk = encPsk
			}
		}
	}

	if link.From.IsVirtual() || link.To.IsVirtual() || link.Type == config.LinkTypeVirtual || (fromEnd != nil && fromEnd.IsVirtual()) || (toEnd != nil && toEnd.IsVirtual()) {
		link.Type = config.LinkTypeVirtual
		link.From.Type = config.LinkTypeVirtual
		link.To.Type = config.LinkTypeVirtual
	} else if link.From.IsManual() || link.To.IsManual() || link.Type == config.LinkTypeManual || (fromEnd != nil && fromEnd.IsManual()) || (toEnd != nil && toEnd.IsManual()) {
		link.Type = config.LinkTypeManual
		link.From.Type = config.LinkTypeManual
		link.To.Type = config.LinkTypeManual

		// Cross-fill missing local IP from the peer's stored neighbor IP (legacy entries)
		if link.From.Address == "" && link.To.NeighborAddress != "" {
			link.From.Address = link.To.NeighborAddress
		}
		if link.To.Address == "" && link.From.NeighborAddress != "" {
			link.To.Address = link.From.NeighborAddress
		}
		// NeighborAddress is a system-managed derivative: always mirror the peer's local address
		// (kept when the peer has no address, where it records the peer's BGP IP)
		if link.To.Address != "" {
			link.From.NeighborAddress = link.To.Address
		}
		if link.From.Address != "" {
			link.To.NeighborAddress = link.From.Address
		}

		if strings.TrimSpace(link.From.Interface) == "" && !fromNode.IsExternal {
			return nil, fmt.Errorf("interface name is required for node %s in manual link", fromNode.Name)
		}
		if strings.TrimSpace(link.To.Interface) == "" && !toNode.IsExternal {
			return nil, fmt.Errorf("interface name is required for node %s in manual link", toNode.Name)
		}
		if strings.TrimSpace(link.From.Address) == "" {
			return nil, fmt.Errorf("local IP address is required for node %s in manual link", fromNode.Name)
		}
		if strings.TrimSpace(link.To.Address) == "" {
			return nil, fmt.Errorf("local IP address is required for node %s in manual link", toNode.Name)
		}
	}

	if tags != nil {
		link.Tags = tags
	}

	if fromEnd != nil && fromEnd.Address4 != "" {
		link.From.Address4 = fromEnd.Address4
	}
	if toEnd != nil && toEnd.Address4 != "" {
		link.To.Address4 = toEnd.Address4
	}

	if disableBFD != nil {
		link.DisableBFD = *disableBFD
	}
	if disabled != nil {
		link.Disabled = *disabled
	}

	if note != nil {
		if *note == "__CLEAR__" || *note == "<clear>" {
			link.Note = ""
		} else {
			link.Note = *note
		}
	}

	if assignIPv4 != nil {
		link.AssignIPv4 = *assignIPv4
		if *assignIPv4 {
			linkIndex := 0
			s := compiler.ExtractInterfaceSuffix(link.From.Interface, toNode.Name, toNode.IsExternal)
			if s == "" {
				s = compiler.ExtractInterfaceSuffix(link.To.Interface, fromNode.Name, fromNode.IsExternal)
			}
			linkIndex = compiler.LinkIndexFromSuffix(s)

			fromMainIP := fromNode.IP
			if fromMainIP == "" {
				fromMainIP = fromNode.ExternalIP
			}
			toMainIP := toNode.IP
			if toMainIP == "" {
				toMainIP = toNode.ExternalIP
			}
			if fromMainIP != "" && toMainIP != "" {
				if a1, a2, err := compiler.DeriveIPv4LinkLocal(fromMainIP, toMainIP, linkIndex); err == nil {
					if fromEnd == nil || fromEnd.Address4 == "" {
						link.From.Address4 = a1
					}
					if toEnd == nil || toEnd.Address4 == "" {
						link.To.Address4 = a2
					}
				}
			}
		} else {
			link.From.Address4 = ""
			link.To.Address4 = ""
		}
	} else if link.AssignIPv4 && (link.From.Address4 == "" || link.To.Address4 == "") {
		linkIndex := 0
		s := compiler.ExtractInterfaceSuffix(link.From.Interface, toNode.Name, toNode.IsExternal)
		if s == "" {
			s = compiler.ExtractInterfaceSuffix(link.To.Interface, fromNode.Name, fromNode.IsExternal)
		}
		linkIndex = compiler.LinkIndexFromSuffix(s)

		fromMainIP := fromNode.IP
		if fromMainIP == "" {
			fromMainIP = fromNode.ExternalIP
		}
		if fromMainIP == "" && fromNode.IsClient {
			fromMainIP = fromNode.Name
		}
		toMainIP := toNode.IP
		if toMainIP == "" {
			toMainIP = toNode.ExternalIP
		}
		if toMainIP == "" && toNode.IsClient {
			toMainIP = toNode.Name
		}
		if fromMainIP != "" && toMainIP != "" {
			if a1, a2, err := compiler.DeriveIPv4LinkLocal(fromMainIP, toMainIP, linkIndex); err == nil {
				if link.From.Address4 == "" {
					link.From.Address4 = a1
				}
				if link.To.Address4 == "" {
					link.To.Address4 = a2
				}
			}
		}
	}

	isExternalLink := fromNode.IsExternal || toNode.IsExternal
	if !isExternalLink && !link.IsManual() && !link.IsVirtual() {
		fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromNode, toNode, link.To.Tag, nil, link.To.ListenPort)
		toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toNode, fromNode, link.From.Tag, nil, link.From.ListenPort)
		link.From.Endpoint = fromEP
		link.To.Endpoint = toEP
		if fromEP != "" {
			if fromEnd != nil && fromEnd.PersistentKeepalive > 0 {
				link.From.PersistentKeepalive = fromEnd.PersistentKeepalive
			} else {
				link.From.PersistentKeepalive = 25
			}
		} else {
			link.From.PersistentKeepalive = 0
		}
		if toEP != "" {
			if toEnd != nil && toEnd.PersistentKeepalive > 0 {
				link.To.PersistentKeepalive = toEnd.PersistentKeepalive
			} else {
				link.To.PersistentKeepalive = 25
			}
		} else {
			link.To.PersistentKeepalive = 0
		}
	} else if toNode.IsExternal && !link.IsManual() && !link.IsVirtual() {
		toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toNode, fromNode, link.From.Tag, nil, link.From.ListenPort)
		if toEP != "" || link.From.Tag != "" {
			link.To.Endpoint = toEP
		}
		if link.From.Endpoint == "" {
			fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromNode, toNode, link.To.Tag, nil, link.To.ListenPort)
			if fromEP != "" {
				link.From.Endpoint = fromEP
			}
		}
		if link.From.Endpoint == "" && toEnd != nil && toEnd.Endpoint != "" && toEnd.Endpoint != toEP && toEnd.Endpoint != link.To.Endpoint {
			link.From.Endpoint = toEnd.Endpoint
		}
		if link.From.Endpoint != "" && link.From.PersistentKeepalive == 0 {
			link.From.PersistentKeepalive = 25
		}
	} else if fromNode.IsExternal && !link.IsManual() && !link.IsVirtual() {
		fromEP, _, _ := compiler.ResolvePeerEndpointWithTag(fromNode, toNode, link.To.Tag, nil, link.To.ListenPort)
		if fromEP != "" || link.To.Tag != "" {
			link.From.Endpoint = fromEP
		}
		if link.To.Endpoint == "" {
			toEP, _, _ := compiler.ResolvePeerEndpointWithTag(toNode, fromNode, link.From.Tag, nil, link.From.ListenPort)
			if toEP != "" {
				link.To.Endpoint = toEP
			}
		}
		if link.To.Endpoint == "" && fromEnd != nil && fromEnd.Endpoint != "" && fromEnd.Endpoint != fromEP && fromEnd.Endpoint != link.From.Endpoint {
			link.To.Endpoint = fromEnd.Endpoint
		}
		if link.To.Endpoint != "" && link.To.PersistentKeepalive == 0 {
			link.To.PersistentKeepalive = 25
		}
	}

	explicitObfuscatorDisable :=
		(fromEnd != nil && fromEnd.Obfuscator != "" && config.NormalizeObfuscatorRole(fromEnd.Obfuscator) == config.ObfuscatorNone) ||
			(toEnd != nil && toEnd.Obfuscator != "" && config.NormalizeObfuscatorRole(toEnd.Obfuscator) == config.ObfuscatorNone)
	if explicitObfuscatorDisable || link.IsManual() || link.IsVirtual() {
		link.From.Obfuscator = ""
		link.From.ObfuscatorParameters = nil
		link.To.Obfuscator = ""
		link.To.ObfuscatorParameters = nil
	} else if link.From.ObfuscatorEnabled() || link.To.ObfuscatorEnabled() {
		if err := m.prepareLinkObfuscator(cfg, link, fromNode, toNode, false); err != nil {
			return nil, err
		}
	}

	link.ModifiedAt = time.Now().UTC()
	if !link.IsManual() && !link.IsVirtual() {
		link.From.ResolvedEndpoint = compiler.ResolveLinkEndpoint(fromNode, toNode, &link.From, &link.To)
		link.To.ResolvedEndpoint = compiler.ResolveLinkEndpoint(toNode, fromNode, &link.To, &link.From)
	}
	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}

	linkCopy := *link
	return &linkCopy, nil
}

// DeleteLink removes a link between two nodes, optionally matching a specific interface
func (m *Manager) DeleteLink(node1Name, node2Name string, ifaces ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	from, to := node1Name, node2Name
	if strings.Compare(from, to) > 0 {
		from, to = to, from
	}

	matchIface := ""
	if len(ifaces) > 0 && ifaces[0] != "" {
		matchIface = strings.TrimSpace(ifaces[0])
	}

	cfg := m.store.Get()
	for _, n := range cfg.Nodes {
		if (n.Name == node1Name || n.Name == node2Name) && n.IsClient {
			return fmt.Errorf("cannot manually delete link for client node %s (delete the client node instead)", n.Name)
		}
	}
	newLinks := make([]config.Link, 0)
	found := false
	for _, l := range cfg.Links {
		if l.From.Name == from && l.To.Name == to {
			if matchIface != "" {
				if l.From.Interface == matchIface || l.To.Interface == matchIface {
					found = true
					continue
				}
			} else {
				found = true
				continue
			}
		}
		newLinks = append(newLinks, l)
	}

	if !found {
		return ErrLinkNotFound
	}

	cfg.Links = newLinks
	return m.store.Save(cfg)
}

func (m *Manager) findLinkIndexLocked(cfg *config.Config, node1Name, node2Name, matchIface string) int {
	from, to := node1Name, node2Name
	if strings.Compare(from, to) > 0 {
		from, to = to, from
	}
	for i, l := range cfg.Links {
		if (l.From.Name == from && l.To.Name == to) || (l.From.Name == to && l.To.Name == from) {
			if matchIface != "" {
				if l.From.Interface == matchIface || l.To.Interface == matchIface {
					return i
				}
			} else {
				return i
			}
		}
	}
	return -1
}

// RevealLinkPsk verifies the user password and returns the decrypted plaintext PSK for the link.
func (m *Manager) RevealLinkPsk(node1Name, node2Name, iface, password string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return "", errors.New("configuration not loaded")
	}

	valid, err := crypto.VerifyPassword(password, cfg.PasswordHash)
	if err != nil || !valid {
		return "", errors.New("invalid password")
	}

	if !m.vault.IsUnlocked() {
		dek, err := crypto.DecryptDEK(password, cfg.EncryptedDEK)
		if err != nil {
			return "", crypto.ErrVaultLocked
		}
		_ = m.unlockVaultAndNotify(dek)
		crypto.Memzero(dek)
	}

	idx := m.findLinkIndexLocked(cfg, node1Name, node2Name, iface)
	if idx == -1 {
		return "", ErrLinkNotFound
	}

	link := &cfg.Links[idx]
	rawPsk := link.Psk
	if rawPsk == "" {
		if link.From.Psk != "" {
			rawPsk = link.From.Psk
		} else if link.To.Psk != "" {
			rawPsk = link.To.Psk
		}
	}

	if rawPsk == "" {
		return "", nil
	}

	decrypted, err := m.vault.DecryptField(rawPsk)
	if err == nil {
		return decrypted, nil
	}
	return rawPsk, nil
}

func isClearPsk(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "__CLEAR__" || trimmed == "<clear>" || trimmed == "__NONE__" || trimmed == "<none>" || strings.EqualFold(trimmed, "none") || strings.EqualFold(trimmed, "clear")
}

func isGeneratePsk(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "__GENERATE__" || trimmed == "<generate>" || trimmed == "__AUTO__" || trimmed == "<auto>" || strings.EqualFold(trimmed, "generate") || strings.EqualFold(trimmed, "auto")
}

// ResetLinkPsk resets the link's PSK to a newly generated value or a custom provided value.
func (m *Manager) ResetLinkPsk(node1Name, node2Name, iface, customPsk string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return "", crypto.ErrVaultLocked
	}

	cfg := m.store.Get()
	if cfg == nil {
		return "", errors.New("configuration not loaded")
	}

	idx := m.findLinkIndexLocked(cfg, node1Name, node2Name, iface)
	if idx == -1 {
		return "", ErrLinkNotFound
	}

	link := &cfg.Links[idx]
	if link.IsManual() {
		return "", errors.New("cannot set WireGuard PSK on manual link")
	}

	trimmedCustom := strings.TrimSpace(customPsk)
	var plaintext string
	if isClearPsk(trimmedCustom) {
		link.Psk = ""
		link.From.Psk = ""
		link.To.Psk = ""
		link.ModifiedAt = time.Now().UTC()
		if err := m.store.Save(cfg); err != nil {
			return "", err
		}
		return "", nil
	} else if trimmedCustom != "" && !isGeneratePsk(trimmedCustom) {
		if err := crypto.ValidateWgKey(trimmedCustom); err != nil {
			return "", fmt.Errorf("invalid PSK: %w", err)
		}
		plaintext = trimmedCustom
	} else {
		gen, err := crypto.GenerateWgPsk()
		if err != nil {
			return "", fmt.Errorf("failed to generate PSK: %w", err)
		}
		plaintext = gen
	}

	encPsk, err := m.vault.EncryptField(plaintext)
	if err != nil {
		return "", fmt.Errorf("failed to encrypt PSK: %w", err)
	}

	link.Psk = encPsk
	link.From.Psk = encPsk
	link.To.Psk = encPsk
	link.ModifiedAt = time.Now().UTC()

	if err := m.store.Save(cfg); err != nil {
		return "", err
	}

	return plaintext, nil
}

// RevealLinkPrivateKey verifies the user password and returns the decrypted plaintext WireGuard private key for the specified endpoint.
func (m *Manager) RevealLinkPrivateKey(node1Name, node2Name, targetNode, iface, password string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return "", "", errors.New("configuration not loaded")
	}

	valid, err := crypto.VerifyPassword(password, cfg.PasswordHash)
	if err != nil || !valid {
		return "", "", errors.New("invalid password")
	}

	if !m.vault.IsUnlocked() {
		dek, err := crypto.DecryptDEK(password, cfg.EncryptedDEK)
		if err != nil {
			return "", "", crypto.ErrVaultLocked
		}
		_ = m.unlockVaultAndNotify(dek)
		crypto.Memzero(dek)
	}

	idx := m.findLinkIndexLocked(cfg, node1Name, node2Name, iface)
	if idx == -1 {
		return "", "", ErrLinkNotFound
	}

	link := &cfg.Links[idx]
	var targetEnd *config.LinkEnd
	if link.From.Name == targetNode {
		targetEnd = &link.From
	} else if link.To.Name == targetNode {
		targetEnd = &link.To
	} else {
		return "", "", fmt.Errorf("node %s does not belong to link between %s and %s", targetNode, node1Name, node2Name)
	}

	for _, n := range cfg.Nodes {
		if n.Name == targetNode && n.IsExternal {
			return "", "", errors.New("external nodes do not have private keys stored in easy42")
		}
	}

	if targetEnd.PrivateKey == "" {
		return "", "", errors.New("no private key configured for this endpoint")
	}

	dec, err := m.vault.DecryptField(targetEnd.PrivateKey)
	if err == nil {
		return dec, targetEnd.PublicKey, nil
	}
	return targetEnd.PrivateKey, targetEnd.PublicKey, nil
}

// ResetLinkPrivateKey resets the WireGuard private key for the specified endpoint to a newly generated keypair or a custom private key.
func (m *Manager) ResetLinkPrivateKey(node1Name, node2Name, targetNode, iface, customPrivateKey string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return "", "", crypto.ErrVaultLocked
	}

	cfg := m.store.Get()
	if cfg == nil {
		return "", "", errors.New("configuration not loaded")
	}

	idx := m.findLinkIndexLocked(cfg, node1Name, node2Name, iface)
	if idx == -1 {
		return "", "", ErrLinkNotFound
	}

	link := &cfg.Links[idx]
	if link.IsManual() {
		return "", "", errors.New("cannot set WireGuard private key on manual link")
	}

	var targetEnd *config.LinkEnd
	if link.From.Name == targetNode {
		targetEnd = &link.From
	} else if link.To.Name == targetNode {
		targetEnd = &link.To
	} else {
		return "", "", fmt.Errorf("node %s does not belong to link between %s and %s", targetNode, node1Name, node2Name)
	}

	for _, n := range cfg.Nodes {
		if n.Name == targetNode && n.IsExternal {
			return "", "", errors.New("cannot set private key for external node")
		}
	}

	trimmedCustom := strings.TrimSpace(customPrivateKey)
	var privPlaintext string
	var pubKey string

	if trimmedCustom != "" {
		if err := crypto.ValidateWgKey(trimmedCustom); err != nil {
			return "", "", fmt.Errorf("invalid WireGuard private key: %w", err)
		}
		derivedPub, err := crypto.GetWgPublicKey(trimmedCustom)
		if err != nil {
			return "", "", fmt.Errorf("failed to derive public key: %w", err)
		}
		privPlaintext = trimmedCustom
		pubKey = derivedPub
	} else {
		kp, err := crypto.GenerateWgKeyPair()
		if err != nil {
			return "", "", fmt.Errorf("failed to generate keypair: %w", err)
		}
		privPlaintext = kp.PrivateKey
		pubKey = kp.PublicKey
	}

	encPriv, err := m.vault.EncryptField(privPlaintext)
	if err != nil {
		return "", "", fmt.Errorf("failed to encrypt private key: %w", err)
	}

	targetEnd.PrivateKey = encPriv
	targetEnd.PublicKey = pubKey
	link.ModifiedAt = time.Now().UTC()

	if err := m.store.Save(cfg); err != nil {
		return "", "", err
	}

	return privPlaintext, pubKey, nil
}

// ProbeHost probes a remote node via SSH
func (m *Manager) ProbeHost(host string, excludeNode ...string) (*ssh.ProbeResult, error) {
	sshClient, _, err := m.pool.GetClient(host)
	if err != nil {
		return nil, err
	}

	exclude := ""
	if len(excludeNode) > 0 && excludeNode[0] != "" {
		exclude = excludeNode[0]
	} else {
		for _, n := range m.GetNodes() {
			if strings.EqualFold(n.Host, host) {
				exclude = n.Name
				break
			}
		}
	}

	nodes := m.GetNodes()
	if exclude != "" {
		var filtered []config.Node
		for _, n := range nodes {
			if n.Name != exclude {
				filtered = append(filtered, n)
			}
		}
		nodes = filtered
	}

	return ssh.ProbeHost(sshClient, host, nodes)
}

// RefreshNodeStatus refreshes a node's live status via SSH or Agent
func (m *Manager) RefreshNodeStatus(nodeName string) (*config.NodeStatus, error) {
	node := m.FindNode(nodeName)
	if node == nil {
		return nil, ErrNodeNotFound
	}

	if node.IsUnmanaged() {
		status := &config.NodeStatus{
			Name:      node.Name,
			Host:      "external",
			LastSeen:  time.Now(),
			Connected: true,
			Hostname:  node.Name,
		}
		m.mu.Lock()
		m.statuses[nodeName] = status
		m.mu.Unlock()
		return status, nil
	}

	if node.IsAgentMode() || (m.agentHub != nil && m.agentHub.IsConnected(nodeName)) {
		if m.agentHub != nil && m.agentHub.IsConnected(nodeName) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = m.agentHub.SendCommand(ctx, nodeName, &agentpb.CommandRequest{
				Command: &agentpb.CommandRequest_FlushCache{
					FlushCache: &agentpb.FlushCacheCmd{},
				},
			})
			cancel()
		}
		status := m.agentHub.NodeStatus(nodeName)
		status.Host = node.Host
		if !status.Connected {
			status.Error = "agent is disconnected"
		}
		m.mu.Lock()
		m.statuses[nodeName] = status
		m.mu.Unlock()
		return status, nil
	}

	status := &config.NodeStatus{
		Name:      node.Name,
		Host:      node.Host,
		LastSeen:  time.Now(),
		Connected: false,
	}

	sshClient, _, err := m.pool.GetClientWithTimeout(node.Host, 4*time.Second)
	if err != nil {
		status.Error = err.Error()
		m.mu.Lock()
		m.statuses[nodeName] = status
		m.mu.Unlock()
		return status, nil
	}

	status.Connected = true
	hostname, _ := ssh.RunCommand(sshClient, "hostname")
	status.Hostname = strings.TrimSpace(hostname)

	wgStatus, err := ssh.QueryWireGuardStatus(sshClient)
	if err == nil {
		status.WgInterfaces = wgStatus
	}

	m.mu.Lock()
	m.statuses[nodeName] = status
	m.mu.Unlock()

	return status, nil
}

// FlushFleetInterfaceCache triggers all connected agents to flush their interface cache and re-collect telemetry
func (m *Manager) FlushFleetInterfaceCache(ctx context.Context) {
	if m.agentHub == nil {
		return
	}
	m.mu.RLock()
	cfg := m.store.Get()
	var nodes []config.Node
	if cfg != nil {
		nodes = cfg.Nodes
	}
	m.mu.RUnlock()

	var wg sync.WaitGroup
	for _, n := range nodes {
		if n.IsUnmanaged() || !n.IsAgentMode() || !m.agentHub.IsConnected(n.Name) {
			continue
		}
		wg.Add(1)
		go func(nodeName string) {
			defer wg.Done()
			cmdCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			_, _ = m.agentHub.SendCommand(cmdCtx, nodeName, &agentpb.CommandRequest{
				Command: &agentpb.CommandRequest_FlushCache{
					FlushCache: &agentpb.FlushCacheCmd{},
				},
			})
		}(n.Name)
	}
	wg.Wait()
}

// RestartNodeWireGuardInterfaces restarts all WireGuard interfaces on a managed node
func (m *Manager) RestartNodeWireGuardInterfaces(nodeName string) (string, error) {
	node := m.FindNode(nodeName)
	if node == nil {
		return "", ErrNodeNotFound
	}
	if node.IsUnmanaged() {
		return "", fmt.Errorf("node %s is external and cannot be managed", nodeName)
	}

	if node.IsAgentMode() || (m.agentHub != nil && m.agentHub.IsConnected(nodeName)) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := m.agentHub.SendCommand(ctx, nodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_RestartService{
				RestartService: &agentpb.RestartServiceCmd{
					ServiceName: "wireguard",
				},
			},
		})
		if err != nil {
			return "", fmt.Errorf("agent restart WireGuard failed: %w", err)
		}
		if !resp.Success {
			return resp.Stdout, fmt.Errorf("failed to restart WireGuard: %s", resp.Stderr)
		}
		go func() {
			_, _ = m.RefreshNodeStatus(nodeName)
		}()
		return resp.Stdout, nil
	}

	if node.Host == "" {
		return "", fmt.Errorf("node %s has no host configured", nodeName)
	}

	sshClient, _, err := m.pool.GetClient(node.Host)
	if err != nil {
		return "", fmt.Errorf("failed to connect to host %s: %w", node.Host, err)
	}

	cmd := `sh -l -c '
for i in $( { for c in /etc/wireguard/*.conf; do [ -f "$c" ] && basename "$c" .conf; done; wg show interfaces 2>/dev/null | tr " " "\n"; } | sort -u ); do
  [ -n "$i" ] || continue
  wg-quick down "$i" 2>/dev/null || ip link del dev "$i" 2>/dev/null
  [ -f "/etc/wireguard/$i.conf" ] && wg-quick up "$i"
done
'`
	out, err := ssh.RunCommandWithTimeout(sshClient, cmd, 30*time.Second)
	if err != nil {
		return out, fmt.Errorf("failed to restart WireGuard interfaces: %w", err)
	}

	go func() {
		_, _ = m.RefreshNodeStatus(nodeName)
	}()

	return out, nil
}

// RestartNodeBird restarts the BIRD routing service on a managed node
func (m *Manager) RestartNodeBird(nodeName string) (string, error) {
	node := m.FindNode(nodeName)
	if node == nil {
		return "", ErrNodeNotFound
	}
	if node.IsUnmanaged() {
		return "", fmt.Errorf("node %s is external and cannot be managed", nodeName)
	}

	if node.IsAgentMode() || (m.agentHub != nil && m.agentHub.IsConnected(nodeName)) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := m.agentHub.SendCommand(ctx, nodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_RestartService{
				RestartService: &agentpb.RestartServiceCmd{
					ServiceName: "bird",
				},
			},
		})
		if err != nil {
			return "", fmt.Errorf("agent restart bird failed: %w", err)
		}
		if !resp.Success {
			return resp.Stdout, fmt.Errorf("failed to restart bird: %s", resp.Stderr)
		}
		return resp.Stdout, nil
	}

	if node.Host == "" {
		return "", fmt.Errorf("node %s has no host configured", nodeName)
	}

	sshClient, _, err := m.pool.GetClient(node.Host)
	if err != nil {
		return "", fmt.Errorf("failed to connect to host %s: %w", node.Host, err)
	}

	out, err := ssh.RunCommandWithTimeout(sshClient, "service bird restart", 20*time.Second)
	if err != nil {
		return out, fmt.Errorf("failed to restart bird: %w", err)
	}

	return out, nil
}

// RestartNodeInterface restarts a specific WireGuard interface on a managed node
func (m *Manager) RestartNodeInterface(nodeName string, iface string) (string, error) {
	if iface == "" {
		return "", fmt.Errorf("interface name is required")
	}
	if !config.IsValidInterfaceName(iface) {
		return "", fmt.Errorf("invalid interface name: %q", iface)
	}
	node := m.FindNode(nodeName)
	if node == nil {
		return "", ErrNodeNotFound
	}
	if node.IsUnmanaged() {
		return "", fmt.Errorf("node %s is external and cannot be managed", nodeName)
	}

	if node.IsAgentMode() || (m.agentHub != nil && m.agentHub.IsConnected(nodeName)) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := m.agentHub.SendCommand(ctx, nodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_ManageIface{
				ManageIface: &agentpb.ManageInterface{
					InterfaceName: iface,
					Action:        agentpb.ManageInterface_RESTART,
				},
			},
		})
		if err != nil {
			return "", fmt.Errorf("agent restart interface failed: %w", err)
		}
		if !resp.Success {
			return resp.Stdout, fmt.Errorf("failed to restart WireGuard interface %s: %s", iface, resp.Stderr)
		}
		go func() {
			_, _ = m.RefreshNodeStatus(nodeName)
		}()
		return resp.Stdout, nil
	}

	if node.Host == "" {
		return "", fmt.Errorf("node %s has no host configured", nodeName)
	}

	sshClient, _, err := m.pool.GetClient(node.Host)
	if err != nil {
		return "", fmt.Errorf("failed to connect to host %s: %w", node.Host, err)
	}

	cmd := fmt.Sprintf("sh -l -c 'wg-quick down %s 2>/dev/null || ip link del dev %s 2>/dev/null ; wg-quick up %s'", iface, iface, iface)
	out, err := ssh.RunCommandWithTimeout(sshClient, cmd, 20*time.Second)
	if err != nil {
		return out, fmt.Errorf("failed to restart WireGuard interface %s: %w", iface, err)
	}

	go func() {
		_, _ = m.RefreshNodeStatus(nodeName)
	}()

	return out, nil
}

// GetNodeStatuses returns cached node statuses, purging any stale entries for deleted nodes
func (m *Manager) GetNodeStatuses() map[string]config.NodeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	activeNodes := make(map[string]bool)
	if cfg != nil {
		for _, n := range cfg.Nodes {
			activeNodes[n.Name] = true
			if n.IsUnmanaged() {
				if _, ok := m.statuses[n.Name]; !ok {
					m.statuses[n.Name] = &config.NodeStatus{
						Name:      n.Name,
						Host:      "external",
						LastSeen:  time.Now(),
						Connected: true,
						Hostname:  n.Name,
					}
				}
				continue
			}
			if n.IsAgentMode() || m.agentHub.IsConnected(n.Name) {
				st := m.agentHub.NodeStatus(n.Name)
				st.Host = n.Host
				m.statuses[n.Name] = st
			} else if existing, ok := m.statuses[n.Name]; ok {
				existing.Connected = false
				m.statuses[n.Name] = existing
			}
		}
	}

	for k := range m.statuses {
		if !activeNodes[k] {
			delete(m.statuses, k)
		}
	}

	res := make(map[string]config.NodeStatus)
	for k, v := range m.statuses {
		res[k] = *v
	}
	return res
}

// cachedProbeConfigs returns the WireGuard config files already reported by
// connected agents. It never contacts the agents; it only reads the caches that
// are populated when agents push telemetry or when live state is collected.
func (m *Manager) cachedProbeConfigs(nodes []config.Node, targetMap map[string]bool, isPartial bool) map[string]map[string]agent.ProbeConfigFile {
	res := make(map[string]map[string]agent.ProbeConfigFile)
	if m.agentHub == nil {
		return res
	}
	for _, n := range nodes {
		if n.IsUnmanaged() {
			continue
		}
		if isPartial && !targetMap[n.Name] {
			continue
		}
		if !m.agentHub.IsConnected(n.Name) {
			continue
		}
		if configs := m.agentHub.GetProbeConfigs(n.Name); len(configs) > 0 {
			res[n.Name] = configs
		}
	}
	return res
}

// PlanSync computes the sync actions required to bring remote devices up to date.
// If nodeNames are provided, only changes for those target nodes are computed.
func (m *Manager) PlanSync(nodeNames ...string) ([]config.SyncAction, error) {
	return m.planSync("", true, nodeNames...)
}

// PlanSyncWithScope computes sync actions with a scope filter ("public", "full", or "")
func (m *Manager) PlanSyncWithScope(scope string, nodeNames ...string) ([]config.SyncAction, error) {
	return m.planSync(scope, true, nodeNames...)
}

// PlanSyncPreview is PlanSyncWithScope for read-only previews (e.g. the sync
// dialog). It never triggers an upstream artifact download: apps whose artifact
// is not cached yet are planned from the cached metadata alone, so opening the
// dialog stays fast. A subsequent execute resolves artifacts as usual.
func (m *Manager) PlanSyncPreview(scope string, nodeNames ...string) ([]config.SyncAction, error) {
	return m.planSync(scope, false, nodeNames...)
}

// planSync builds the sync plan. When allowArtifactFetch is false, planning may
// only read the local artifact cache and never contacts upstream servers.
func (m *Manager) planSync(scope string, allowArtifactFetch bool, nodeNames ...string) ([]config.SyncAction, error) {
	m.mu.RLock()
	isVaultUnlocked := m.vault.IsUnlocked()
	if strings.EqualFold(scope, "public") {
		isVaultUnlocked = false
	} else if strings.EqualFold(scope, "full") && !isVaultUnlocked {
		m.mu.RUnlock()
		return nil, crypto.ErrVaultLocked
	}

	cfg := m.store.Get()
	nodeMap := make(map[string]*config.Node)
	for i := range cfg.Nodes {
		nodeMap[cfg.Nodes[i].Name] = &cfg.Nodes[i]
	}
	nodes := make([]config.Node, len(cfg.Nodes))
	copy(nodes, cfg.Nodes)
	links := make([]config.Link, len(cfg.Links))
	copy(links, cfg.Links)
	m.mu.RUnlock()

	targetMap := make(map[string]bool)
	for _, name := range nodeNames {
		trimmed := strings.TrimSpace(name)
		if trimmed != "" {
			targetMap[trimmed] = true
		}
	}
	isPartial := len(targetMap) > 0

	currentState := m.stateStore.Get()
	actions := make([]config.SyncAction, 0)

	// The sync plan is computed from cached state (recorded device state plus data
	// already reported by connected agents). It never opens SSH sessions nor sends
	// commands to agents, so opening the sync dialog does not contact devices.
	// Live device data is collected by UpdateState (triggered by the "Update State
	// from Devices" / apply / force sync flows), which refreshes the cached state
	// used here.
	//
	// Note: apps with an upstream `artifact` are resolved through the local
	// artifact cache. A cache miss triggers an upstream download (GitHub releases
	// or the configured URL, not the node), which is why a preview can take a
	// moment the first time. Subsequent plans hit the cache and are instant.
	probedConfigsPerNode := m.cachedProbeConfigs(nodes, targetMap, isPartial)
	// Recorded interface state is used as a fallback to locate the live config
	// path when the full content is not cached.
	recordedIfacesPerNode := make(map[string]map[string]config.StateInterface)
	if currentState != nil {
		for name, stNode := range currentState.Nodes {
			if len(stNode.Interfaces) > 0 {
				recordedIfacesPerNode[name] = stNode.Interfaces
			}
		}
	}

	// 1. Detect unused/deleted wg42* interfaces on remote devices by running `wg`
	// WireGuard tasks require the vault to be unlocked to decrypt private keys and manage interfaces.
	if isVaultUnlocked {
		expectedIfacesPerNode := make(map[string]map[string]bool)
		manualIfacesPerNode := make(map[string]map[string]bool)
		for _, n := range nodes {
			expectedIfacesPerNode[n.Name] = make(map[string]bool)
			manualIfacesPerNode[n.Name] = make(map[string]bool)
		}
		for _, link := range links {
			if link.Disabled || link.IsVirtual() {
				continue
			}
			if link.IsManual() {
				manualIfacesPerNode[link.From.Name][link.From.Interface] = true
				manualIfacesPerNode[link.To.Name][link.To.Interface] = true
				continue
			}
			if em, ok := expectedIfacesPerNode[link.From.Name]; ok {
				em[link.From.Interface] = true
			}
			if em, ok := expectedIfacesPerNode[link.To.Name]; ok {
				em[link.To.Interface] = true
			}
		}

		var cleanActions []config.SyncAction

		// Detect interfaces that are no longer expected using cached data only:
		// - interfaces reported by connected agents (probe cache / telemetry)
		// - interfaces recorded in the state store
		// No SSH connections are opened here; live interface discovery happens
		// during UpdateState.
		for _, n := range nodes {
			if n.IsUnmanaged() {
				continue
			}
			if isPartial && !targetMap[n.Name] {
				continue
			}
			expected := expectedIfacesPerNode[n.Name]
			manualIfs := manualIfacesPerNode[n.Name]

			if m.agentHub != nil && m.agentHub.IsConnected(n.Name) {
				nodeStatus := m.agentHub.NodeStatus(n.Name)
				telemetry := m.agentHub.GetTelemetry(n.Name)

				candidateIfaces := make(map[string]string)
				for cfgIface, cfgFile := range probedConfigsPerNode[n.Name] {
					if strings.HasPrefix(cfgIface, "wg42") {
						targetFile := cfgFile.Path
						if targetFile == "" {
							targetFile = fmt.Sprintf("/etc/wireguard/%s.conf", cfgIface)
						}
						candidateIfaces[cfgIface] = targetFile
					}
				}
				for _, wgInfo := range nodeStatus.WgInterfaces {
					if strings.HasPrefix(wgInfo.Name, "wg42") {
						if _, exists := candidateIfaces[wgInfo.Name]; !exists {
							candidateIfaces[wgInfo.Name] = fmt.Sprintf("/etc/wireguard/%s.conf", wgInfo.Name)
						}
					}
				}
				if telemetry != nil {
					for _, iface := range telemetry.Interfaces {
						if strings.HasPrefix(iface.Name, "wg42") {
							if _, exists := candidateIfaces[iface.Name]; !exists {
								candidateIfaces[iface.Name] = fmt.Sprintf("/etc/wireguard/%s.conf", iface.Name)
							}
						}
					}
					for _, peer := range telemetry.WgPeers {
						if strings.HasPrefix(peer.InterfaceName, "wg42") {
							if _, exists := candidateIfaces[peer.InterfaceName]; !exists {
								candidateIfaces[peer.InterfaceName] = fmt.Sprintf("/etc/wireguard/%s.conf", peer.InterfaceName)
							}
						}
					}
				}

				for iface, targetFile := range candidateIfaces {
					if !expected[iface] && !manualIfs[iface] {
						cleanActions = append(cleanActions, config.SyncAction{
							NodeName:    n.Name,
							Host:        n.Host,
							Type:        config.ActionDeleteConfig,
							Interface:   iface,
							TargetFile:  targetFile,
							Command:     fmt.Sprintf("wg-quick down %s && rm -f %s", iface, targetFile),
							Description: fmt.Sprintf("Remove deleted interface %s on %s", iface, n.Name),
							FileContent: fmt.Sprintf("# Deleted interface %s is no longer in graph.\n# Action: wg-quick down %s && rm -f %s\n", iface, iface, targetFile),
							NeedsApply:  true,
							Status:      "pending",
							DiffStatus:  "delete",
						})
					}
				}
			}
		}

		// Also check stateStore for recorded interfaces that are no longer expected
		for _, n := range nodes {
			if n.IsUnmanaged() {
				continue
			}
			if isPartial && !targetMap[n.Name] {
				continue
			}
			expected := expectedIfacesPerNode[n.Name]
			manualIfs := manualIfacesPerNode[n.Name]
			if stNode, ok := currentState.Nodes[n.Name]; ok {
				for ifaceName := range stNode.Interfaces {
					if strings.HasPrefix(ifaceName, "wg42") && !expected[ifaceName] && !manualIfs[ifaceName] {
						alreadyAdded := false
						for _, ca := range cleanActions {
							if ca.NodeName == n.Name && ca.Interface == ifaceName {
								alreadyAdded = true
								break
							}
						}
						if !alreadyAdded {
							targetFile := fmt.Sprintf("/etc/wireguard/%s.conf", ifaceName)
							cleanActions = append(cleanActions, config.SyncAction{
								NodeName:    n.Name,
								Host:        n.Host,
								Type:        config.ActionDeleteConfig,
								Interface:   ifaceName,
								TargetFile:  targetFile,
								Command:     fmt.Sprintf("wg-quick down %s && rm -f %s", ifaceName, targetFile),
								Description: fmt.Sprintf("Remove deleted interface %s on %s", ifaceName, n.Name),
								FileContent: fmt.Sprintf("# Deleted interface %s is no longer in graph.\n# Action: wg-quick down %s && rm -f %s\n", ifaceName, ifaceName, targetFile),
								NeedsApply:  true,
								Status:      "pending",
								DiffStatus:  "delete",
							})
						}
					}
				}
			}
		}

		// Sort clean actions for determinism
		sort.Slice(cleanActions, func(i, j int) bool {
			if cleanActions[i].NodeName != cleanActions[j].NodeName {
				return cleanActions[i].NodeName < cleanActions[j].NodeName
			}
			return cleanActions[i].Interface < cleanActions[j].Interface
		})
		actions = append(actions, cleanActions...)
	}

	// 2. Active links configuration (WireGuard tunnels)
	// Skipped if vault is locked since WireGuard private keys cannot be decrypted.
	if isVaultUnlocked {
		for _, link := range links {
			if link.IsManual() || link.IsVirtual() || link.Disabled {
				continue
			}
			fromNode := nodeMap[link.From.Name]
			toNode := nodeMap[link.To.Name]
			if fromNode == nil || toNode == nil {
				continue
			}

			// 1. From node end (only if fromNode is managed)
			if !fromNode.IsUnmanaged() && (!isPartial || targetMap[fromNode.Name]) {
				fromConf, err := compiler.GenerateWgConfigContent(fromNode, toNode, &link.From, &link.To, m.vault, cfg, &link)
				if err == nil {
					targetFile := fmt.Sprintf("/etc/wireguard/%s.conf", link.From.Interface)
					desiredHash := config.HashConfig(compiler.NormalizeConfig(fromConf))

					needsApply := true
					status := "pending"
					diffStatus := "create"

					if stNode, ok := currentState.Nodes[fromNode.Name]; ok {
						if stIface, ok := stNode.Interfaces[link.From.Interface]; ok {
							if stIface.ConfigHash == desiredHash && stIface.Status != "down" {
								needsApply = false
								status = "synced"
								diffStatus = "synced"
							} else {
								diffStatus = "update"
							}
						}
					}

					diff := ""
					if diffStatus == "update" {
						if pMap, ok := probedConfigsPerNode[fromNode.Name]; ok {
							if pCfg, ok := pMap[link.From.Interface]; ok && pCfg.Content != "" {
								diff = generateSimpleDiff(pCfg.Content, fromConf)
							}
						}
					}
					if stIface, ok := recordedIfacesPerNode[fromNode.Name][link.From.Interface]; ok && stIface.TargetFile != "" {
						targetFile = stIface.TargetFile
					}
					actions = append(actions, config.SyncAction{
						NodeName:    fromNode.Name,
						Host:        fromNode.Host,
						Type:        config.ActionSyncConfig,
						Interface:   link.From.Interface,
						TargetFile:  targetFile,
						FileContent: fromConf,
						Diff:        diff,
						Description: fmt.Sprintf("Configure %s on %s (peer %s)", link.From.Interface, fromNode.Name, toNode.Name),
						NeedsApply:  needsApply,
						Status:      status,
						DiffStatus:  diffStatus,
					})
				}
			}

			// 2. To node end (only if toNode is managed)
			if !toNode.IsUnmanaged() && (!isPartial || targetMap[toNode.Name]) {
				toConf, err := compiler.GenerateWgConfigContent(toNode, fromNode, &link.To, &link.From, m.vault, cfg, &link)
				if err == nil {
					targetFile := fmt.Sprintf("/etc/wireguard/%s.conf", link.To.Interface)
					desiredHash := config.HashConfig(compiler.NormalizeConfig(toConf))

					needsApply := true
					status := "pending"
					diffStatus := "create"

					if stNode, ok := currentState.Nodes[toNode.Name]; ok {
						if stIface, ok := stNode.Interfaces[link.To.Interface]; ok {
							if stIface.ConfigHash == desiredHash && stIface.Status != "down" {
								needsApply = false
								status = "synced"
								diffStatus = "synced"
							} else {
								diffStatus = "update"
							}
						}
					}

					diff := ""
					if diffStatus == "update" {
						if pMap, ok := probedConfigsPerNode[toNode.Name]; ok {
							if pCfg, ok := pMap[link.To.Interface]; ok && pCfg.Content != "" {
								diff = generateSimpleDiff(pCfg.Content, toConf)
							}
						}
					}
					if stIface, ok := recordedIfacesPerNode[toNode.Name][link.To.Interface]; ok && stIface.TargetFile != "" {
						targetFile = stIface.TargetFile
					}

					actions = append(actions, config.SyncAction{
						NodeName:    toNode.Name,
						Host:        toNode.Host,
						Type:        config.ActionSyncConfig,
						Interface:   link.To.Interface,
						TargetFile:  targetFile,
						FileContent: toConf,
						Diff:        diff,
						Description: fmt.Sprintf("Configure %s on %s (peer %s)", link.To.Interface, toNode.Name, fromNode.Name),
						NeedsApply:  needsApply,
						Status:      status,
						DiffStatus:  diffStatus,
					})
				}
			}
		}
	}

	// 2b. WireGuard obfuscator services (agent mode only, full desired set per node)
	// This also garbage-collects services after an obfuscator is disabled or a link is removed.
	obfuscatorActions, err := m.planObfuscatorActions(cfg, nodes, targetMap, isPartial, currentState)
	if err != nil {
		return nil, err
	}
	actions = append(actions, obfuscatorActions...)

	// Build map of all policies and nodes for policy/ROA planning
	allPolicies := cfg.GetAllPolicies()
	policyMap := make(map[string]config.NetworkPolicy)
	for _, p := range allPolicies {
		policyMap[p.ID] = p
	}

	nodeByName := make(map[string]*config.Node)
	for i := range nodes {
		nodeByName[nodes[i].Name] = &nodes[i]
	}

	// 3. Node ROA & BIRD configurations
	for _, n := range nodes {
		if n.IsUnmanaged() {
			continue
		}
		if isPartial && !targetMap[n.Name] {
			continue
		}
		node := n

		// Skip BIRD & ROA config if the node doesn't have any non-virtual links in Easy42
		hasLink := false
		for _, l := range links {
			if l.Type != "virtual" && (l.From.Name == node.Name || l.To.Name == node.Name) {
				hasLink = true
				break
			}
		}
		if !hasLink {
			continue
		}

		// Determine policies used by links on this node
		usedPolicies := make(map[string]config.NetworkPolicy)
		for _, l := range links {
			if l.Disabled {
				continue
			}
			var localEnd *config.LinkEnd
			var remoteNode *config.Node
			if l.From.Name == node.Name {
				localEnd = &l.From
				remoteNode = nodeByName[l.To.Name]
			} else if l.To.Name == node.Name {
				localEnd = &l.To
				remoteNode = nodeByName[l.From.Name]
			} else {
				continue
			}
			isRemoteExternal := remoteNode != nil && remoteNode.IsExternal
			pID := localEnd.EffectivePolicy(isRemoteExternal)
			if pol, ok := policyMap[pID]; ok {
				usedPolicies[pID] = pol
			} else if isRemoteExternal {
				usedPolicies[config.PolicyDN42] = policyMap[config.PolicyDN42]
			} else {
				usedPolicies[config.PolicyDefault] = policyMap[config.PolicyDefault]
			}
		}

		var usedPolicyIDs []string
		for pID := range usedPolicies {
			usedPolicyIDs = append(usedPolicyIDs, pID)
		}
		sort.Strings(usedPolicyIDs)

		for _, pID := range usedPolicyIDs {
			pol := usedPolicies[pID]
			cleanID := compiler.SanitizeIdentifier(pol.ID)

			if strings.TrimSpace(pol.ROA4) != "" {
				targetFile := fmt.Sprintf("/etc/easy42_%s_roa4.conf", cleanID)
				content, _ := m.roaManager.GetROAContent(context.Background(), pol.ROA4, false)
				desiredHash := config.HashConfig(compiler.NormalizeConfig(content))

				needsApply := true
				status := "pending"
				diffStatus := "create"

				if stNode, ok := currentState.Nodes[node.Name]; ok && stNode.RoaConfigHashes != nil {
					if h, exists := stNode.RoaConfigHashes[targetFile]; exists && h != "" {
						if h == desiredHash {
							needsApply = false
							status = "synced"
							diffStatus = "synced"
						} else {
							diffStatus = "update"
						}
					}
				}

				actions = append(actions, config.SyncAction{
					NodeName:    node.Name,
					Host:        node.Host,
					Type:        config.ActionSyncRoaConfig,
					Interface:   cleanID + "_roa4",
					TargetFile:  targetFile,
					FileContent: content,
					Command:     "birdc configure",
					Description: fmt.Sprintf("Deploy ROA4 table (%s) for policy '%s' on %s", targetFile, pol.Name, node.Name),
					NeedsApply:  needsApply,
					Status:      status,
					DiffStatus:  diffStatus,
				})
			}

			if strings.TrimSpace(pol.ROA6) != "" {
				targetFile := fmt.Sprintf("/etc/easy42_%s_roa6.conf", cleanID)
				content, _ := m.roaManager.GetROAContent(context.Background(), pol.ROA6, false)
				desiredHash := config.HashConfig(compiler.NormalizeConfig(content))

				needsApply := true
				status := "pending"
				diffStatus := "create"

				if stNode, ok := currentState.Nodes[node.Name]; ok && stNode.RoaConfigHashes != nil {
					if h, exists := stNode.RoaConfigHashes[targetFile]; exists && h != "" {
						if h == desiredHash {
							needsApply = false
							status = "synced"
							diffStatus = "synced"
						} else {
							diffStatus = "update"
						}
					}
				}

				actions = append(actions, config.SyncAction{
					NodeName:    node.Name,
					Host:        node.Host,
					Type:        config.ActionSyncRoaConfig,
					Interface:   cleanID + "_roa6",
					TargetFile:  targetFile,
					FileContent: content,
					Command:     "birdc configure",
					Description: fmt.Sprintf("Deploy ROA6 table (%s) for policy '%s' on %s", targetFile, pol.Name, node.Name),
					NeedsApply:  needsApply,
					Status:      status,
					DiffStatus:  diffStatus,
				})
			}
		}

		birdConf, err := compiler.GenerateBirdConfig(&node, nodes, links, &cfg.NetworkSettings, cfg.NetworkPolicies, cfg.Templates)
		if err != nil {
			continue
		}

		targetFile := compiler.DefaultBirdConfigPath
		desiredHash := config.HashConfig(compiler.NormalizeConfig(birdConf))

		needsApply := true
		status := "pending"
		diffStatus := "create"

		if stNode, ok := currentState.Nodes[node.Name]; ok {
			if stNode.BirdConfigHash != "" {
				if stNode.BirdConfigHash == desiredHash {
					needsApply = false
					status = "synced"
					diffStatus = "synced"
				} else {
					diffStatus = "update"
				}
			}
		}

		actions = append(actions, config.SyncAction{
			NodeName:    node.Name,
			Host:        node.Host,
			Type:        config.ActionSyncBirdConfig,
			Interface:   "bird",
			TargetFile:  targetFile,
			FileContent: birdConf,
			Command:     "birdc configure",
			Description: fmt.Sprintf("Configure BIRD routing (%s) on %s", targetFile, node.Name),
			NeedsApply:  needsApply,
			Status:      status,
			DiffStatus:  diffStatus,
		})
	}

	// 4. Node nftables configurations
	for _, n := range nodes {
		if n.IsUnmanaged() {
			continue
		}
		if isPartial && !targetMap[n.Name] {
			continue
		}
		node := n
		nftConf, err := compiler.GenerateNftablesConfig(&node, nodes, links, &cfg.NetworkSettings, cfg.NetworkPolicies, cfg.Templates)
		if err != nil {
			continue
		}

		targetFile := compiler.DefaultNftablesConfigPath
		desiredHash := config.HashConfig(compiler.NormalizeConfig(nftConf))

		needsApply := true
		status := "pending"
		diffStatus := "create"

		if stNode, ok := currentState.Nodes[node.Name]; ok {
			if stNode.NftablesConfigHash != "" {
				if stNode.NftablesConfigHash == desiredHash {
					needsApply = false
					status = "synced"
					diffStatus = "synced"
				} else {
					diffStatus = "update"
				}
			}
		}

		actions = append(actions, config.SyncAction{
			NodeName:    node.Name,
			Host:        node.Host,
			Type:        config.ActionSyncNftablesConfig,
			Interface:   "nftables",
			TargetFile:  targetFile,
			FileContent: nftConf,
			Command:     targetFile,
			Description: fmt.Sprintf("Configure nftables firewall (%s) on %s", targetFile, node.Name),
			NeedsApply:  needsApply,
			Status:      status,
			DiffStatus:  diffStatus,
		})
	}

	// 5. Node /etc/hosts configuration
	for _, n := range nodes {
		if n.IsUnmanaged() {
			continue
		}
		if isPartial && !targetMap[n.Name] {
			continue
		}
		if !n.UpdateHosts || !n.IsAgentMode() {
			continue
		}
		node := n
		hostsBlock, expectedHostsHash := m.ExpectedHostsBlockForNode(node.Name)

		needsApply := true
		status := "pending"
		diffStatus := "create"

		appliedHash := ""
		if stNode, ok := currentState.Nodes[node.Name]; ok && stNode.HostsConfigHash != "" {
			appliedHash = stNode.HostsConfigHash
		}

		liveHash := ""
		if m.agentHub != nil && m.agentHub.IsConnected(node.Name) {
			liveHash = m.agentHub.GetHostsHash(node.Name)
			if liveHash == "" {
				if t := m.agentHub.GetTelemetry(node.Name); t != nil {
					liveHash = t.HostsHash
				}
			}
		}

		if appliedHash != "" || liveHash != "" {
			diffStatus = "update"
		}

		if appliedHash == expectedHostsHash {
			if liveHash == "" || liveHash == expectedHostsHash {
				needsApply = false
				status = "synced"
				diffStatus = "synced"
			} else {
				diffStatus = "update"
			}
		}

		actions = append(actions, config.SyncAction{
			NodeName:    node.Name,
			Host:        node.Host,
			Type:        config.ActionSyncHosts,
			Interface:   "hosts",
			TargetFile:  "/etc/hosts",
			FileContent: hostsBlock,
			Description: fmt.Sprintf("Update cluster hosts mapping (/etc/hosts) on %s", node.Name),
			NeedsApply:  needsApply,
			Status:      status,
			DiffStatus:  diffStatus,
		})
	}

	// 5b. Node SSH key files (/root/.ssh/known_hosts & authorized_keys)
	for _, n := range nodes {
		if n.IsUnmanaged() {
			continue
		}
		if isPartial && !targetMap[n.Name] {
			continue
		}
		actions = m.planSSHKeyActions(n, currentState, actions)
	}

	// 6. Node Apps configuration
	for _, n := range nodes {
		if n.IsUnmanaged() {
			continue
		}
		if isPartial && !targetMap[n.Name] {
			continue
		}
		if m.agentHub != nil && m.agentHub.IsAppsDisabled(n.Name) {
			continue
		}
		// Apps can only be deployed and managed through the node agent. Nodes
		// without an agent (SSH mode) do not support app tasks, so they must not
		// show up as pending changes in the sync plan.
		if !n.IsAgentMode() {
			continue
		}
		node := n

		osInfo := ""
		reportedInitSystem := ""
		if m.agentHub != nil {
			osInfo = strings.ToLower(m.agentHub.GetOSInfo(node.Name))
			reportedInitSystem = m.agentHub.GetInitSystem(node.Name)
		}
		initSystem := apps.DetectInitSystem(reportedInitSystem, osInfo)

		desiredSpecs, err := m.BuildAppSpecsForNodeWithOptions(node.Name, allowArtifactFetch)
		if err != nil {
			continue
		}

		desiredMap := make(map[string]*agentpb.AppSpec)
		for _, spec := range desiredSpecs {
			desiredMap[spec.Name] = spec
		}

		// Live data observed on the device: hashes/files probed from the agent and
		// app statuses reported in telemetry. These are used to detect real drift
		// (e.g. an app modified or removed outside Easy42). The hub caches are
		// persisted in SQLite, so they are still available after a restart.
		liveAppHashes := make(map[string]string)
		hubAppEnabled := make(map[string]bool)
		hubAppEnabledKnown := make(map[string]bool)
		if m.agentHub != nil {
			for k, v := range m.agentHub.GetAppHashes(node.Name) {
				liveAppHashes[k] = v
			}
			for k, v := range m.agentHub.GetAppEnabledMap(node.Name) {
				hubAppEnabled[k] = v
				hubAppEnabledKnown[k] = true
			}
		}

		// Recorded state: what Easy42 last applied to the node. The hub caches are
		// persisted in SQLite, so they survive restarts; the state store is kept
		// as a secondary source for nodes whose hub cache was cleared.
		recordedAppHashes := make(map[string]string)
		recordedAppEnabled := make(map[string]bool)
		recordedAppEnabledKnown := make(map[string]bool)
		if stNode, ok := currentState.Nodes[node.Name]; ok {
			for k, v := range stNode.AppConfigHashes {
				recordedAppHashes[k] = v
			}
			for k, v := range stNode.AppEnabled {
				recordedAppEnabled[k] = v
				recordedAppEnabledKnown[k] = true
			}
		}
		for k, v := range liveAppHashes {
			recordedAppHashes[k] = v
		}
		for k, v := range hubAppEnabled {
			recordedAppEnabled[k] = v
			recordedAppEnabledKnown[k] = true
		}

		deployedHashes := make(map[string]string)
		for k, v := range recordedAppHashes {
			deployedHashes[k] = v
		}
		for k, v := range liveAppHashes {
			deployedHashes[k] = v
		}
		// Also consider live app statuses reported by the agent. This ensures a
		// deleted app is garbage collected even if its hash was not cached, and
		// lets us infer the enabled state of apps deployed before it was tracked.
		// The status map is persisted in SQLite, so it is available right after
		// a restart even before the agent reconnects.
		liveStatuses := m.GetNodeAppsStatusMap(node.Name)
		for name := range liveStatuses {
			if _, exists := deployedHashes[name]; !exists {
				deployedHashes[name] = ""
			}
		}

		deployedAppFiles := make(map[string]agent.ProbeConfigFile)
		if m.agentHub != nil {
			for k, v := range m.agentHub.GetAppFiles(node.Name) {
				deployedAppFiles[k] = v
			}
		}

		for _, spec := range desiredSpecs {
			desiredHash := apps.ComputeAppSpecFilesHash(spec)
			spec.Sha256Hash = desiredHash

			currentHash := deployedHashes[spec.Name]

			// The enabled/disabled state is not part of the deployed file contents,
			// so it must be tracked separately. Otherwise toggling an app would not
			// produce a sync action and the agent would never stop/start it.
			// Script apps are standalone executable scripts without a background daemon service,
			// so they do not participate in daemon enable/disable tracking.
			enabledDrift := false
			if spec.AppType != agentpb.AppType_SCRIPT && m.agentHub != nil {
				if hubAppEnabledKnown[spec.Name] {
					// Applied enabled state, persisted in SQLite across restarts.
					enabledDrift = hubAppEnabled[spec.Name] != spec.Enabled
				} else if recordedAppEnabledKnown[spec.Name] {
					// Persisted across restarts in the state store.
					enabledDrift = recordedAppEnabled[spec.Name] != spec.Enabled
				} else if currentHash != "" && (m.agentHub.IsConnected(node.Name) || len(liveStatuses) > 0) {
					// Apps deployed before enabled-state tracking existed have no
					// recorded value. Infer it from the live status when the node is
					// actually reporting, otherwise assume they were running (the
					// historical default). Never infer from stale/offline data.
					recordedEnabled := true
					if st, ok := liveStatuses[spec.Name]; ok {
						switch st.State {
						case "running", "starting":
							recordedEnabled = true
						case "stopped", "failed":
							recordedEnabled = false
						}
					}
					enabledDrift = recordedEnabled != spec.Enabled
				}
			}

			mainTargetFile := fmt.Sprintf("/etc/systemd/system/ezapp-%s.service", spec.Name)
			envTargetFile := fmt.Sprintf("/etc/systemd/system/ezapp-%s.env", spec.Name)
			applyCmd := fmt.Sprintf("systemctl restart ezapp-%s", spec.Name)
			mainDesc := fmt.Sprintf("Deploy app '%s' service unit on %s", spec.Name, node.Name)

			if spec.AppType == agentpb.AppType_DOCKER_COMPOSE {
				mainTargetFile = fmt.Sprintf("/etc/ezappc/ezapp-%s/compose.yaml", spec.Name)
				envTargetFile = fmt.Sprintf("/etc/ezappc/ezapp-%s/.env", spec.Name)
				// Display-only hint: the node agent auto-detects the installed
				// container runtime (docker, podman, or nerdctl) at apply time.
				applyCmd = "(docker|podman|nerdctl) compose up -d"
				mainDesc = fmt.Sprintf("Deploy app '%s' compose file on %s", spec.Name, node.Name)
			} else if spec.AppType == agentpb.AppType_CRON {
				mainTargetFile = fmt.Sprintf("crontab:ezapp-%s", spec.Name)
				envTargetFile = ""
				applyCmd = "crontab"
				mainDesc = fmt.Sprintf("Deploy app '%s' cron job on %s", spec.Name, node.Name)
			} else if spec.AppType == agentpb.AppType_SCRIPT {
				mainTargetFile = fmt.Sprintf("/etc/ezscript/%s", spec.Name)
				envTargetFile = ""
				applyCmd = ""
				mainDesc = fmt.Sprintf("Deploy script '%s' on %s", spec.Name, node.Name)
			} else if initSystem == apps.InitSystemProcd {
				mainTargetFile = fmt.Sprintf("/etc/init.d/ezapp-%s", spec.Name)
				envTargetFile = ""
				applyCmd = fmt.Sprintf("/etc/init.d/ezapp-%s restart", spec.Name)
				mainDesc = fmt.Sprintf("Deploy app '%s' init script on %s", spec.Name, node.Name)
			} else if initSystem == apps.InitSystemOpenRC {
				mainTargetFile = fmt.Sprintf("/etc/init.d/ezapp-%s", spec.Name)
				envTargetFile = fmt.Sprintf("/etc/conf.d/ezapp-%s", spec.Name)
				applyCmd = fmt.Sprintf("rc-service ezapp-%s restart", spec.Name)
				mainDesc = fmt.Sprintf("Deploy app '%s' init script on %s", spec.Name, node.Name)
			}

			// 1. Service unit / main content file
			mainNeedsApply := true
			mainStatus := "pending"
			mainDiffStatus := "create"
			mainDiff := ""

			// Artifact contents are deployed as part of the app sync, but they
			// are not part of the service/config file hash reported by the
			// agent. Compare the artifact fingerprint against the last synced
			// value so refreshing an upstream "latest" artifact (even when the
			// version label stays the same) produces a pending app action.
			desiredArtifactHash := apps.ComputeAppArtifactHash(spec)
			recordedArtifactHash := ""
			if stNode, ok := currentState.Nodes[node.Name]; ok && stNode.AppArtifactHashes != nil {
				recordedArtifactHash = stNode.AppArtifactHashes[spec.Name]
			}
			appAlreadyDeployed := currentHash != ""
			if !appAlreadyDeployed {
				_, appAlreadyDeployed = deployedAppFiles[mainTargetFile]
			}
			artifactDrift := desiredArtifactHash != "" && desiredArtifactHash != recordedArtifactHash &&
				(appAlreadyDeployed || recordedArtifactHash != "")

			// Live drift: the device was actually observed (probed files or live
			// status) and its content no longer matches what Easy42 recorded as
			// applied. Only real drift is reported as pending; missing cached data
			// (e.g. right after a server restart) is not drift.
			//
			// The per-file comparison uses the recorded state as the baseline:
			// a probed file is only "drifted" when the recorded state knows the
			// app was deployed and the recorded aggregate hash differs from the
			// desired one. A probed file that differs while the recorded hash
			// still matches the desired hash is just a stale probe.
			recordedHash, hasRecorded := recordedAppHashes[spec.Name]
			recordedMatch := hasRecorded && (recordedHash == desiredHash ||
				(spec.AppType == agentpb.AppType_SCRIPT && recordedHash == apps.HashSingleContent(spec.MainContent)))

			liveMainDiff := ""
			liveDrift := false
			if curF, ok := deployedAppFiles[mainTargetFile]; ok {
				var curHash, desHash string
				if spec.AppType == agentpb.AppType_SCRIPT {
					curHash = apps.HashSingleContent(curF.Content)
					desHash = apps.HashSingleContent(spec.MainContent)
				} else {
					curHash = config.HashConfig(compiler.NormalizeConfig(curF.Content))
					desHash = config.HashConfig(compiler.NormalizeConfig(spec.MainContent))
				}
				if curHash != desHash && !recordedMatch {
					liveDrift = true
					liveMainDiff = generateSimpleDiff(curF.Content, spec.MainContent)
				}
			} else if liveHash, ok := liveAppHashes[spec.Name]; ok && liveHash != "" {
				if liveHash != desiredHash && !recordedMatch &&
					!(spec.AppType == agentpb.AppType_SCRIPT && liveHash == apps.HashSingleContent(spec.MainContent)) {
					liveDrift = true
				}
			}

			switch {
			case liveDrift:
				mainDiffStatus = "update"
				mainDiff = liveMainDiff
			case recordedMatch:
				mainNeedsApply = false
				mainStatus = "synced"
				mainDiffStatus = "synced"
			case hasRecorded:
				// Recorded as applied, but the desired definition changed since.
				mainDiffStatus = "update"
			default:
				// Never deployed through Easy42 (or deployed before state tracking
				// existed): treat as a new deployment.
				mainDiffStatus = "create"
			}

			if enabledDrift {
				mainNeedsApply = true
				mainStatus = "pending"
				if mainDiffStatus == "synced" {
					mainDiffStatus = "update"
				}
			}

			if artifactDrift {
				mainNeedsApply = true
				mainStatus = "pending"
				if mainDiffStatus == "synced" {
					mainDiffStatus = "update"
				}
				artifactDiff := formatAppArtifactDiff(spec.Name, recordedArtifactHash, desiredArtifactHash)
				if mainDiff == "" {
					mainDiff = artifactDiff
				} else {
					mainDiff += "\n" + artifactDiff
				}
			}

			actions = append(actions, config.SyncAction{
				NodeName:    node.Name,
				Host:        node.Host,
				Type:        config.ActionSyncApp,
				Interface:   spec.Name,
				TargetFile:  mainTargetFile,
				FileContent: spec.MainContent,
				Diff:        mainDiff,
				Command:     applyCmd,
				Description: mainDesc,
				NeedsApply:  mainNeedsApply,
				Status:      mainStatus,
				DiffStatus:  mainDiffStatus,
			})

			// 2. Environment file (when applicable)
			if envTargetFile != "" {
				envNeedsApply := true
				envStatus := "pending"
				envDiffStatus := "create"
				envDiff := ""

				if recordedMatch {
					// The recorded aggregate hash matches the desired state: the app
					// (including its env file) is already deployed. A probed file that
					// differs is a stale probe, not drift.
					envNeedsApply = false
					envStatus = "synced"
					envDiffStatus = "synced"
				} else if curF, ok := deployedAppFiles[envTargetFile]; ok {
					curHash := config.HashConfig(compiler.NormalizeConfig(curF.Content))
					desHash := config.HashConfig(compiler.NormalizeConfig(spec.EnvContent))
					if curHash == desHash {
						envNeedsApply = false
						envStatus = "synced"
						envDiffStatus = "synced"
					} else {
						envDiffStatus = "update"
						envDiff = generateSimpleDiff(curF.Content, spec.EnvContent)
					}
				} else if recordedMatch {
					envNeedsApply = false
					envStatus = "synced"
					envDiffStatus = "synced"
				} else if hasRecorded {
					envDiffStatus = "update"
				}

				actions = append(actions, config.SyncAction{
					NodeName:    node.Name,
					Host:        node.Host,
					Type:        config.ActionSyncApp,
					Interface:   spec.Name,
					TargetFile:  envTargetFile,
					FileContent: spec.EnvContent,
					Diff:        envDiff,
					Description: fmt.Sprintf("Deploy app '%s' environment file on %s", spec.Name, node.Name),
					NeedsApply:  envNeedsApply,
					Status:      envStatus,
					DiffStatus:  envDiffStatus,
				})
			}

			// 3. Auxiliary config files
			desiredAuxFiles := make(map[string]bool)
			for _, f := range spec.ConfigFiles {
				if f == nil {
					continue
				}
				auxTargetFile := fmt.Sprintf("/etc/ezapp/%s/%s", spec.Name, f.Path)
				if spec.AppType == agentpb.AppType_DOCKER_COMPOSE {
					auxTargetFile = fmt.Sprintf("/etc/ezappc/ezapp-%s/%s", spec.Name, f.Path)
				}
				desiredAuxFiles[auxTargetFile] = true
				auxContent := string(f.Content)
				auxNeedsApply := true
				auxStatus := "pending"
				auxDiffStatus := "create"
				auxDiff := ""

				if recordedMatch {
					// Recorded as applied: a differing probed file is a stale probe.
					auxNeedsApply = false
					auxStatus = "synced"
					auxDiffStatus = "synced"
				} else if curF, ok := deployedAppFiles[auxTargetFile]; ok {
					curHash := config.HashConfig(compiler.NormalizeConfig(curF.Content))
					desHash := config.HashConfig(compiler.NormalizeConfig(auxContent))
					if curHash == desHash {
						auxNeedsApply = false
						auxStatus = "synced"
						auxDiffStatus = "synced"
					} else {
						auxDiffStatus = "update"
						auxDiff = generateSimpleDiff(curF.Content, auxContent)
					}
				} else if recordedMatch {
					auxNeedsApply = false
					auxStatus = "synced"
					auxDiffStatus = "synced"
				} else if hasRecorded {
					auxDiffStatus = "update"
				}

				actions = append(actions, config.SyncAction{
					NodeName:    node.Name,
					Host:        node.Host,
					Type:        config.ActionSyncApp,
					Interface:   spec.Name,
					TargetFile:  auxTargetFile,
					FileContent: auxContent,
					Diff:        auxDiff,
					Description: fmt.Sprintf("Deploy app '%s' config file '%s' on %s", spec.Name, f.Path, node.Name),
					NeedsApply:  auxNeedsApply,
					Status:      auxStatus,
					DiffStatus:  auxDiffStatus,
				})
			}

			// 4. Check for orphaned auxiliary config files previously deployed for this app
			auxDirPrefix := fmt.Sprintf("/etc/ezapp/%s/", spec.Name)
			if spec.AppType == agentpb.AppType_DOCKER_COMPOSE {
				auxDirPrefix = fmt.Sprintf("/etc/ezappc/ezapp-%s/", spec.Name)
			}
			var orphanedAuxFiles []string
			for deployedFilePath := range deployedAppFiles {
				if strings.HasPrefix(deployedFilePath, auxDirPrefix) {
					rel := strings.TrimPrefix(deployedFilePath, auxDirPrefix)
					if spec.AppType == agentpb.AppType_DOCKER_COMPOSE && (rel == "compose.yaml" || rel == ".env") {
						continue
					}
					if !desiredAuxFiles[deployedFilePath] {
						orphanedAuxFiles = append(orphanedAuxFiles, deployedFilePath)
					}
				}
			}
			sort.Strings(orphanedAuxFiles)

			for _, orphanedPath := range orphanedAuxFiles {
				curF := deployedAppFiles[orphanedPath]
				rel := strings.TrimPrefix(orphanedPath, auxDirPrefix)
				actions = append(actions, config.SyncAction{
					NodeName:    node.Name,
					Host:        node.Host,
					Type:        config.ActionDeleteApp,
					Interface:   spec.Name,
					TargetFile:  orphanedPath,
					Diff:        generateSimpleDiff(curF.Content, ""),
					Description: fmt.Sprintf("Remove orphaned app '%s' config file '%s' from %s", spec.Name, rel, node.Name),
					NeedsApply:  true,
					Status:      "pending",
					DiffStatus:  "delete",
				})
			}
		}

		var orphanedAppNames []string
		for appName := range deployedHashes {
			if _, isDesired := desiredMap[appName]; !isDesired {
				orphanedAppNames = append(orphanedAppNames, appName)
			}
		}
		sort.Strings(orphanedAppNames)

		for _, appName := range orphanedAppNames {
			targetFile := fmt.Sprintf("/etc/systemd/system/ezapp-%s.service", appName)
			desc := fmt.Sprintf("Remove unassigned app '%s' service unit from %s", appName, node.Name)
			liveType := ""
			if st, ok := liveStatuses[appName]; ok {
				liveType = st.AppType
			}
			// Script apps never have a systemd unit: their only artifact is
			// /etc/ezscript/<name>. Checking the live app type also covers the
			// window where the app sync already removed the file but a stale
			// status/hash is still reported (a ".service" target would then
			// never converge). The probe is preferred because it names the
			// exact file that is still on disk.
			_, scriptOnDisk := deployedAppFiles[fmt.Sprintf("/etc/ezscript/%s", appName)]
			if scriptOnDisk || liveType == "script" {
				targetFile = fmt.Sprintf("/etc/ezscript/%s", appName)
				desc = fmt.Sprintf("Remove unassigned script '%s' from %s", appName, node.Name)
			}
			actions = append(actions, config.SyncAction{
				NodeName:    node.Name,
				Host:        node.Host,
				Type:        config.ActionDeleteApp,
				Interface:   appName,
				TargetFile:  targetFile,
				Description: desc,
				NeedsApply:  true,
				Status:      "pending",
				DiffStatus:  "delete",
			})
		}
	}

	// Sort actions: pending (NeedsApply == true) first, then synced.
	// Within each group, order by actionPriority (clean/delete -> wireguard -> bird), then NodeName, Interface, and TargetFile
	sort.Slice(actions, func(i, j int) bool {
		if actions[i].NeedsApply != actions[j].NeedsApply {
			return actions[i].NeedsApply // true comes before false
		}
		pI := actionPriority(actions[i].Type)
		pJ := actionPriority(actions[j].Type)
		if pI != pJ {
			return pI < pJ
		}
		if actions[i].NodeName != actions[j].NodeName {
			return actions[i].NodeName < actions[j].NodeName
		}
		if actions[i].Interface != actions[j].Interface {
			return actions[i].Interface < actions[j].Interface
		}
		return actions[i].TargetFile < actions[j].TargetFile
	})

	if actions == nil {
		actions = []config.SyncAction{}
	}
	return actions, nil
}

// ExecuteSync executes planned actions across nodes
func (m *Manager) ExecuteSync(force ...bool) ([]config.SyncResult, error) {
	isForce := len(force) > 0 && force[0]
	return m.ExecuteSyncNodes(isForce)
}

// ExecuteSyncNodes executes planned actions across specified nodes (or all nodes if none specified)
func (m *Manager) ExecuteSyncNodes(isForce bool, nodeNames ...string) ([]config.SyncResult, error) {
	return m.ExecuteSyncNodesWithScope(isForce, "", nodeNames...)
}

// ExecuteSyncNodesWithScope executes planned actions across specified nodes with a scope filter.
// Live device state is refreshed first so the plan is computed against accurate
// data (the cached plan shown in the UI never contacts devices).
func (m *Manager) ExecuteSyncNodesWithScope(isForce bool, scope string, nodeNames ...string) ([]config.SyncResult, error) {
	if _, _, err := m.UpdateState(nodeNames...); err != nil && err != crypto.ErrVaultLocked {
		return nil, err
	}

	actions, err := m.PlanSyncWithScope(scope, nodeNames...)
	if err != nil {
		return nil, err
	}

	var actionsToRun []config.SyncAction
	for _, act := range actions {
		if isForce || act.NeedsApply {
			actionsToRun = append(actionsToRun, act)
		}
	}

	if len(actionsToRun) == 0 {
		return []config.SyncResult{}, nil
	}

	results := make([]config.SyncResult, 0)
	for _, act := range actionsToRun {
		start := time.Now()
		res := config.SyncResult{
			NodeName: act.NodeName,
			Action:   act.Description,
		}

		node := m.FindNode(act.NodeName)
		if node != nil && (node.IsAgentMode() || (m.agentHub != nil && m.agentHub.IsConnected(act.NodeName))) {
			m.executeAgentSyncAction(act, &res)
			res.Duration = float64(time.Since(start).Milliseconds())
			results = append(results, res)
			continue
		}

		sshClient, sftpClient, err := m.pool.GetClient(act.Host)
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("SSH connect failed: %v", err)
			res.Duration = float64(time.Since(start).Milliseconds())
			results = append(results, res)
			continue
		}

		// Handle deleted interface cleanup
		if act.Type == config.ActionDeleteConfig || act.Type == config.ActionDownInterface {
			if err := ssh.CleanWireGuardInterface(sshClient, sftpClient, act.Interface); err != nil {
				res.Success = false
				res.Error = fmt.Sprintf("Failed to clean interface %s: %v", act.Interface, err)
			} else {
				res.Success = true
				_ = m.stateStore.RemoveInterface(act.NodeName, act.Interface)
			}
			res.Duration = float64(time.Since(start).Milliseconds())
			results = append(results, res)
			continue
		}

		// Check current remote file
		currentContent, _ := ssh.ReadRemoteFile(sftpClient, act.TargetFile)
		needsUpdate := isForce || compiler.NeedsUpdate(currentContent, act.FileContent)

		// Handle ROA configuration update
		if act.Type == config.ActionSyncRoaConfig {
			if needsUpdate {
				if err := ssh.AtomicWriteFile(sftpClient, act.TargetFile, []byte(act.FileContent), 0644); err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to write ROA config (%s): %v", act.TargetFile, err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}

				// Apply BIRD configuration on remote device
				cmd := act.Command
				if cmd == "" {
					cmd = "birdc configure"
				}
				out, err := ssh.RunCommand(sshClient, cmd)
				res.Output = strings.TrimSpace(out)
				if err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to apply BIRD config after ROA update (%s): %v", cmd, err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}
			}

			res.Success = true
			res.Duration = float64(time.Since(start).Milliseconds())
			results = append(results, res)

			// Record successful application in stateStore
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateRoaState(act.NodeName, act.Host, act.TargetFile, hash, time.Now())
			continue
		}

		// Handle BIRD configuration update
		if act.Type == config.ActionSyncBirdConfig {
			dynamicConfigChanged := false
			if node != nil && node.EnableDynamicBirdConfig {
				var err error
				dynamicConfigChanged, err = m.ensureDynamicBirdConfigSSH(sftpClient)
				if err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to ensure dynamic BIRD config on %s: %v", node.Name, err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}
			}

			if needsUpdate || dynamicConfigChanged {
				if needsUpdate {
					if err := ssh.AtomicWriteFile(sftpClient, act.TargetFile, []byte(act.FileContent), 0644); err != nil {
						res.Success = false
						res.Error = fmt.Sprintf("Failed to write BIRD config: %v", err)
						res.Duration = float64(time.Since(start).Milliseconds())
						results = append(results, res)
						continue
					}
				}

				// Apply BIRD configuration on remote device
				out, err := ssh.RunCommand(sshClient, "birdc configure")
				res.Output = strings.TrimSpace(out)
				if err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to apply BIRD config (birdc configure): %v", err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}
			}

			res.Success = true
			res.Duration = float64(time.Since(start).Milliseconds())
			results = append(results, res)

			// Record successful application in stateStore
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateBirdState(act.NodeName, act.Host, hash, time.Now())
			continue
		}

		// Handle nftables configuration update
		if act.Type == config.ActionSyncNftablesConfig {
			if needsUpdate {
				if err := ssh.AtomicWriteFile(sftpClient, act.TargetFile, []byte(act.FileContent), 0755); err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to write nftables config: %v", err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}

				// Apply nftables rules on remote device
				cmd := act.Command
				if cmd == "" {
					cmd = "/etc/easy42.nft"
				}
				out, err := ssh.RunCommand(sshClient, fmt.Sprintf("chmod +x %s 2>/dev/null; %s", act.TargetFile, cmd))
				res.Output = strings.TrimSpace(out)
				if err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to apply nftables rules (%s): %v", cmd, err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}
			}

			res.Success = true
			res.Duration = float64(time.Since(start).Milliseconds())
			results = append(results, res)

			// Record successful application in stateStore
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateNftablesState(act.NodeName, act.Host, hash, time.Now())
			continue
		}

		if needsUpdate {
			if err := ssh.AtomicWriteFile(sftpClient, act.TargetFile, []byte(act.FileContent), 0600); err != nil {
				res.Success = false
				res.Error = fmt.Sprintf("Failed to write config: %v", err)
				res.Duration = float64(time.Since(start).Milliseconds())
				results = append(results, res)
				continue
			}
		}

		// Start device wg42* interface if not in started state, or sync dynamically if already running
		if !ssh.IsInterfaceStarted(sshClient, act.Interface) {
			if err := ssh.StartWireGuardInterface(sshClient, act.Interface); err != nil {
				res.Success = false
				res.Error = fmt.Sprintf("Failed to start WireGuard interface %s: %v", act.Interface, err)
				res.Duration = float64(time.Since(start).Milliseconds())
				results = append(results, res)
				continue
			}
		} else if needsUpdate {
			// Check if interface requires restart (e.g. MTU or Address changed)
			needsRestart := compiler.RequiresWgRestart(currentContent, act.FileContent)
			if !needsRestart {
				// Also check if live interface MTU differs from desired MTU in config
				desiredMTU := compiler.ExtractWgMTU(act.FileContent)
				if desiredMTU > 0 {
					if liveMTU, err := ssh.GetInterfaceMTU(sshClient, act.Interface); err == nil && liveMTU > 0 && liveMTU != desiredMTU {
						needsRestart = true
					}
				}
			}

			if needsRestart {
				if err := ssh.RestartWireGuard(sshClient, act.Interface); err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to restart WireGuard interface %s: %v", act.Interface, err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}
			} else {
				// Interface is already started; sync/reload WireGuard dynamically
				if err := ssh.SyncWireGuard(sshClient, act.Interface, act.TargetFile); err != nil {
					res.Success = false
					res.Error = fmt.Sprintf("Failed to reload WireGuard interface %s: %v", act.Interface, err)
					res.Duration = float64(time.Since(start).Milliseconds())
					results = append(results, res)
					continue
				}
			}
		} else {
			// Config file on disk already matches, but ensure live MTU matches desired MTU
			desiredMTU := compiler.ExtractWgMTU(act.FileContent)
			if desiredMTU > 0 {
				if liveMTU, err := ssh.GetInterfaceMTU(sshClient, act.Interface); err == nil && liveMTU > 0 && liveMTU != desiredMTU {
					if err := ssh.SetInterfaceMTU(sshClient, act.Interface, desiredMTU); err != nil {
						res.Success = false
						res.Error = fmt.Sprintf("Failed to update MTU for WireGuard interface %s: %v", act.Interface, err)
						res.Duration = float64(time.Since(start).Milliseconds())
						results = append(results, res)
						continue
					}
				}
			}
		}

		res.Success = true
		res.Duration = float64(time.Since(start).Milliseconds())
		results = append(results, res)

		// Record successful application in stateStore
		hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
		existingState := m.stateStore.Get()
		var existingHandshake *time.Time
		workingState := config.WorkingStateUnknown
		var existingRx, existingTx int64
		if stNode, ok := existingState.Nodes[act.NodeName]; ok {
			if stIface, ok := stNode.Interfaces[act.Interface]; ok {
				existingHandshake = stIface.LatestHandshake
				workingState = stIface.WorkingState
				existingRx = stIface.TransferRxBytes
				existingTx = stIface.TransferTxBytes
			}
		}
		_ = m.stateStore.UpdateInterface(act.NodeName, act.Host, config.StateInterface{
			Name:            act.Interface,
			TargetFile:      act.TargetFile,
			ConfigHash:      hash,
			Status:          "active",
			LatestHandshake: existingHandshake,
			WorkingState:    workingState,
			TransferRxBytes: existingRx,
			TransferTxBytes: existingTx,
			AppliedAt:       time.Now(),
		})
	}

	if results == nil {
		results = []config.SyncResult{}
	}

	m.mu.Lock()
	m.lastSync = time.Now()
	m.lastResults = results
	m.mu.Unlock()

	// Converge SSH key files whose desired state was just applied: the pushed
	// copy updates the reported hashes so nothing is left looking stale.
	go m.SyncSSHKeysToNodes()

	return results, nil
}

// ensureDynamicBirdConfigSSH ensures that /etc/bird_easy42_dynamic.conf exists and contains all required functions
func (m *Manager) ensureDynamicBirdConfigSSH(sftpClient *sftp.Client) (bool, error) {
	currentContent, err := ssh.ReadRemoteFile(sftpClient, compiler.DefaultBirdDynamicConfigPath)
	fileExists := err == nil
	newContent, changed := compiler.EnsureDynamicBirdConfigContent(currentContent, fileExists)
	if changed {
		if err := ssh.AtomicWriteFile(sftpClient, compiler.DefaultBirdDynamicConfigPath, []byte(newContent), 0644); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

type probeOutput struct {
	ifaces   map[string]config.StateInterface
	hostname string
	wgStatus []config.WgInterfaceStatus
	err      error
}

type agentProbeConfigFile = agent.ProbeConfigFile

type agentProbeResult struct {
	Hostname  string                           `json:"hostname"`
	Configs   map[string]agent.ProbeConfigFile `json:"configs"`
	HostsHash string                           `json:"hosts_hash"`
	AppHashes map[string]string                `json:"app_hashes"`
	AppFiles  map[string]agent.ProbeConfigFile `json:"app_files"`
}

type linkMetaInfo struct {
	peerNode            string
	peerPubKey          string
	persistentKeepalive int
}

// agentLiveReportFreshness is how recent an agent-initiated report (registration
// or telemetry) must be for UpdateState to reuse it instead of probing the agent.
const agentLiveReportFreshness = 30 * time.Second

func (m *Manager) collectStateFromAgent(targetNode config.Node, meta map[string]linkMetaInfo, existingIfaces map[string]config.StateInterface) (probeOutput, error) {
	if m.agentHub == nil || !m.agentHub.IsConnected(targetNode.Name) {
		return probeOutput{}, fmt.Errorf("agent not connected")
	}

	// 1. Send ProbeSystem command to agent
	cmdCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var probeRes agentProbeResult
	cmdResp, err := m.agentHub.SendCommand(cmdCtx, targetNode.Name, &agentpb.CommandRequest{
		Command: &agentpb.CommandRequest_ProbeSystem{
			ProbeSystem: &agentpb.ProbeSystemCmd{},
		},
	})
	if err == nil && cmdResp.Success && cmdResp.Stdout != "" {
		_ = json.Unmarshal([]byte(cmdResp.Stdout), &probeRes)
		if probeRes.HostsHash != "" && m.stateStore != nil {
			_ = m.stateStore.UpdateHostsState(targetNode.Name, targetNode.Host, probeRes.HostsHash, time.Now())
		}
		// Reconcile app state with what is actually present on the device.
		m.applyAgentAppProbe(targetNode.Name, probeRes)
	}

	// 2. Fetch live node status and telemetry
	nodeStatus := m.agentHub.NodeStatus(targetNode.Name)
	telemetry := m.agentHub.GetTelemetry(targetNode.Name)

	wgMap := make(map[string]*config.WgInterfaceStatus)
	for i := range nodeStatus.WgInterfaces {
		wgMap[nodeStatus.WgInterfaces[i].Name] = &nodeStatus.WgInterfaces[i]
	}

	operUp := make(map[string]bool)
	if telemetry != nil {
		for _, iface := range telemetry.Interfaces {
			operUp[iface.Name] = iface.IsUp
		}
	}

	// 3. Assemble all known interface names
	allIfaces := make(map[string]bool)
	for iface := range probeRes.Configs {
		allIfaces[iface] = true
	}
	for iface := range meta {
		allIfaces[iface] = true
	}
	for iface := range existingIfaces {
		allIfaces[iface] = true
	}
	for iface := range wgMap {
		if strings.HasPrefix(iface, "wg42") {
			allIfaces[iface] = true
		}
	}

	nodeIfaces := make(map[string]config.StateInterface)
	now := time.Now()

	for ifaceName := range allIfaces {
		if !strings.HasPrefix(ifaceName, "wg42") {
			continue
		}

		filePath := "/etc/wireguard/" + ifaceName + ".conf"
		if cfg, ok := probeRes.Configs[ifaceName]; ok && cfg.Path != "" {
			filePath = cfg.Path
		}

		hash := ""
		if cfg, ok := probeRes.Configs[ifaceName]; ok && cfg.Hash != "" {
			hash = cfg.Hash
		} else if ex, ok := existingIfaces[ifaceName]; ok {
			hash = ex.ConfigHash
		}

		isStarted := false
		if operVal, hasOper := operUp[ifaceName]; hasOper {
			isStarted = operVal
		} else {
			_, inWg := wgMap[ifaceName]
			isStarted = inWg
		}

		status := "down"
		if isStarted {
			status = "active"
		}

		ifaceMeta := meta[ifaceName]
		var latestHandshake time.Time
		var rxBytes, txBytes int64
		keepalive := ifaceMeta.persistentKeepalive

		if wgInfo, ok := wgMap[ifaceName]; ok && len(wgInfo.Peers) > 0 {
			var matchedPeer *config.WgPeerStatus
			for pIdx := range wgInfo.Peers {
				if ifaceMeta.peerPubKey != "" && wgInfo.Peers[pIdx].PublicKey == ifaceMeta.peerPubKey {
					matchedPeer = &wgInfo.Peers[pIdx]
					break
				}
			}
			if matchedPeer == nil {
				matchedPeer = &wgInfo.Peers[0]
			}
			latestHandshake = matchedPeer.LatestHandshake
			rxBytes = matchedPeer.TransferRxBytes
			txBytes = matchedPeer.TransferTxBytes
			if matchedPeer.PersistentKeepalive > 0 {
				keepalive = matchedPeer.PersistentKeepalive
			}
		}

		var handshakePtr *time.Time
		workingState := config.WorkingStateUnknown

		if !isStarted {
			workingState = config.WorkingStateNotWorking
		} else if !latestHandshake.IsZero() {
			handshakePtr = &latestHandshake
			if now.Sub(latestHandshake) <= 3*time.Minute {
				workingState = config.WorkingStateWorking
			} else {
				if keepalive > 0 {
					workingState = config.WorkingStateNotWorking
				} else {
					workingState = config.WorkingStateUnknown
				}
			}
		} else {
			if keepalive > 0 {
				workingState = config.WorkingStateNotWorking
			} else {
				workingState = config.WorkingStateUnknown
			}
		}

		nodeIfaces[ifaceName] = config.StateInterface{
			Name:            ifaceName,
			TargetFile:      filePath,
			ConfigHash:      hash,
			PeerNode:        ifaceMeta.peerNode,
			PeerPubKey:      ifaceMeta.peerPubKey,
			Status:          status,
			LatestHandshake: handshakePtr,
			WorkingState:    workingState,
			TransferRxBytes: rxBytes,
			TransferTxBytes: txBytes,
			AppliedAt:       now,
		}
	}

	hostname := targetNode.Name
	if probeRes.Hostname != "" {
		hostname = probeRes.Hostname
	} else if nodeStatus.Hostname != "" {
		hostname = nodeStatus.Hostname
	}

	m.mu.Lock()
	m.statuses[targetNode.Name] = &config.NodeStatus{
		Name:         targetNode.Name,
		Host:         targetNode.Host,
		LastSeen:     now,
		Connected:    true,
		Hostname:     hostname,
		WgInterfaces: nodeStatus.WgInterfaces,
		Interfaces:   nodeStatus.Interfaces,
		Mode:         "agent",
		AgentVersion: nodeStatus.AgentVersion,
		Metrics:      nodeStatus.Metrics,
	}
	m.mu.Unlock()

	// Cache the probed WireGuard config files so that subsequent sync plans can
	// compute accurate diffs without contacting the agent again.
	if m.agentHub != nil && probeRes.Configs != nil {
		m.agentHub.SetProbeConfigs(targetNode.Name, probeRes.Configs)
	}

	return probeOutput{
		ifaces:   nodeIfaces,
		hostname: hostname,
		wgStatus: nodeStatus.WgInterfaces,
	}, nil
}

// UpdateState connects to devices via Agent or SSH/SFTP to fetch their live state and update state.json.
// If nodeNames are provided, only those specific nodes are refreshed and their links/interfaces updated.
func (m *Manager) UpdateState(nodeNames ...string) (*config.NetworkState, []string, error) {
	m.mu.RLock()
	cfg := m.store.Get()
	nodes := make([]config.Node, len(cfg.Nodes))
	copy(nodes, cfg.Nodes)
	links := make([]config.Link, len(cfg.Links))
	copy(links, cfg.Links)
	m.mu.RUnlock()

	currentState := m.stateStore.Get()
	if currentState == nil {
		currentState = &config.NetworkState{
			Nodes: make(map[string]config.StateNode),
		}
	} else if currentState.Nodes == nil {
		currentState.Nodes = make(map[string]config.StateNode)
	}

	targetMap := make(map[string]bool)
	for _, name := range nodeNames {
		trimmed := strings.TrimSpace(name)
		if trimmed != "" {
			targetMap[trimmed] = true
		}
	}
	isPartialUpdate := len(targetMap) > 0

	linkMeta := make(map[string]map[string]linkMetaInfo)
	for _, link := range links {
		// End From
		if linkMeta[link.From.Name] == nil {
			linkMeta[link.From.Name] = make(map[string]linkMetaInfo)
		}
		ka := 0
		if link.From.PersistentKeepalive > 0 || link.To.PersistentKeepalive > 0 {
			ka = 25
		}
		linkMeta[link.From.Name][link.From.Interface] = linkMetaInfo{
			peerNode:            link.To.Name,
			peerPubKey:          link.To.PublicKey,
			persistentKeepalive: ka,
		}

		// End To
		if linkMeta[link.To.Name] == nil {
			linkMeta[link.To.Name] = make(map[string]linkMetaInfo)
		}
		linkMeta[link.To.Name][link.To.Interface] = linkMetaInfo{
			peerNode:            link.From.Name,
			peerPubKey:          link.From.PublicKey,
			persistentKeepalive: ka,
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	var warnings []string

	type nodeIfaceResult struct {
		nodeName string
		host     string
		ifaces   map[string]config.StateInterface
	}
	results := make([]nodeIfaceResult, 0, len(nodes))

	for _, n := range nodes {
		node := n
		if isPartialUpdate && !targetMap[node.Name] {
			continue
		}

		if node.IsUnmanaged() {
			m.mu.Lock()
			m.statuses[node.Name] = &config.NodeStatus{
				Name:      node.Name,
				Host:      "external",
				LastSeen:  time.Now(),
				Connected: true,
				Hostname:  node.Name,
			}
			m.mu.Unlock()
			continue
		}

		wg.Add(1)
		go func(targetNode config.Node) {
			defer wg.Done()

			var existingNodeIfaces map[string]config.StateInterface
			if exNode, ok := currentState.Nodes[targetNode.Name]; ok {
				existingNodeIfaces = exNode.Interfaces
			}

			// 1. If agent is connected, collect latest state directly via agent.
			// Skip the probe when the agent already pushed fresh live data
			// (registration/telemetry) so state refreshes stay cheap and do not
			// block on agents that are connected but not answering commands.
			if m.agentHub != nil && m.agentHub.IsConnected(targetNode.Name) {
				if last := m.agentHub.LastLiveReport(targetNode.Name); time.Since(last) < agentLiveReportFreshness {
					mu.Lock()
					results = append(results, nodeIfaceResult{
						nodeName: targetNode.Name,
						host:     targetNode.Host,
						ifaces:   existingNodeIfaces,
					})
					mu.Unlock()
					return
				}
				out, err := m.collectStateFromAgent(targetNode, linkMeta[targetNode.Name], existingNodeIfaces)
				if err == nil {
					mu.Lock()
					results = append(results, nodeIfaceResult{
						nodeName: targetNode.Name,
						host:     targetNode.Host,
						ifaces:   out.ifaces,
					})
					mu.Unlock()
					return
				}
				// If agent mode is active, do not attempt SSH
				if targetNode.IsAgentMode() {
					mu.Lock()
					warnings = append(warnings, fmt.Sprintf("%s: agent collection failed: %v", targetNode.Name, err))
					mu.Unlock()
					m.mu.Lock()
					m.statuses[targetNode.Name] = &config.NodeStatus{
						Name:      targetNode.Name,
						Host:      targetNode.Host,
						LastSeen:  time.Now(),
						Connected: false,
						Error:     fmt.Sprintf("agent collection failed: %v", err),
						Mode:      "agent",
					}
					m.mu.Unlock()
					return
				}
			}

			// If node is in agent mode and disconnected, do not attempt SSH
			if targetNode.IsAgentMode() {
				mu.Lock()
				warnings = append(warnings, fmt.Sprintf("%s: agent is disconnected", targetNode.Name))
				mu.Unlock()
				m.mu.Lock()
				m.statuses[targetNode.Name] = &config.NodeStatus{
					Name:      targetNode.Name,
					Host:      targetNode.Host,
					LastSeen:  time.Now(),
					Connected: false,
					Error:     "agent is disconnected",
					Mode:      "agent",
				}
				m.mu.Unlock()
				return
			}

			outChan := make(chan probeOutput, 1)

			go func() {
				sshClient, sftpClient, err := m.pool.GetClientWithTimeout(targetNode.Host, 4*time.Second)
				if err != nil {
					outChan <- probeOutput{err: err}
					return
				}

				// Query WireGuard interface and peer statuses
				wgStatus, _ := ssh.QueryWireGuardStatus(sshClient)
				wgMap := make(map[string]*config.WgInterfaceStatus)
				for i := range wgStatus {
					wgMap[wgStatus[i].Name] = &wgStatus[i]
				}

				// 1. Find all wg42*.conf files in /etc/wireguard
				filesOut, _ := ssh.RunCommand(sshClient, "ls -1 /etc/wireguard/wg42*.conf 2>/dev/null")
				lines := strings.Split(strings.TrimSpace(filesOut), "\n")

				nodeIfaces := make(map[string]config.StateInterface)
				for _, line := range lines {
					filePath := strings.TrimSpace(line)
					if filePath == "" {
						continue
					}
					base := filepath.Base(filePath)
					ifaceName := strings.TrimSuffix(base, ".conf")
					if !strings.HasPrefix(ifaceName, "wg42") {
						continue
					}

					// Read file content
					content, readErr := ssh.ReadRemoteFile(sftpClient, filePath)
					if readErr != nil {
						catOut, catErr := ssh.RunCommand(sshClient, fmt.Sprintf("cat %s", filePath))
						if catErr == nil {
							content = catOut
						}
					}

					hash := config.HashConfig(compiler.NormalizeConfig(content))
					status := "down"
					isStarted := ssh.IsInterfaceStarted(sshClient, ifaceName)
					if isStarted {
						status = "active"
					}

					meta := linkMeta[targetNode.Name][ifaceName]
					var latestHandshake time.Time
					var rxBytes, txBytes int64
					keepalive := meta.persistentKeepalive

					if wgInfo, ok := wgMap[ifaceName]; ok && len(wgInfo.Peers) > 0 {
						var matchedPeer *config.WgPeerStatus
						for pIdx := range wgInfo.Peers {
							if meta.peerPubKey != "" && wgInfo.Peers[pIdx].PublicKey == meta.peerPubKey {
								matchedPeer = &wgInfo.Peers[pIdx]
								break
							}
						}
						if matchedPeer == nil {
							matchedPeer = &wgInfo.Peers[0]
						}
						latestHandshake = matchedPeer.LatestHandshake
						rxBytes = matchedPeer.TransferRxBytes
						txBytes = matchedPeer.TransferTxBytes
						if matchedPeer.PersistentKeepalive > 0 {
							keepalive = matchedPeer.PersistentKeepalive
						}
					}

					now := time.Now()
					var handshakePtr *time.Time
					workingState := config.WorkingStateUnknown

					if !isStarted {
						workingState = config.WorkingStateNotWorking
					} else if !latestHandshake.IsZero() {
						handshakePtr = &latestHandshake
						if now.Sub(latestHandshake) <= 3*time.Minute {
							workingState = config.WorkingStateWorking
						} else {
							if keepalive > 0 {
								workingState = config.WorkingStateNotWorking
							} else {
								workingState = config.WorkingStateUnknown
							}
						}
					} else {
						if keepalive > 0 {
							workingState = config.WorkingStateNotWorking
						} else {
							workingState = config.WorkingStateUnknown
						}
					}

					nodeIfaces[ifaceName] = config.StateInterface{
						Name:            ifaceName,
						TargetFile:      filePath,
						ConfigHash:      hash,
						PeerNode:        meta.peerNode,
						PeerPubKey:      meta.peerPubKey,
						Status:          status,
						LatestHandshake: handshakePtr,
						WorkingState:    workingState,
						TransferRxBytes: rxBytes,
						TransferTxBytes: txBytes,
						AppliedAt:       time.Now(),
					}
				}

				hostname, _ := ssh.RunCommand(sshClient, "hostname")
				outChan <- probeOutput{
					ifaces:   nodeIfaces,
					hostname: strings.TrimSpace(hostname),
					wgStatus: wgStatus,
				}
			}()

			select {
			case out := <-outChan:
				if out.err != nil {
					mu.Lock()
					warnings = append(warnings, fmt.Sprintf("%s: failed to connect: %v", targetNode.Name, out.err))
					mu.Unlock()
					m.mu.Lock()
					m.statuses[targetNode.Name] = &config.NodeStatus{
						Name:      targetNode.Name,
						Host:      targetNode.Host,
						LastSeen:  time.Now(),
						Connected: false,
						Error:     out.err.Error(),
					}
					m.mu.Unlock()
					// Keep the previously recorded state for unreachable nodes
					// instead of discarding it, so the sync plan keeps showing
					// accurate (last known) diffs.
					mu.Lock()
					results = append(results, nodeIfaceResult{
						nodeName: targetNode.Name,
						host:     targetNode.Host,
						ifaces:   existingNodeIfaces,
					})
					mu.Unlock()
					return
				}

				m.mu.Lock()
				m.statuses[targetNode.Name] = &config.NodeStatus{
					Name:         targetNode.Name,
					Host:         targetNode.Host,
					LastSeen:     time.Now(),
					Connected:    true,
					Hostname:     out.hostname,
					WgInterfaces: out.wgStatus,
				}
				m.mu.Unlock()

				mu.Lock()
				results = append(results, nodeIfaceResult{
					nodeName: targetNode.Name,
					host:     targetNode.Host,
					ifaces:   out.ifaces,
				})
				mu.Unlock()

			case <-time.After(30 * time.Second):
				mu.Lock()
				warnings = append(warnings, fmt.Sprintf("%s: probe timed out", targetNode.Name))
				mu.Unlock()
				m.mu.Lock()
				m.statuses[targetNode.Name] = &config.NodeStatus{
					Name:      targetNode.Name,
					Host:      targetNode.Host,
					LastSeen:  time.Now(),
					Connected: false,
					Error:     "probe timed out",
				}
				m.mu.Unlock()
				// Preserve the previously recorded state for this node.
				mu.Lock()
				results = append(results, nodeIfaceResult{
					nodeName: targetNode.Name,
					host:     targetNode.Host,
					ifaces:   existingNodeIfaces,
				})
				mu.Unlock()
				return
			}
		}(node)
	}
	wg.Wait()

	// Update state store atomically under StateStore.mu
	var activeInternalNodes map[string]bool
	if !isPartialUpdate {
		activeInternalNodes = make(map[string]bool)
		allActiveNodes := make(map[string]bool)
		for _, n := range nodes {
			allActiveNodes[n.Name] = true
			if !n.IsUnmanaged() {
				activeInternalNodes[n.Name] = true
			}
		}

		m.mu.Lock()
		for stName := range m.statuses {
			if !allActiveNodes[stName] {
				delete(m.statuses, stName)
			}
		}
		m.mu.Unlock()
	}

	var updatedSnapshot *config.NetworkState
	if err := m.stateStore.Update(func(st *config.NetworkState) error {
		if !isPartialUpdate {
			for stName := range st.Nodes {
				if !activeInternalNodes[stName] {
					delete(st.Nodes, stName)
				}
			}
		}

		// Merge probed node interfaces. All other recorded values (BIRD, nftables,
		// ROA, hosts, app and obfuscator hashes) are preserved: a state refresh only
		// observes live interfaces and must never discard what was recorded as
		// applied, otherwise every configuration would show up as pending.
		for _, res := range results {
			existingNode := st.Nodes[res.nodeName]
			existingNode.Name = res.nodeName
			existingNode.Host = res.host
			existingNode.LastSeen = time.Now()
			existingNode.Interfaces = res.ifaces
			st.Nodes[res.nodeName] = existingNode
		}
		updatedSnapshot = st
		return nil
	}); err != nil {
		return nil, warnings, fmt.Errorf("failed to save updated state: %w", err)
	}

	return updatedSnapshot, warnings, nil
}

// GetLastSyncResults returns the latest sync execution results
func (m *Manager) GetLastSyncResults() (time.Time, []config.SyncResult) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := m.lastResults
	if res == nil {
		res = []config.SyncResult{}
	}
	return m.lastSync, res
}

// GenerateBirdConfig generates the BIRD configuration for a given node
func (m *Manager) GenerateBirdConfig(nodeName string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	var targetNode *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			targetNode = &cfg.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		return "", fmt.Errorf("node %s not found", nodeName)
	}

	return compiler.GenerateBirdConfig(targetNode, cfg.Nodes, cfg.Links, &cfg.NetworkSettings, cfg.NetworkPolicies, cfg.Templates)
}

// GenerateBirdConfigWithTemplate generates BIRD config using a custom template
func (m *Manager) GenerateBirdConfigWithTemplate(nodeName string, tmplContent string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	var targetNode *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			targetNode = &cfg.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		return "", fmt.Errorf("node %s not found", nodeName)
	}

	return compiler.GenerateBirdConfigWithTemplate(tmplContent, targetNode, cfg.Nodes, cfg.Links, &cfg.NetworkSettings, cfg.NetworkPolicies)
}

// GenerateNftablesConfig generates the nftables configuration for a given node
func (m *Manager) GenerateNftablesConfig(nodeName string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	var targetNode *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			targetNode = &cfg.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		return "", fmt.Errorf("node %s not found", nodeName)
	}

	return compiler.GenerateNftablesConfig(targetNode, cfg.Nodes, cfg.Links, &cfg.NetworkSettings, cfg.NetworkPolicies, cfg.Templates)
}

// GenerateNftablesConfigWithTemplate generates nftables config using a custom template
func (m *Manager) GenerateNftablesConfigWithTemplate(nodeName string, tmplContent string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	var targetNode *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			targetNode = &cfg.Nodes[i]
			break
		}
	}
	if targetNode == nil {
		return "", fmt.Errorf("node %s not found", nodeName)
	}

	return compiler.GenerateNftablesConfigWithTemplate(tmplContent, targetNode, cfg.Nodes, cfg.Links, &cfg.NetworkSettings, cfg.NetworkPolicies)
}

// GenerateClientWgConfig generates the WireGuard configuration (wg.conf) for a client node's side of its link.
func (m *Manager) GenerateClientWgConfig(nodeName string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.vault.IsUnlocked() {
		return "", crypto.ErrVaultLocked
	}

	cfg := m.store.Get()
	nodeMap := make(map[string]*config.Node, len(cfg.Nodes))
	for i := range cfg.Nodes {
		nodeMap[cfg.Nodes[i].Name] = &cfg.Nodes[i]
	}

	clientNode := nodeMap[nodeName]
	if clientNode == nil {
		return "", ErrNodeNotFound
	}
	if !clientNode.IsClient {
		return "", fmt.Errorf("node %s is not a client node", nodeName)
	}

	parentNode := nodeMap[clientNode.ClientParent]
	if parentNode == nil {
		return "", fmt.Errorf("parent node %s not found for client node %s", clientNode.ClientParent, nodeName)
	}

	var matchedLink *config.Link
	var clientEnd, parentEnd *config.LinkEnd
	for i := range cfg.Links {
		l := &cfg.Links[i]
		if l.From.Name == clientNode.Name && l.To.Name == parentNode.Name {
			matchedLink = l
			clientEnd = &l.From
			parentEnd = &l.To
			break
		}
		if l.To.Name == clientNode.Name && l.From.Name == parentNode.Name {
			matchedLink = l
			clientEnd = &l.To
			parentEnd = &l.From
			break
		}
	}
	if matchedLink == nil {
		return "", fmt.Errorf("link between client node %s and parent node %s not found", clientNode.Name, parentNode.Name)
	}

	return compiler.GenerateWgConfigContent(clientNode, parentNode, clientEnd, parentEnd, m.vault, matchedLink, cfg)
}

// ResetClientNodeIPv6 assigns a new random RFC 4193 ULA /127 IPv6 pair to a client node's link endpoints.
func (m *Manager) ResetClientNodeIPv6(nodeName string) (*config.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	var clientNode *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			clientNode = &cfg.Nodes[i]
			break
		}
	}
	if clientNode == nil {
		return nil, ErrNodeNotFound
	}
	if !clientNode.IsClient {
		return nil, fmt.Errorf("node %s is not a client node", nodeName)
	}

	ula1, ula2, err := compiler.GenerateRandomClientIPv6ULA127()
	if err != nil {
		return nil, err
	}

	var updatedLink *config.Link
	for i := range cfg.Links {
		l := &cfg.Links[i]
		if l.From.Name == clientNode.Name && l.To.Name == clientNode.ClientParent {
			l.To.Address = ula1
			l.From.Address = ula2
			l.ModifiedAt = time.Now().UTC()
			updatedLink = l
			break
		}
		if l.To.Name == clientNode.Name && l.From.Name == clientNode.ClientParent {
			l.From.Address = ula1
			l.To.Address = ula2
			l.ModifiedAt = time.Now().UTC()
			updatedLink = l
			break
		}
	}
	if updatedLink == nil {
		return nil, fmt.Errorf("link between client node %s and parent node %s not found", clientNode.Name, clientNode.ClientParent)
	}

	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}
	cp := *updatedLink
	return &cp, nil
}

// GetNetworkPolicies returns all policies (built-in virtual policies + custom policies)
func (m *Manager) GetNetworkPolicies() []config.NetworkPolicy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return config.GetBuiltinPolicies(nil)
	}
	return cfg.GetAllPolicies()
}

// GetNetworkPolicy finds a policy by its ID
func (m *Manager) GetNetworkPolicy(id string) (*config.NetworkPolicy, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return nil, errors.New("config not found")
	}
	p := cfg.FindPolicy(id)
	if p == nil {
		return nil, errors.New("network policy not found")
	}
	return p, nil
}

// CreateNetworkPolicy adds a new custom network policy
func (m *Manager) CreateNetworkPolicy(p config.NetworkPolicy) (*config.NetworkPolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}

	id := strings.TrimSpace(p.ID)
	name := strings.TrimSpace(p.Name)
	if id == "" {
		return nil, errors.New("policy id is required")
	}
	if name == "" {
		return nil, errors.New("policy name is required")
	}
	if id == config.PolicyDefault || id == config.PolicyDN42 || id == config.PolicyNone {
		return nil, fmt.Errorf("cannot create policy with reserved ID %q", id)
	}

	cfg := m.store.Get()
	for _, existing := range cfg.NetworkPolicies {
		if existing.ID == id {
			return nil, fmt.Errorf("network policy with ID %q already exists", id)
		}
	}

	if err := roa.ValidateROAURL(p.ROA4); err != nil {
		return nil, fmt.Errorf("invalid roa4: %w", err)
	}
	if err := roa.ValidateROAURL(p.ROA6); err != nil {
		return nil, fmt.Errorf("invalid roa6: %w", err)
	}
	p.ROA4 = strings.TrimSpace(p.ROA4)
	p.ROA6 = strings.TrimSpace(p.ROA6)

	p.ID = id
	p.Name = name
	p.IsInternal = false
	if p.Cost <= 0 {
		p.Cost = 100
	}
	p.LocalNetworks = config.CleanPrefixes(p.LocalNetworks)
	p.AllowedDstCIDRs = config.CleanPrefixes(p.AllowedDstCIDRs)
	p.AllowedSrcCIDRs = config.CleanPrefixes(p.AllowedSrcCIDRs)
	p.DisallowedDstCIDRs = config.CleanPrefixes(p.DisallowedDstCIDRs)
	p.DisallowedSrcCIDRs = config.CleanPrefixes(p.DisallowedSrcCIDRs)
	p.InputTCPPorts = config.CleanPortList(p.InputTCPPorts)
	p.InputUDPPorts = config.CleanPortList(p.InputUDPPorts)
	p.DSCPIngress = config.ValidateDSCP(p.DSCPIngress)
	p.DSCPEgress = config.ValidateDSCP(p.DSCPEgress)
	p.Fwmark = strings.TrimSpace(p.Fwmark)
	p.Mark = strings.TrimSpace(p.Mark)
	p.ForwardSNATTarget = strings.TrimSpace(p.ForwardSNATTarget)
	p.BlockIngressNew = config.NormalizeBlockIngressNew(p.BlockIngressNew)
	p.IngressNewWhitelist = config.CleanIngressNewWhitelist(p.IngressNewWhitelist)
	p.RoutingPolicy = config.NormalizeRoutingPolicy(p.RoutingPolicy)
	p.AddPaths = config.NormalizeAddPaths(p.AddPaths)
	p.BirdImportFilter = strings.TrimSpace(p.BirdImportFilter)
	p.BirdExportFilter = strings.TrimSpace(p.BirdExportFilter)
	p.BirdPreSnippet = strings.TrimSpace(p.BirdPreSnippet)
	p.BirdPostSnippet = strings.TrimSpace(p.BirdPostSnippet)
	p.UpdatedAt = time.Now().UTC()

	cfg.NetworkPolicies = append(cfg.NetworkPolicies, p)
	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}
	return &p, nil
}

// UpdateNetworkPolicy updates an existing custom network policy
func (m *Manager) UpdateNetworkPolicy(id string, p config.NetworkPolicy, expectedUpdatedAt ...*time.Time) (*config.NetworkPolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}

	if id == config.PolicyDefault || id == config.PolicyDN42 || id == config.PolicyNone {
		return nil, fmt.Errorf("cannot modify built-in policy %q", id)
	}

	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, errors.New("policy name is required")
	}

	_, _ = m.store.CheckFileModified()
	cfg := m.store.Get()
	idx := -1
	for i, existing := range cfg.NetworkPolicies {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, fmt.Errorf("network policy %q not found", id)
	}
	if err := checkCASTimestamp(cfg.NetworkPolicies[idx].UpdatedAt, expectedUpdatedAt...); err != nil {
		return nil, err
	}

	if err := roa.ValidateROAURL(p.ROA4); err != nil {
		return nil, fmt.Errorf("invalid roa4: %w", err)
	}
	if err := roa.ValidateROAURL(p.ROA6); err != nil {
		return nil, fmt.Errorf("invalid roa6: %w", err)
	}

	if p.Cost <= 0 {
		p.Cost = 100
	}

	cfg.NetworkPolicies[idx].Name = name
	cfg.NetworkPolicies[idx].Description = strings.TrimSpace(p.Description)
	cfg.NetworkPolicies[idx].Cost = p.Cost
	cfg.NetworkPolicies[idx].LocalNetworks = config.CleanPrefixes(p.LocalNetworks)
	cfg.NetworkPolicies[idx].AllowedDstCIDRs = config.CleanPrefixes(p.AllowedDstCIDRs)
	cfg.NetworkPolicies[idx].AllowedSrcCIDRs = config.CleanPrefixes(p.AllowedSrcCIDRs)
	cfg.NetworkPolicies[idx].DisallowedDstCIDRs = config.CleanPrefixes(p.DisallowedDstCIDRs)
	cfg.NetworkPolicies[idx].DisallowedSrcCIDRs = config.CleanPrefixes(p.DisallowedSrcCIDRs)
	cfg.NetworkPolicies[idx].RejectInternet = p.RejectInternet
	cfg.NetworkPolicies[idx].FilterForward = p.FilterForward
	cfg.NetworkPolicies[idx].FilterInput = p.FilterInput
	cfg.NetworkPolicies[idx].InputAllowICMP = p.InputAllowICMP
	cfg.NetworkPolicies[idx].InputAllowICMP6 = p.InputAllowICMP6
	cfg.NetworkPolicies[idx].InputTCPPorts = config.CleanPortList(p.InputTCPPorts)
	cfg.NetworkPolicies[idx].InputUDPPorts = config.CleanPortList(p.InputUDPPorts)
	cfg.NetworkPolicies[idx].SNAT = p.SNAT
	cfg.NetworkPolicies[idx].ForwardSNAT = p.ForwardSNAT
	cfg.NetworkPolicies[idx].ForwardSNATTarget = strings.TrimSpace(p.ForwardSNATTarget)
	cfg.NetworkPolicies[idx].DSCPIngress = config.ValidateDSCP(p.DSCPIngress)
	cfg.NetworkPolicies[idx].DSCPEgress = config.ValidateDSCP(p.DSCPEgress)
	cfg.NetworkPolicies[idx].ROA4 = strings.TrimSpace(p.ROA4)
	cfg.NetworkPolicies[idx].ROA6 = strings.TrimSpace(p.ROA6)
	cfg.NetworkPolicies[idx].ROAStrict = p.ROAStrict
	cfg.NetworkPolicies[idx].Fwmark = strings.TrimSpace(p.Fwmark)
	cfg.NetworkPolicies[idx].Preference = p.Preference
	cfg.NetworkPolicies[idx].Mark = strings.TrimSpace(p.Mark)
	cfg.NetworkPolicies[idx].BlockIngressNew = config.NormalizeBlockIngressNew(p.BlockIngressNew)
	cfg.NetworkPolicies[idx].IngressNewWhitelist = config.CleanIngressNewWhitelist(p.IngressNewWhitelist)
	cfg.NetworkPolicies[idx].RoutingPolicy = config.NormalizeRoutingPolicy(p.RoutingPolicy)
	cfg.NetworkPolicies[idx].AddPaths = config.NormalizeAddPaths(p.AddPaths)
	cfg.NetworkPolicies[idx].BirdImportFilter = strings.TrimSpace(p.BirdImportFilter)
	cfg.NetworkPolicies[idx].BirdExportFilter = strings.TrimSpace(p.BirdExportFilter)
	cfg.NetworkPolicies[idx].BirdPreSnippet = strings.TrimSpace(p.BirdPreSnippet)
	cfg.NetworkPolicies[idx].BirdPostSnippet = strings.TrimSpace(p.BirdPostSnippet)
	cfg.NetworkPolicies[idx].UpdatedAt = time.Now().UTC()

	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}
	res := cfg.NetworkPolicies[idx]
	return &res, nil
}

// DeleteNetworkPolicy deletes a custom network policy if it's not currently used by any link
func (m *Manager) DeleteNetworkPolicy(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return crypto.ErrVaultLocked
	}

	if id == config.PolicyDefault || id == config.PolicyDN42 || id == config.PolicyNone {
		return fmt.Errorf("cannot delete built-in policy %q", id)
	}

	cfg := m.store.Get()
	// Check if any link uses this policy
	for _, l := range cfg.Links {
		if l.From.Policy == id || l.To.Policy == id {
			return fmt.Errorf("policy %q is currently in use by link %s <-> %s", id, l.From.Name, l.To.Name)
		}
	}

	idx := -1
	for i, existing := range cfg.NetworkPolicies {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("network policy %q not found", id)
	}

	cfg.NetworkPolicies = append(cfg.NetworkPolicies[:idx], cfg.NetworkPolicies[idx+1:]...)
	return m.store.Save(cfg)
}

// GetNetworkSettings returns current network settings from config
func (m *Manager) GetNetworkSettings() config.NetworkSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return config.NetworkSettings{Name: "Easy42"}
	}
	ns := cfg.NetworkSettings
	if strings.TrimSpace(ns.Name) == "" {
		ns.Name = "Easy42"
	}
	ns.Prefixes = config.CleanPrefixes(ns.Prefixes)
	if len(ns.DisallowedDN42Networks) == 0 && len(ns.DisallowedDN42CIDRs) > 0 {
		ns.DisallowedDN42Networks = config.CleanPrefixes(ns.DisallowedDN42CIDRs)
	} else {
		ns.DisallowedDN42Networks = config.CleanPrefixes(ns.DisallowedDN42Networks)
	}
	ns.DisallowedDN42CIDRs = ns.DisallowedDN42Networks
	return ns
}

// UpdateNetworkSettings updates the global network settings in config.json
func (m *Manager) UpdateNetworkSettings(settings config.NetworkSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return config.ErrConfigNotFound
	}
	if strings.TrimSpace(settings.Name) == "" {
		settings.Name = "Easy42"
	} else {
		settings.Name = strings.TrimSpace(settings.Name)
	}
	if err := config.ValidateNetworkSettings(&settings); err != nil {
		return err
	}
	settings.Prefixes = config.CleanPrefixes(settings.Prefixes)
	if len(settings.DisallowedDN42Networks) == 0 && len(settings.DisallowedDN42CIDRs) > 0 {
		settings.DisallowedDN42Networks = config.CleanPrefixes(settings.DisallowedDN42CIDRs)
	} else {
		settings.DisallowedDN42Networks = config.CleanPrefixes(settings.DisallowedDN42Networks)
	}
	settings.DisallowedDN42CIDRs = settings.DisallowedDN42Networks
	if faAddr := settings.GetFlapAlertedAddress(); faAddr != "" {
		settings.FlapAlertedAddress = faAddr
		if settings.FlapAlertedPort == 0 {
			settings.FlapAlertedPort = 1790
		} else {
			settings.FlapAlertedPort = settings.GetFlapAlertedPort()
		}
		if settings.FlapAlertedASN == 0 {
			settings.FlapAlertedASN = 4224420000
		} else {
			settings.FlapAlertedASN = settings.GetFlapAlertedASN()
		}
	}
	if faURL := strings.TrimSpace(settings.FlapAlertedURL); faURL != "" {
		settings.FlapAlertedURL = faURL
	} else {
		settings.FlapAlertedURL = ""
	}
	settings.BirdImportFilter = strings.TrimSpace(settings.BirdImportFilter)
	settings.BirdExportFilter = strings.TrimSpace(settings.BirdExportFilter)
	settings.BirdPreSnippet = strings.TrimSpace(settings.BirdPreSnippet)
	settings.BirdPostSnippet = strings.TrimSpace(settings.BirdPostSnippet)
	oldExtraHosts := cfg.NetworkSettings.ExtraHosts
	cfg.NetworkSettings = settings
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if oldExtraHosts != settings.ExtraHosts {
		go m.SyncHostsToAgents()
	}
	return nil
}

// GetBlocks returns current blocks from config
func (m *Manager) GetBlocks() []config.Block {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil || cfg.Blocks == nil {
		return []config.Block{}
	}
	res := make([]config.Block, len(cfg.Blocks))
	copy(res, cfg.Blocks)
	return res
}

// UpdateBlocks updates the blocks list in config.json
func (m *Manager) UpdateBlocks(blocks []config.Block) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return config.ErrConfigNotFound
	}
	if blocks == nil {
		blocks = []config.Block{}
	}
	cfg.Blocks = blocks
	return m.store.Save(cfg)
}

// RefreshAllROA forces a refresh of all ROA URLs configured across all policies
func (m *Manager) RefreshAllROA(ctx context.Context, force bool) error {
	cfg := m.store.Get()
	if cfg == nil {
		var err error
		cfg, err = m.store.Load()
		if err != nil {
			return err
		}
	}
	allPolicies := cfg.GetAllPolicies()
	for _, p := range allPolicies {
		if strings.TrimSpace(p.ROA4) != "" {
			_, _ = m.roaManager.GetROAContent(ctx, p.ROA4, force)
		}
		if strings.TrimSpace(p.ROA6) != "" {
			_, _ = m.roaManager.GetROAContent(ctx, p.ROA6, force)
		}
	}
	return nil
}

// RefreshPolicyROA refreshes the ROA cache for a specific policy ID
func (m *Manager) RefreshPolicyROA(ctx context.Context, policyID string) error {
	cfg := m.store.Get()
	if cfg == nil {
		var err error
		cfg, err = m.store.Load()
		if err != nil {
			return err
		}
	}
	p := cfg.FindPolicy(policyID)
	if p == nil {
		return fmt.Errorf("policy '%s' not found", policyID)
	}
	if strings.TrimSpace(p.ROA4) != "" {
		if _, err := m.roaManager.GetROAContent(ctx, p.ROA4, true); err != nil {
			return err
		}
	}
	if strings.TrimSpace(p.ROA6) != "" {
		if _, err := m.roaManager.GetROAContent(ctx, p.ROA6, true); err != nil {
			return err
		}
	}
	return nil
}

// StartROABackgroundRefresher runs a periodic background task to refresh ROA URL caches
func (m *Manager) StartROABackgroundRefresher(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 1 * time.Hour
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = m.RefreshAllROA(ctx, true)
			}
		}
	}()
}

func actionPriority(t config.ActionType) int {
	switch t {
	case config.ActionDeleteConfig, config.ActionDownInterface, config.ActionDeleteApp:
		return 1
	case config.ActionCreateConfig, config.ActionUpdateConfig, config.ActionSyncConfig, config.ActionUpInterface, config.ActionSyncObfuscators:
		return 2
	case config.ActionSyncRoaConfig:
		return 3
	case config.ActionSyncBirdConfig:
		return 4
	case config.ActionSyncNftablesConfig:
		return 5
	case config.ActionSyncHosts:
		return 6
	case config.ActionSyncApp:
		return 7
	default:
		return 8
	}
}

// GetDNSConfig returns current DNS integration configuration
func (m *Manager) GetDNSConfig() config.DNSConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := m.store.Get()
	if cfg == nil {
		return config.DNSConfig{}
	}
	return cfg.DNS
}

// UpdateDNSConfig updates the DNS integration configuration
func (m *Manager) UpdateDNSConfig(dnsCfg config.DNSConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return config.ErrConfigNotFound
	}
	if err := config.ValidateDNSConfig(&dnsCfg); err != nil {
		return err
	}
	dnsCfg.ZoneID = strings.TrimSpace(dnsCfg.ZoneID)
	dnsCfg.APIToken = strings.TrimSpace(dnsCfg.APIToken)
	dnsCfg.BaseDomain = strings.TrimSpace(dnsCfg.BaseDomain)
	for i := range dnsCfg.CustomRecords {
		dnsCfg.CustomRecords[i].Name = strings.TrimSpace(dnsCfg.CustomRecords[i].Name)
		dnsCfg.CustomRecords[i].Type = strings.ToUpper(strings.TrimSpace(dnsCfg.CustomRecords[i].Type))
		dnsCfg.CustomRecords[i].Value = strings.TrimSpace(dnsCfg.CustomRecords[i].Value)
		dnsCfg.CustomRecords[i].TTL = strings.TrimSpace(dnsCfg.CustomRecords[i].TTL)
		switch dnsCfg.CustomRecords[i].Type {
		case "A", "AAAA", "CNAME":
		default:
			dnsCfg.CustomRecords[i].Proxied = false
		}
	}
	for i := range dnsCfg.SSHFPRules {
		seen := make(map[int]bool, len(dnsCfg.SSHFPRules[i].Algorithms))
		dedup := make([]int, 0, len(dnsCfg.SSHFPRules[i].Algorithms))
		for _, alg := range dnsCfg.SSHFPRules[i].Algorithms {
			if !seen[alg] {
				seen[alg] = true
				dedup = append(dedup, alg)
			}
		}
		sort.Ints(dedup)
		dnsCfg.SSHFPRules[i].Algorithms = dedup
	}
	cfg.DNS = dnsCfg
	return m.store.Save(cfg)
}

// SyncDNS performs manual or force synchronization of all nodes to Cloudflare DNS
func (m *Manager) SyncDNS(ctx context.Context, force bool) (*dns.SyncResult, error) {
	m.mu.RLock()
	cfg := m.store.Get()
	if cfg == nil {
		m.mu.RUnlock()
		return nil, config.ErrConfigNotFound
	}
	dnsCfg := cfg.DNS
	nodes := make([]config.Node, len(cfg.Nodes))
	copy(nodes, cfg.Nodes)
	globalVars := apps.VariablesToMap(cfg.AppVariables)
	m.mu.RUnlock()

	if !dnsCfg.IsConfigured() {
		return nil, errors.New("Cloudflare DNS is not configured. Please specify Zone ID, API Token, and Base Domain.")
	}

	var hostKeysByNode map[string][]config.SSHPublicKey
	if len(dnsCfg.SSHFPRules) > 0 {
		hostKeysByNode = make(map[string][]config.SSHPublicKey, len(nodes))
		for _, node := range nodes {
			if keys := m.GetNodeSSHKeys(node.Name); len(keys) > 0 {
				hostKeysByNode[strings.ToLower(strings.TrimSpace(node.Name))] = keys
			}
		}
	}

	client := dns.NewClient(dnsCfg.ZoneID, dnsCfg.APIToken, dnsCfg.BaseDomain)
	return dns.SyncWithSSHKeys(ctx, client, nodes, dnsCfg, force, globalVars, hostKeysByNode)
}

func (m *Manager) triggerDNSUpdateForNode(dnsCfg config.DNSConfig, node config.Node, oldName string) {
	if !dnsCfg.IsConfigured() {
		return
	}

	var globalVars map[string]string
	if len(dnsCfg.CustomRecords) > 0 {
		m.mu.RLock()
		if cfg := m.store.Get(); cfg != nil {
			globalVars = apps.VariablesToMap(cfg.AppVariables)
		}
		m.mu.RUnlock()
	}

	var nodeKeys []config.SSHPublicKey
	if len(dnsCfg.SSHFPRules) > 0 {
		nodeKeys = m.GetNodeSSHKeys(node.Name)
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		client := dns.NewClient(dnsCfg.ZoneID, dnsCfg.APIToken, dnsCfg.BaseDomain)
		if err := dns.SyncNodeWithSSHKeys(ctx, client, node, oldName, dnsCfg, globalVars, nodeKeys); err != nil {
			log.Printf("[CF DNS] Error updating DNS for node %s: %v", node.Name, err)
		}
	}()
}

func (m *Manager) triggerDNSDeleteForNode(dnsCfg config.DNSConfig, nodeName string) {
	if !dnsCfg.IsConfigured() {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		client := dns.NewClient(dnsCfg.ZoneID, dnsCfg.APIToken, dnsCfg.BaseDomain)
		if err := dns.DeleteNodeRecords(ctx, client, nodeName, dnsCfg); err != nil {
			log.Printf("[CF DNS] Error deleting DNS for node %s: %v", nodeName, err)
		}
	}()
}

// GetTemplates returns all configuration templates (builtins + custom)
func (m *Manager) GetTemplates() []config.ConfigTemplate {
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	if cfg == nil {
		return compiler.GetBuiltinTemplates()
	}
	return compiler.GetAllTemplates(cfg.Templates)
}

// GetTemplate returns a configuration template by ID
func (m *Manager) GetTemplate(id string) (*config.ConfigTemplate, error) {
	all := m.GetTemplates()
	for _, t := range all {
		if t.ID == id {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("template %q not found", id)
}

// CreateTemplate creates a new custom configuration template
func (m *Manager) CreateTemplate(t config.ConfigTemplate) (*config.ConfigTemplate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}

	id := strings.TrimSpace(t.ID)
	name := strings.TrimSpace(t.Name)
	tmplType := strings.ToLower(strings.TrimSpace(t.Type))

	if id == "" {
		return nil, errors.New("template id is required")
	}
	if name == "" {
		return nil, errors.New("template name is required")
	}
	if !config.IsValidTemplateType(tmplType) {
		return nil, fmt.Errorf("invalid template type %q: must be wg, bird, or nft", tmplType)
	}

	if id == config.DefaultWgTemplateID || id == config.DefaultBirdTemplateID || id == config.DefaultNftTemplateID || id == "default" {
		return nil, fmt.Errorf("cannot create template with reserved ID %q", id)
	}

	cfg := m.store.Get()
	for _, existing := range cfg.Templates {
		if existing.ID == id {
			return nil, fmt.Errorf("template with ID %q already exists", id)
		}
	}

	if err := compiler.ValidateTemplate(tmplType, t.Content); err != nil {
		return nil, err
	}

	t.ID = id
	t.Name = name
	t.Type = tmplType
	t.Description = strings.TrimSpace(t.Description)
	t.IsBuiltin = false
	t.ModifiedAt = time.Now().UTC()

	cfg.Templates = append(cfg.Templates, t)
	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}
	return &t, nil
}

// UpdateTemplate updates an existing custom configuration template
func (m *Manager) UpdateTemplate(id string, t config.ConfigTemplate, expectedUpdatedAt ...*time.Time) (*config.ConfigTemplate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}

	if id == config.DefaultWgTemplateID || id == config.DefaultBirdTemplateID || id == config.DefaultNftTemplateID || id == "default" {
		return nil, fmt.Errorf("cannot modify system default template %q", id)
	}

	name := strings.TrimSpace(t.Name)
	if name == "" {
		return nil, errors.New("template name is required")
	}

	_, _ = m.store.CheckFileModified()
	cfg := m.store.Get()
	idx := -1
	for i, existing := range cfg.Templates {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, fmt.Errorf("template %q not found", id)
	}
	if err := checkCASTimestamp(cfg.Templates[idx].ModifiedAt, expectedUpdatedAt...); err != nil {
		return nil, err
	}

	tmplType := cfg.Templates[idx].Type
	if t.Type != "" {
		newType := strings.ToLower(strings.TrimSpace(t.Type))
		if !config.IsValidTemplateType(newType) {
			return nil, fmt.Errorf("invalid template type %q: must be wg, bird, or nft", newType)
		}
		tmplType = newType
	}

	if err := compiler.ValidateTemplate(tmplType, t.Content); err != nil {
		return nil, err
	}

	cfg.Templates[idx].Name = name
	cfg.Templates[idx].Type = tmplType
	cfg.Templates[idx].Description = strings.TrimSpace(t.Description)
	cfg.Templates[idx].Content = t.Content
	cfg.Templates[idx].ModifiedAt = time.Now().UTC()

	res := cfg.Templates[idx]
	if err := m.store.Save(cfg); err != nil {
		return nil, err
	}
	return &res, nil
}

// DeleteTemplate deletes a custom configuration template by ID
func (m *Manager) DeleteTemplate(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.vault.IsUnlocked() {
		return crypto.ErrVaultLocked
	}

	if id == config.DefaultWgTemplateID || id == config.DefaultBirdTemplateID || id == config.DefaultNftTemplateID || id == "default" {
		return fmt.Errorf("cannot delete system default template %q", id)
	}

	cfg := m.store.Get()

	// Check if template is currently in use by any node
	for _, n := range cfg.Nodes {
		if n.WgTemplate == id {
			return fmt.Errorf("cannot delete template %q: currently assigned as WireGuard template on node %s", id, n.Name)
		}
		if n.BirdTemplate == id {
			return fmt.Errorf("cannot delete template %q: currently assigned as BIRD template on node %s", id, n.Name)
		}
		if n.NftTemplate == id {
			return fmt.Errorf("cannot delete template %q: currently assigned as nftables template on node %s", id, n.Name)
		}
	}

	idx := -1
	for i, existing := range cfg.Templates {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("template %q not found", id)
	}

	cfg.Templates = append(cfg.Templates[:idx], cfg.Templates[idx+1:]...)
	return m.store.Save(cfg)
}

// executeAgentSyncAction handles applying sync actions via the connected Rust agent
func (m *Manager) executeAgentSyncAction(act config.SyncAction, res *config.SyncResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if !m.agentHub.IsConnected(act.NodeName) {
		res.Success = false
		res.Error = fmt.Sprintf("Node %s agent is not connected", act.NodeName)
		return
	}

	if act.Type == config.ActionSyncObfuscators {
		hash, err := m.SyncObfuscatorsToNode(act.NodeName)
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Failed to sync WireGuard obfuscators on %s: %v", act.NodeName, err)
			return
		}
		res.Success = true
		res.Output = fmt.Sprintf("Synchronized WireGuard obfuscators on %s", act.NodeName)
		if m.stateStore != nil {
			_ = m.stateStore.UpdateObfuscatorState(act.NodeName, act.Host, hash, time.Now())
		}
		return
	}

	if m.executeSSHKeySyncAction(act, res) {
		return
	}

	if act.Type == config.ActionSyncApp || act.Type == config.ActionDeleteApp {
		err := m.SyncAppsToNode(act.NodeName)
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Failed to sync app %s on %s: %v", act.Interface, act.NodeName, err)
			return
		}
		res.Success = true
		if act.Type == config.ActionDeleteApp {
			res.Output = fmt.Sprintf("Removed %s on %s", filepath.Base(act.TargetFile), act.NodeName)
			if m.agentHub != nil {
				cmdCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, _ = m.agentHub.SendCommand(cmdCtx, act.NodeName, &agentpb.CommandRequest{
					Command: &agentpb.CommandRequest_DeleteConfig{
						DeleteConfig: &agentpb.DeleteConfigFile{
							Path: act.TargetFile,
						},
					},
				})
				cancel()
			}

			isWholeAppDelete := strings.HasSuffix(act.TargetFile, ".service") ||
				strings.HasSuffix(act.TargetFile, "compose.yaml") ||
				strings.HasPrefix(act.TargetFile, "/etc/init.d/ezapp-") ||
				strings.HasPrefix(act.TargetFile, "/etc/ezscript/") ||
				strings.HasPrefix(act.TargetFile, "crontab:ezapp-")

			if isWholeAppDelete {
				_ = m.stateStore.RemoveAppState(act.NodeName, act.Interface)
				m.removeAppStatus(act.NodeName, act.Interface)
				if m.agentHub != nil {
					m.agentHub.RemoveAppHash(act.NodeName, act.Interface)
					m.agentHub.RemoveAppFile(act.NodeName, act.TargetFile)
					m.agentHub.RemoveAppEnabled(act.NodeName, act.Interface)
				}
			} else {
				if m.agentHub != nil {
					m.agentHub.RemoveAppFile(act.NodeName, act.TargetFile)
				}
				specs, err := m.BuildAppSpecsForNode(act.NodeName)
				if err == nil {
					for _, s := range specs {
						if s.Name == act.Interface {
							_ = m.stateStore.UpdateAppState(act.NodeName, act.Host, s.Name, s.Sha256Hash, time.Now())
							_ = m.stateStore.UpdateAppArtifactState(act.NodeName, act.Host, s.Name, apps.ComputeAppArtifactHash(s), time.Now())
							if m.agentHub != nil {
								m.agentHub.SetAppHash(act.NodeName, s.Name, s.Sha256Hash)
							}
							break
						}
					}
				}
			}
		} else {
			res.Output = fmt.Sprintf("Synchronized %s on %s", filepath.Base(act.TargetFile), act.NodeName)
			specs, err := m.BuildAppSpecsForNode(act.NodeName)
			if err == nil {
				for _, s := range specs {
					if s.Name == act.Interface {
						_ = m.stateStore.UpdateAppState(act.NodeName, act.Host, s.Name, s.Sha256Hash, time.Now())
						_ = m.stateStore.UpdateAppArtifactState(act.NodeName, act.Host, s.Name, apps.ComputeAppArtifactHash(s), time.Now())
						_ = m.stateStore.UpdateAppEnabledState(act.NodeName, act.Host, s.Name, s.Enabled)
						if m.agentHub != nil {
							m.agentHub.SetAppHash(act.NodeName, s.Name, s.Sha256Hash)
							m.agentHub.SetAppEnabled(act.NodeName, s.Name, s.Enabled)
							m.agentHub.SetAppFile(act.NodeName, act.TargetFile, agent.ProbeConfigFile{
								Path:    act.TargetFile,
								Content: act.FileContent,
								Hash:    config.HashConfig(compiler.NormalizeConfig(act.FileContent)),
							})
						}
						break
					}
				}
			}
		}
		return
	}

	fileMode := uint32(0644)
	if act.Type == config.ActionSyncNftablesConfig || strings.HasSuffix(act.TargetFile, ".nft") || strings.HasSuffix(act.TargetFile, ".sh") {
		fileMode = 0755
	} else if act.Type == config.ActionSyncConfig {
		fileMode = 0600
	}

	var hosts []*agentpb.HostRecord
	if act.Type == config.ActionSyncHosts {
		hosts = m.buildHostRecordsForNode(act.NodeName)
	}

	syncCmd := &agentpb.SyncActionCmd{
		ActionType:    string(act.Type),
		InterfaceName: act.Interface,
		TargetFile:    act.TargetFile,
		FileContent:   []byte(act.FileContent),
		FileMode:      fileMode,
		Hosts:         hosts,
		Description:   act.Description,
		DiffStatus:    act.DiffStatus,
	}

	cmdResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
		Command: &agentpb.CommandRequest_SyncAction{
			SyncAction: syncCmd,
		},
	})

	// If agent supports SyncActionCmd (not returning "unknown command" error)
	if err == nil && cmdResp != nil && (cmdResp.Success || !strings.Contains(cmdResp.Stderr, "unknown command")) {
		if !cmdResp.Success {
			res.Success = false
			res.Error = cmdResp.Stderr
			if res.Error == "" {
				res.Error = cmdResp.Stdout
			}
			return
		}

		res.Success = true
		res.Output = cmdResp.Stdout

		switch act.Type {
		case config.ActionDeleteConfig, config.ActionDownInterface:
			_ = m.stateStore.RemoveInterface(act.NodeName, act.Interface)
		case config.ActionSyncHosts:
			hash := config.HashHostsBlock(act.FileContent)
			_ = m.stateStore.UpdateHostsState(act.NodeName, act.Host, hash, time.Now())
		case config.ActionSyncRoaConfig:
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateRoaState(act.NodeName, act.Host, act.TargetFile, hash, time.Now())
		case config.ActionSyncBirdConfig:
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateBirdState(act.NodeName, act.Host, hash, time.Now())
		case config.ActionSyncNftablesConfig:
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateNftablesState(act.NodeName, act.Host, hash, time.Now())
		default:
			hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
			_ = m.stateStore.UpdateInterface(act.NodeName, act.Host, config.StateInterface{
				Name:       act.Interface,
				TargetFile: act.TargetFile,
				ConfigHash: hash,
				Status:     "active",
				AppliedAt:  time.Now(),
			})
		}
		return
	}

	// Fallback for older agents that do not recognize SyncActionCmd
	// 1. Delete / Down interface
	if act.Type == config.ActionDeleteConfig || act.Type == config.ActionDownInterface {
		cmdResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_ManageIface{
				ManageIface: &agentpb.ManageInterface{
					InterfaceName: act.Interface,
					Action:        agentpb.ManageInterface_DELETE,
					ConfigFile:    act.TargetFile,
				},
			},
		})
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Agent command failed: %v", err)
			return
		}
		if !cmdResp.Success {
			res.Success = false
			res.Error = fmt.Sprintf("Failed to delete interface %s: %s", act.Interface, cmdResp.Stderr)
			return
		}
		res.Success = true
		_ = m.stateStore.RemoveInterface(act.NodeName, act.Interface)
		return
	}

	// Hosts file update
	if act.Type == config.ActionSyncHosts {
		records := m.buildHostRecordsForNode(act.NodeName)
		cmdResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_SyncHosts{
				SyncHosts: &agentpb.SyncHostsCmd{
					Hosts: records,
				},
			},
		})
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Agent sync hosts failed: %v", err)
			return
		}
		if !cmdResp.Success {
			res.Success = false
			res.Error = fmt.Sprintf("Failed to update hosts on %s: %s", act.NodeName, cmdResp.Stderr)
			return
		}
		res.Success = true
		res.Output = cmdResp.Stdout
		hash := config.HashHostsBlock(act.FileContent)
		_ = m.stateStore.UpdateHostsState(act.NodeName, act.Host, hash, time.Now())
		return
	}

	// 2. Write file
	fileMode = uint32(0644)
	if act.Type == config.ActionSyncNftablesConfig || strings.HasSuffix(act.TargetFile, ".nft") || strings.HasSuffix(act.TargetFile, ".sh") {
		fileMode = 0755
	} else if act.Type == config.ActionSyncConfig {
		fileMode = 0600
	}

	fileResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
		Command: &agentpb.CommandRequest_ApplyConfig{
			ApplyConfig: &agentpb.ApplyConfigFile{
				Path:     act.TargetFile,
				Content:  []byte(act.FileContent),
				FileMode: fileMode,
			},
		},
	})
	if err != nil {
		res.Success = false
		res.Error = fmt.Sprintf("Agent file write failed: %v", err)
		return
	}
	if !fileResp.Success {
		res.Success = false
		res.Error = fmt.Sprintf("Failed to write config (%s): %s", act.TargetFile, fileResp.Stderr)
		return
	}

	// 3. Post-action service reload depending on type
	switch act.Type {
	case config.ActionSyncRoaConfig:
		reloadResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_ReloadBird{
				ReloadBird: &agentpb.ReloadBirdCmd{},
			},
		})
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Agent BIRD reload failed: %v", err)
			return
		}
		if !reloadResp.Success {
			res.Success = false
			res.Error = fmt.Sprintf("BIRD reload failed: %s %s", reloadResp.Stderr, reloadResp.Stdout)
			return
		}
		res.Success = true
		res.Output = reloadResp.Stdout
		hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
		_ = m.stateStore.UpdateRoaState(act.NodeName, act.Host, act.TargetFile, hash, time.Now())

	case config.ActionSyncBirdConfig:
		reloadResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_ReloadBird{
				ReloadBird: &agentpb.ReloadBirdCmd{},
			},
		})
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Agent BIRD reload failed: %v", err)
			return
		}
		if !reloadResp.Success {
			res.Success = false
			res.Error = fmt.Sprintf("BIRD reload failed: %s %s", reloadResp.Stderr, reloadResp.Stdout)
			return
		}
		res.Success = true
		res.Output = reloadResp.Stdout
		hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
		_ = m.stateStore.UpdateBirdState(act.NodeName, act.Host, hash, time.Now())

	case config.ActionSyncNftablesConfig:
		nftResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_ApplyNft{
				ApplyNft: &agentpb.ApplyNftablesCmd{
					ScriptPath: act.TargetFile,
				},
			},
		})
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Agent nftables apply failed: %v", err)
			return
		}
		if !nftResp.Success {
			res.Success = false
			res.Error = fmt.Sprintf("nftables apply failed: %s %s", nftResp.Stderr, nftResp.Stdout)
			return
		}
		res.Success = true
		res.Output = nftResp.Stdout
		hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
		_ = m.stateStore.UpdateNftablesState(act.NodeName, act.Host, hash, time.Now())

	default:
		// WireGuard interface sync/up
		wgResp, err := m.agentHub.SendCommand(ctx, act.NodeName, &agentpb.CommandRequest{
			Command: &agentpb.CommandRequest_ManageIface{
				ManageIface: &agentpb.ManageInterface{
					InterfaceName: act.Interface,
					Action:        agentpb.ManageInterface_SYNC_WG,
					ConfigFile:    act.TargetFile,
				},
			},
		})
		if err != nil {
			res.Success = false
			res.Error = fmt.Sprintf("Agent WireGuard reload failed: %v", err)
			return
		}
		if !wgResp.Success {
			res.Success = false
			res.Error = fmt.Sprintf("WireGuard reload failed: %s", wgResp.Stderr)
			return
		}
		res.Success = true
		res.Output = wgResp.Stdout
		hash := config.HashConfig(compiler.NormalizeConfig(act.FileContent))
		_ = m.stateStore.UpdateInterface(act.NodeName, act.Host, config.StateInterface{
			Name:       act.Interface,
			TargetFile: act.TargetFile,
			ConfigHash: hash,
			Status:     "active",
			AppliedAt:  time.Now(),
		})
	}
}

// GenerateAgentToken creates or rotates the agent auth token for a node and sets its mode to "agent"
func (m *Manager) GenerateAgentToken(nodeName string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return "", errors.New("config not loaded")
	}

	var found *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			found = &cfg.Nodes[i]
			break
		}
	}
	if found == nil {
		return "", ErrNodeNotFound
	}

	token := agent.GenerateToken()
	found.AgentToken = token
	found.Mode = "agent"
	found.ModifiedAt = time.Now().UTC()

	if err := m.store.Save(cfg); err != nil {
		return "", err
	}
	return token, nil
}

// SetNodeMode sets the operation mode of a node (e.g. "agent" or "ssh")
func (m *Manager) SetNodeMode(nodeName string, mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg := m.store.Get()
	if cfg == nil {
		return errors.New("config not loaded")
	}

	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			if cfg.Nodes[i].Mode != mode {
				cfg.Nodes[i].Mode = mode
				cfg.Nodes[i].ModifiedAt = time.Now().UTC()
				return m.store.Save(cfg)
			}
			return nil
		}
	}
	return ErrNodeNotFound
}

// FindNodeByAgentToken finds a node matching the provided agent token
func (m *Manager) FindNodeByAgentToken(token string) *config.Node {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	if cfg == nil {
		return nil
	}
	tokenBytes := []byte(token)
	for _, n := range cfg.Nodes {
		if n.AgentToken != "" && subtle.ConstantTimeCompare([]byte(n.AgentToken), tokenBytes) == 1 {
			copyNode := n
			return &copyNode
		}
	}
	return nil
}

// ValidateAgentToken checks if the token is valid for a given node
func (m *Manager) ValidateAgentToken(nodeName, token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	cfg := m.store.Get()
	if cfg == nil {
		return false
	}
	tokenBytes := []byte(token)
	for _, n := range cfg.Nodes {
		if n.Name == nodeName {
			return n.AgentToken != "" && subtle.ConstantTimeCompare([]byte(n.AgentToken), tokenBytes) == 1
		}
	}
	return false
}

// UninstallAgent removes the agent configuration and records for a node from the easy42 backend,
// closes any active agent connection, and attempts in the background (best effort)
// to clean up agent service and files via SSH if the node has SSH configured.
func (m *Manager) UninstallAgent(nodeName string) error {
	m.mu.Lock()
	cfg := m.store.Get()
	if cfg == nil {
		m.mu.Unlock()
		return errors.New("config not loaded")
	}

	var found *config.Node
	for i := range cfg.Nodes {
		if cfg.Nodes[i].Name == nodeName {
			found = &cfg.Nodes[i]
			break
		}
	}
	if found == nil {
		m.mu.Unlock()
		return ErrNodeNotFound
	}

	host := found.Host

	// 1. Remove agent record from easy42 backend configuration
	found.Mode = "ssh"
	found.AgentToken = ""
	found.AgentVersion = ""
	found.AgentLastSeen = time.Time{}
	found.ModifiedAt = time.Now().UTC()

	if err := m.store.Save(cfg); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	// 2. Disconnect active agent connection & remove telemetry in agent hub
	if m.agentHub != nil {
		m.agentHub.RemoveNode(nodeName)
	}

	// 3. Remove agent info record from SQLite state store
	if m.stateStore != nil {
		_ = m.stateStore.DeleteNodeInfo(nodeName)
	}

	// 4. Trigger node status refresh in easy42 backend
	go func() {
		_, _ = m.RefreshNodeStatus(nodeName)
	}()

	// 5. Try to ssh to node and remove agent files & system service in background (best effort)
	if host != "" && host != "none" {
		go func(targetHost, targetName string) {
			client, _, err := m.pool.GetClient(targetHost)
			if err != nil {
				return
			}
			cleanupCmd := `sh -c '
if command -v systemctl >/dev/null 2>&1; then
    systemctl stop easy42-agent 2>/dev/null || true
    systemctl disable easy42-agent 2>/dev/null || true
    rm -f /etc/systemd/system/easy42-agent.service 2>/dev/null || true
    systemctl daemon-reload 2>/dev/null || true
fi
if command -v rc-service >/dev/null 2>&1; then
    rc-service easy42-agent stop 2>/dev/null || true
    rc-update del easy42-agent default 2>/dev/null || true
fi
if [ -x /etc/init.d/easy42-agent ]; then
    /etc/init.d/easy42-agent stop 2>/dev/null || true
    /etc/init.d/easy42-agent disable 2>/dev/null || true
    rm -f /etc/init.d/easy42-agent 2>/dev/null || true
fi
killall easy42-agent 2>/dev/null || true
rm -f /usr/local/bin/easy42-agent /usr/bin/easy42-agent 2>/dev/null || true
rm -f /etc/easy42/agent.json 2>/dev/null || true
'`
			_, _ = ssh.RunCommand(client, cleanupCmd)
		}(host, nodeName)
	}

	return nil
}

// GetOSInfo returns the reported OS info for a node from the agent hub
func (m *Manager) GetOSInfo(nodeName string) string {
	if m.agentHub != nil {
		return m.agentHub.GetOSInfo(nodeName)
	}
	return ""
}

// GetInitSystem returns the init system reported by a node agent
// ("systemd", "procd" or "openrc"), or "" when unknown.
func (m *Manager) GetInitSystem(nodeName string) string {
	if m.agentHub != nil {
		return m.agentHub.GetInitSystem(nodeName)
	}
	return ""
}
