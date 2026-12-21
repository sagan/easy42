package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	agentpb "easy42/internal/agent/proto"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"
)

// AgentConnection represents an active WebSocket session with a remote agent
type AgentConnection struct {
	nodeName string

	metaMu       sync.RWMutex
	agentVersion string
	osInfo       string
	initSystem   string
	hostname     string
	hostsHash    string
	disableApps  bool
	remoteIP     string

	ws        *websocket.Conn
	hub       *Hub
	sendMu    sync.Mutex
	closeOnce sync.Once
	closed    chan struct{}

	seq uint64

	// Pending command requests: request_id -> chan *agentpb.CommandResponse
	pendingMu sync.Mutex
	pending   map[string]chan *agentpb.CommandResponse
}

// NewConnection creates a new AgentConnection
func NewConnection(nodeName string, ws *websocket.Conn, hub *Hub) *AgentConnection {
	return &AgentConnection{
		nodeName: nodeName,
		ws:       ws,
		hub:      hub,
		closed:   make(chan struct{}),
		pending:  make(map[string]chan *agentpb.CommandResponse),
	}
}

// NodeName returns the connected node name
func (c *AgentConnection) NodeName() string {
	return c.nodeName
}

// AgentVersion returns the reported agent version
func (c *AgentConnection) AgentVersion() string {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.agentVersion
}

// Hostname returns the reported agent hostname
func (c *AgentConnection) Hostname() string {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.hostname
}

// OSInfo returns the reported operating system info
func (c *AgentConnection) OSInfo() string {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.osInfo
}

// InitSystem returns the init system reported by the agent ("systemd", "procd" or "openrc").
// It is empty for agents that predate the field.
func (c *AgentConnection) InitSystem() string {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.initSystem
}

// HostsHash returns the latest reported hosts easy42 block SHA-256 hash
func (c *AgentConnection) HostsHash() string {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.hostsHash
}

// DisableApps returns whether the agent disabled app management
func (c *AgentConnection) DisableApps() bool {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.disableApps
}

// SetRemoteIP sets the real-time remote IP address detected for this connection.
// Stored in memory only on the active connection and never persisted.
func (c *AgentConnection) SetRemoteIP(ip string) {
	c.metaMu.Lock()
	defer c.metaMu.Unlock()
	c.remoteIP = ip
}

// RemoteIP returns the real-time remote IP address detected for this connection.
func (c *AgentConnection) RemoteIP() string {
	c.metaMu.RLock()
	defer c.metaMu.RUnlock()
	return c.remoteIP
}

// Close closes the WebSocket connection gracefully
func (c *AgentConnection) Close() {
	c.closeOnce.Do(func() {
		close(c.closed)
		_ = c.ws.Close()
		c.hub.Unregister(c)

		c.pendingMu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
	})
}

// SendMessage serializes and sends an AgentMessage over WebSocket
func (c *AgentConnection) SendMessage(msg *agentpb.AgentMessage) error {
	msg.Seq = atomic.AddUint64(&c.seq, 1)
	msg.Timestamp = time.Now().UnixMilli()

	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal agent message: %w", err)
	}

	c.sendMu.Lock()
	defer c.sendMu.Unlock()

	c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.ws.WriteMessage(websocket.BinaryMessage, data)
}

// SendCommand sends a CommandRequest and waits for the matching CommandResponse
func (c *AgentConnection) SendCommand(ctx context.Context, cmd *agentpb.CommandRequest) (*agentpb.CommandResponse, error) {
	if cmd.RequestId == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		cmd.RequestId = hex.EncodeToString(b)
	}

	respCh := make(chan *agentpb.CommandResponse, 1)

	c.pendingMu.Lock()
	c.pending[cmd.RequestId] = respCh
	c.pendingMu.Unlock()

	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, cmd.RequestId)
		c.pendingMu.Unlock()
	}()

	msg := &agentpb.AgentMessage{
		Payload: &agentpb.AgentMessage_CommandReq{
			CommandReq: cmd,
		},
	}

	if err := c.SendMessage(msg); err != nil {
		return nil, fmt.Errorf("failed to send command to agent: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closed:
		return nil, fmt.Errorf("agent connection closed")
	case resp, ok := <-respCh:
		if !ok || resp == nil {
			return nil, fmt.Errorf("connection closed before response received")
		}
		return resp, nil
	}
}

// ReadLoop processes incoming messages from the agent WebSocket
func (c *AgentConnection) ReadLoop() {
	defer c.Close()

	// Configure ping/pong handling
	c.ws.SetReadLimit(16 * 1024 * 1024) // 16MB max message
	_ = c.ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.ws.SetPongHandler(func(string) error {
		_ = c.ws.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		msgType, data, err := c.ws.ReadMessage()
		if err != nil {
			break
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(60 * time.Second))

		if msgType != websocket.BinaryMessage {
			continue
		}

		var msg agentpb.AgentMessage
		if err := proto.Unmarshal(data, &msg); err != nil {
			continue
		}

		c.handleIncomingMessage(&msg)
	}
}

func (c *AgentConnection) handleIncomingMessage(msg *agentpb.AgentMessage) {
	switch payload := msg.Payload.(type) {
	case *agentpb.AgentMessage_RegisterReq:
		req := payload.RegisterReq
		c.metaMu.Lock()
		c.agentVersion = req.AgentVersion
		c.osInfo = req.OsInfo
		c.initSystem = req.InitSystem
		c.hostname = req.Hostname
		c.hostsHash = req.HostsHash
		c.disableApps = req.DisableApps
		c.metaMu.Unlock()
		// Persist the registration metadata so it stays available while the
		// agent is offline (e.g. after a server restart, before reconnect).
		// Registry-only data (collected SSH keys and the hashes of the managed
		// SSH key files) is carried over from the previous cache entry.
		meta := NodeMeta{
			AgentVersion: req.AgentVersion,
			OSInfo:       req.OsInfo,
			InitSystem:   req.InitSystem,
			Hostname:     req.Hostname,
			HostsHash:    req.HostsHash,
			DisableApps:  req.DisableApps,
		}
		if prev := c.hub.GetNodeMeta(c.nodeName); prev != nil {
			meta.SSHKeys = prev.SSHKeys
			meta.SSHKeyFileHashes = prev.SSHKeyFileHashes
		}
		c.hub.SetNodeMeta(c.nodeName, meta)
		c.hub.RecordLiveReport(c.nodeName)

		// Acknowledge registration
		_ = c.SendMessage(&agentpb.AgentMessage{
			Payload: &agentpb.AgentMessage_RegisterResp{
				RegisterResp: &agentpb.RegisterResponse{
					Success:               true,
					TelemetryIntervalSecs: 10,
				},
			},
		})
		c.hub.NotifyRegister(c)

	case *agentpb.AgentMessage_Heartbeat:
		if payload.Heartbeat.HostsHash != "" {
			c.metaMu.Lock()
			c.hostsHash = payload.Heartbeat.HostsHash
			c.metaMu.Unlock()
			c.hub.UpdateHostsHash(c.nodeName, payload.Heartbeat.HostsHash)
		}
		// Heartbeat response
		_ = c.SendMessage(&agentpb.AgentMessage{
			Payload: &agentpb.AgentMessage_HeartbeatAck{
				HeartbeatAck: &agentpb.HeartbeatAck{
					ServerTime: time.Now().UnixMilli(),
				},
			},
		})
		c.hub.RecordHeartbeat(c.nodeName)

	case *agentpb.AgentMessage_Telemetry:
		c.metaMu.Lock()
		if payload.Telemetry.HostsHash != "" {
			c.hostsHash = payload.Telemetry.HostsHash
		}
		c.disableApps = payload.Telemetry.DisableApps
		c.metaMu.Unlock()
		c.hub.RecordLiveReport(c.nodeName)
		c.hub.UpdateTelemetry(c.nodeName, payload.Telemetry)

	case *agentpb.AgentMessage_CommandResp:
		resp := payload.CommandResp
		c.pendingMu.Lock()
		if ch, exists := c.pending[resp.RequestId]; exists {
			delete(c.pending, resp.RequestId)
			select {
			case ch <- resp:
			default:
			}
		}
		c.pendingMu.Unlock()

	case *agentpb.AgentMessage_CronTaskReport:
		c.hub.RecordCronTaskReport(c.nodeName, payload.CronTaskReport)
	}
}

// SyncCronTasks sends the full set of cron tasks to the connected agent
func (c *AgentConnection) SyncCronTasks(tasks []*agentpb.CronTaskSpec) error {
	msg := &agentpb.AgentMessage{
		Payload: &agentpb.AgentMessage_SyncCronTasks{
			SyncCronTasks: &agentpb.SyncCronTasks{
				Tasks: tasks,
			},
		},
	}
	return c.SendMessage(msg)
}

// SyncHosts sends the full set of cluster hosts to the connected agent
func (c *AgentConnection) SyncHosts(hosts []*agentpb.HostRecord) error {
	msg := &agentpb.AgentMessage{
		Payload: &agentpb.AgentMessage_SyncHosts{
			SyncHosts: &agentpb.SyncHosts{
				Hosts: hosts,
			},
		},
	}
	return c.SendMessage(msg)
}

// SyncApps sends the full set of apps to the connected agent
func (c *AgentConnection) SyncApps(apps []*agentpb.AppSpec) error {
	msg := &agentpb.AgentMessage{
		Payload: &agentpb.AgentMessage_SyncApps{
			SyncApps: &agentpb.SyncApps{
				Apps: apps,
			},
		},
	}
	return c.SendMessage(msg)
}

// SyncObfuscators sends the full desired set of WireGuard obfuscator services to the connected agent
func (c *AgentConnection) SyncObfuscators(specs []*agentpb.ObfuscatorSpec) error {
	msg := &agentpb.AgentMessage{
		Payload: &agentpb.AgentMessage_SyncObfuscators{
			SyncObfuscators: &agentpb.SyncObfuscators{
				Obfuscators: specs,
			},
		},
	}
	return c.SendMessage(msg)
}
