package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ValidNodeNameRegex enforces alphanumeric characters, hyphens, and underscores
var ValidNodeNameRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// ConfigChangeJSONSchema provides the official JSON Schema (Draft-07) for easy42 config changes
const ConfigChangeJSONSchema = `{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "title": "Easy42ConfigChange",
  "description": "Strict JSON Schema for easy42 configuration change objects",
  "$ref": "#/definitions/ConfigPatch",
  "definitions": {
    "ConfigPatch": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "network_settings": { "$ref": "#/definitions/NetworkSettingsPatch" },
        "network_policies": {
          "type": "array",
          "items": { "$ref": "#/definitions/NetworkPolicy" }
        },
        "nodes": {
          "type": "array",
          "items": { "$ref": "#/definitions/NodePatch" }
        },
        "links": {
          "type": "array",
          "items": { "$ref": "#/definitions/LinkPatch" }
        },
        "apps": {
          "type": "array",
          "items": { "$ref": "#/definitions/AppPatch" }
        },
        "blocks": {
          "type": "array",
          "items": { "$ref": "#/definitions/Block" }
        },
        "dns": { "$ref": "#/definitions/DNSPatch" },
        "templates": {
          "type": "array",
          "items": { "$ref": "#/definitions/ConfigTemplate" }
        },
        "server_tasks": {
          "type": "array",
          "items": { "$ref": "#/definitions/ServerTaskConfig" }
        },
        "cron_tasks": {
          "type": "array",
          "items": { "$ref": "#/definitions/CronTask" }
        },
        "ssh_key_rules": {
          "type": "array",
          "items": { "$ref": "#/definitions/SSHKeyRule" }
        },
        "database": { "$ref": "#/definitions/DatabaseSettingsPatch" },
        "integrations": { "$ref": "#/definitions/IntegrationsSettingsPatch" }
      }
    },
    "NetworkSettingsPatch": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "name": { "type": "string" },
        "public_asn": { "type": "integer", "minimum": 1, "maximum": 4294967295 },
        "prefixes": { "type": "array", "items": { "type": "string" } },
        "disallowed_dn42_networks": { "type": "array", "items": { "type": "string" } },
        "disallowed_dn42_cidrs": { "type": "array", "items": { "type": "string" } },
        "flapalerted_address": { "type": "string" },
        "flapalerted_port": { "type": "integer", "minimum": 1, "maximum": 65535 },
        "flapalerted_asn": { "type": "integer", "minimum": 1, "maximum": 4294967295 },
        "flapalerted_url": { "type": "string" },
        "extra_hosts": { "type": "string" },
        "bird_import_filter": { "type": "string" },
        "bird_export_filter": { "type": "string" },
        "bird_pre_snippet": { "type": "string" },
        "bird_post_snippet": { "type": "string" }
      }
    },
    "NodePatch": {
      "type": "object",
      "required": ["name"],
      "additionalProperties": false,
      "properties": {
        "name": { "type": "string", "pattern": "^[a-zA-Z0-9_-]+$", "minLength": 1, "maxLength": 64 },
        "host": { "type": "string" },
        "is_external": { "type": "boolean" },
        "is_client": { "type": "boolean" },
        "client_parent": { "type": "string" },
        "client_allowed_ips": { "type": "array", "items": { "type": "string" } },
        "client_advertise_main_ip": { "type": "boolean" },
        "caption": { "type": "string" },
        "description": { "type": "string" },
        "note": { "type": "string" },
        "ip": { "type": "string" },
        "ip6": { "type": "string" },
        "external_ip": { "type": "string" },
        "external_ip6": { "type": "string" },
        "interface": { "type": "string" },
        "asn": { "type": "integer", "minimum": 1, "maximum": 4294967295 },
        "entrypoints": {
          "type": "array",
          "items": { "$ref": "#/definitions/EntrypointPatch" }
        },
        "tags": { "type": "array", "items": { "type": "string" } },
        "tags_add": { "type": "array", "items": { "type": "string" } },
        "tags_del": { "type": "array", "items": { "type": "string" } },
        "table": { "type": "integer", "minimum": 0, "maximum": 65535 },
        "external_table": { "type": "integer", "minimum": 0, "maximum": 65535 },
        "internet_table": { "type": "integer", "minimum": 0, "maximum": 65535 },
        "metric": { "type": ["integer", "null"] },
        "static_routes": { "type": "array", "items": { "type": "string" } },
        "static_routes_add": { "type": "array", "items": { "type": "string" } },
        "static_routes_del": { "type": "array", "items": { "type": "string" } },
        "routes": {
          "type": "array",
          "items": { "$ref": "#/definitions/KernelRouteRule" }
        },
        "config_hooks": {
          "type": "array",
          "items": { "$ref": "#/definitions/ConfigHook" }
        },
        "wg_template": { "type": "string" },
        "bird_template": { "type": "string" },
        "nft_template": { "type": "string" },
        "x": { "type": ["number", "null"] },
        "y": { "type": ["number", "null"] },
        "mode": { "type": "string", "enum": ["ssh", "agent", ""] },
        "enable_fa": { "type": "boolean" },
        "update_hosts": { "type": "boolean" },
        "enable_dynamic_bird_config": { "type": "boolean" }
      }
    },
    "EntrypointPatch": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "ip": { "type": "string" },
        "ports": { "type": "array" },
        "tags": { "type": "array", "items": { "type": "string" } },
        "mtu": { "type": "integer", "minimum": 0, "maximum": 9000 }
      }
    },
    "LinkPatch": {
      "type": "object",
      "required": ["from", "to"],
      "additionalProperties": false,
      "properties": {
        "type": { "type": "string", "enum": ["wireguard", "manual", ""] },
        "from": { "$ref": "#/definitions/LinkEndPatch" },
        "to": { "$ref": "#/definitions/LinkEndPatch" },
        "tags": { "type": "array", "items": { "type": "string" } },
        "tags_add": { "type": "array", "items": { "type": "string" } },
        "tags_del": { "type": "array", "items": { "type": "string" } },
        "assign_ipv4": { "type": "boolean" },
        "psk": { "type": "string" },
        "disable_bfd": { "type": "boolean" },
        "note": { "type": "string" }
      }
    },
    "LinkEndPatch": {
      "type": "object",
      "$comment": "neighbor_address is system-managed (derived from the peer's address); accepted for backward compatibility with legacy snippets but ignored during apply",
      "required": ["name"],
      "additionalProperties": false,
      "properties": {
        "name": { "type": "string", "pattern": "^[a-zA-Z0-9_-]+$", "minLength": 1 },
        "type": { "type": "string", "enum": ["wireguard", "manual", ""] },
        "interface": { "type": "string" },
        "address": { "type": "string" },
        "address4": { "type": "string" },
        "neighbor_address": { "type": "string" },
        "listen_port": { "type": "integer", "minimum": 0, "maximum": 65535 },
        "tag": { "type": "string" },
        "endpoint": { "type": "string" },
        "persistent_keepalive": { "type": "integer", "minimum": 0, "maximum": 3600 },
        "mtu": { "type": "integer", "minimum": 0, "maximum": 9000 },
        "use_ip": { "type": "boolean" },
        "policy": { "type": "string" },
        "cost": { "type": "integer", "minimum": 0 },
        "fwmark": { "type": "string" },
        "preference": { "type": ["integer", "null"] },
        "mark": { "type": "string" },
        "routing_policy": { "type": "string" },
        "add_paths": { "type": "string" },
        "note": { "type": "string" },
        "obfuscator": { "type": "string", "enum": ["none", "phantun_client", "phantun_server", ""] },
        "obfuscator_parameters": { "$ref": "#/definitions/ObfuscatorParameters" }
      }
    },
    "ObfuscatorParameters": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "local_port": { "type": "integer", "minimum": 1, "maximum": 65535 },
        "server_port": { "type": "integer", "minimum": 1, "maximum": 65535 },
        "wireguard_port": { "type": "integer", "minimum": 1, "maximum": 65535 },
        "tun_name": { "type": "string", "pattern": "^[A-Za-z0-9_.-]{1,15}$" },
        "tun_local": { "type": "string" },
        "tun_peer": { "type": "string" },
        "extra_args": { "type": "array", "items": { "type": "string" } }
      }
    },
    "DNSPatch": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "zone_id": { "type": "string" },
        "api_token": { "type": "string" },
        "base_domain": { "type": "string" },
        "publish_ipv6_own_name": { "type": "boolean" }
      }
    },
    "DatabaseSettingsPatch": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "retention_days": { "type": "integer", "minimum": 1 },
        "raw_retention_days": { "type": "integer", "minimum": 1 }
      }
    },
    "IntegrationsSettingsPatch": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "prometheus_enabled": { "type": "boolean" },
        "prometheus_auth_token": { "type": "string" },
        "telegram_enabled": { "type": "boolean" },
        "telegram_bot_token": { "type": "string" },
        "telegram_admin_id": { "type": "integer" },
        "telegram_secret_token": { "type": "string" },
        "server_url": { "type": "string" }
      }
    },
    "NetworkPolicy": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "name": { "type": "string" },
        "description": { "type": "string" },
        "cost": { "type": "integer", "minimum": 0 },
        "local_networks": { "type": "array", "items": { "type": "string" } },
        "allowed_dst_cidrs": { "type": "array", "items": { "type": "string" } },
        "allowed_src_cidrs": { "type": "array", "items": { "type": "string" } },
        "disallowed_dst_cidrs": { "type": "array", "items": { "type": "string" } },
        "disallowed_src_cidrs": { "type": "array", "items": { "type": "string" } },
        "reject_internet": { "type": "boolean" },
        "filter_forward": { "type": "boolean" },
        "filter_input": { "type": "boolean" },
        "input_allow_icmp": { "type": "boolean" },
        "input_allow_icmp6": { "type": "boolean" },
        "input_tcp_ports": { "type": "array", "items": { "type": "string" } },
        "input_udp_ports": { "type": "array", "items": { "type": "string" } },
        "snat": {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "enabled": { "type": "boolean" },
            "condition": { "type": "string" },
            "target": { "type": "string" }
          }
        },
        "forward_snat": { "type": "boolean" },
        "forward_snat_target": { "type": "string" },
        "dscp_ingress": { "type": "string" },
        "dscp_egress": { "type": "string" },
        "block_ingress_new": { "type": "string", "enum": ["", "all", "forward"] },
        "ingress_new_whitelist": { "type": "array", "items": { "type": "string" } },
        "roa4": { "type": "string" },
        "roa6": { "type": "string" },
        "roa_strict": { "type": "boolean" },
        "fwmark": { "type": "string" },
        "preference": { "type": ["integer", "null"] },
        "mark": { "type": "string" },
        "routing_policy": { "type": "string", "enum": ["", "full", "stub", "receive_only", "advertise_only"] },
        "add_paths": { "type": "string", "enum": ["", "off", "on", "rx", "tx"] },
        "bird_import_filter": { "type": "string" },
        "bird_export_filter": { "type": "string" },
        "bird_pre_snippet": { "type": "string" },
        "bird_post_snippet": { "type": "string" }
      }
    },
    "Block": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "name": { "type": "string" },
        "color": { "type": "string" },
        "x": { "type": "number" },
        "y": { "type": "number" },
        "width": { "type": "number" },
        "height": { "type": "number" },
        "nodes": { "type": "array", "items": { "type": "string" } }
      }
    },
    "ConfigTemplate": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "name": { "type": "string" },
        "type": { "type": "string", "enum": ["wg", "bird", "nft"] },
        "description": { "type": "string" },
        "content": { "type": "string" }
      }
    },
    "ServerTaskConfig": {
      "type": "object",
      "required": ["id"],
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "cron_expr": { "type": "string" },
        "enabled": { "type": "boolean" }
      }
    },
    "CronTask": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "name": { "type": "string" },
        "description": { "type": "string" },
        "task_type": { "type": "string", "enum": ["ping", "tcp_ping", "http"] },
        "cron_expr": { "type": "string" },
        "selector": { "$ref": "#/definitions/NodeSelector" },
        "params": { "type": "object", "additionalProperties": { "type": "string" } },
        "timeout_sec": { "type": "integer", "minimum": 1, "maximum": 60 },
        "enabled": { "type": "boolean" }
      }
    },
    "KernelRouteRule": {
      "type": "object",
      "additionalProperties": false,
      "required": ["table", "prefixes"],
      "properties": {
        "table": { "type": "integer", "minimum": 0 },
        "prefixes": { "type": "array", "items": { "type": "string" } }
      }
    },
    "ConfigHook": {
      "type": "object",
      "additionalProperties": false,
      "required": ["type", "content"],
      "properties": {
        "type": { "type": "string" },
        "target": { "type": "string" },
        "content": { "type": "string" }
      }
    },
    "ArtifactFile": {
      "type": "object",
      "required": ["name", "target_path"],
      "additionalProperties": false,
      "properties": {
        "name": { "type": "string" },
        "extract_path": { "type": "string" },
        "target_path": { "type": "string" },
        "file_mode": { "type": "integer" },
        "pull_policy": { "type": "string" }
      }
    },
    "ArtifactResolver": {
      "type": "object",
      "required": ["type", "repo"],
      "additionalProperties": false,
      "properties": {
        "type": { "type": "string" },
        "repo": { "type": "string" },
        "version": { "type": "string" },
        "asset_pattern": { "type": "string" }
      }
    },
    "ArtifactSpec": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "url": { "type": "string" },
        "resolver": { "$ref": "#/definitions/ArtifactResolver" },
        "arch_mapping": {
          "type": "object",
          "additionalProperties": { "type": "string" }
        },
        "checksums": {
          "type": "object",
          "additionalProperties": { "type": "string" }
        },
        "checksum_url": { "type": "string" },
        "files": {
          "type": "array",
          "items": { "$ref": "#/definitions/ArtifactFile" }
        }
      }
    },
    "NodeSelector": {
      "type": "object",
      "description": "Node selector object. Empty ({}) matches no node; use {\"all\": \"1\"} to target every managed node.",
      "additionalProperties": { "type": "string" }
    },
    "SSHKeyRule": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "type": { "type": "string", "enum": ["known_hosts", "authorized_keys", "all"] },
        "src_selector": { "$ref": "#/definitions/NodeSelector" },
        "source_keys": { "type": "string" },
        "dst_selector": { "$ref": "#/definitions/NodeSelector" },
        "enabled": { "type": "boolean" }
      }
    },
    "AppPatch": {
      "type": "object",
      "required": ["name"],
      "additionalProperties": false,
      "properties": {
        "id": { "type": "string" },
        "name": { "type": "string", "pattern": "^[a-zA-Z0-9_-]+$", "minLength": 1, "maxLength": 64 },
        "description": { "type": "string" },
        "group": { "type": "string" },
        "tags": { "type": "array", "items": { "type": "string" } },
        "tags_add": { "type": "array", "items": { "type": "string" } },
        "tags_del": { "type": "array", "items": { "type": "string" } },
        "note": { "type": "string" },
        "url": { "type": "string" },
        "version": { "type": "string" },
        "app_type": { "type": "string", "enum": ["docker", "systemd", "cron"] },
        "main_content": { "type": "string" },
        "env_content": { "type": "string" },
        "files": {
          "type": "object",
          "additionalProperties": { "type": "string" }
        },
        "artifact": { "$ref": "#/definitions/ArtifactSpec" },
        "selector": { "$ref": "#/definitions/NodeSelector" },
        "published": { "type": "boolean" },
        "enabled": { "type": "boolean" }
      }
    }
  }
}`

// ConfigPatch represents the validated top-level patch object
type ConfigPatch struct {
	NetworkSettings *NetworkSettingsPatch      `json:"network_settings,omitempty" yaml:"network_settings,omitempty"`
	NetworkPolicies *[]NetworkPolicyPatch      `json:"network_policies,omitempty" yaml:"network_policies,omitempty"`
	Nodes           *[]NodePatch               `json:"nodes,omitempty" yaml:"nodes,omitempty"`
	Links           *[]LinkPatch               `json:"links,omitempty" yaml:"links,omitempty"`
	Apps            *[]AppPatch                `json:"apps,omitempty" yaml:"apps,omitempty"`
	Blocks          *[]BlockPatch              `json:"blocks,omitempty" yaml:"blocks,omitempty"`
	DNS             *DNSPatch                  `json:"dns,omitempty" yaml:"dns,omitempty"`
	Templates       *[]ConfigTemplatePatch     `json:"templates,omitempty" yaml:"templates,omitempty"`
	ServerTasks     *[]ServerTaskPatch         `json:"server_tasks,omitempty" yaml:"server_tasks,omitempty"`
	CronTasks       *[]CronTaskPatch           `json:"cron_tasks,omitempty" yaml:"cron_tasks,omitempty"`
	SSHKeyRules     *[]SSHKeyRulePatch         `json:"ssh_key_rules,omitempty" yaml:"ssh_key_rules,omitempty"`
	Database        *DatabaseSettingsPatch     `json:"database,omitempty" yaml:"database,omitempty"`
	Integrations    *IntegrationsSettingsPatch `json:"integrations,omitempty" yaml:"integrations,omitempty"`
}

// NetworkPolicyPatch holds partial changes to a network policy
type NetworkPolicyPatch struct {
	ID                  *string     `json:"id,omitempty" yaml:"id,omitempty"`
	Name                *string     `json:"name,omitempty" yaml:"name,omitempty"`
	Description         *string     `json:"description,omitempty" yaml:"description,omitempty"`
	Cost                *int        `json:"cost,omitempty" yaml:"cost,omitempty"`
	LocalNetworks       *[]string   `json:"local_networks,omitempty" yaml:"local_networks,omitempty"`
	AllowedDstCIDRs     *[]string   `json:"allowed_dst_cidrs,omitempty" yaml:"allowed_dst_cidrs,omitempty"`
	AllowedSrcCIDRs     *[]string   `json:"allowed_src_cidrs,omitempty" yaml:"allowed_src_cidrs,omitempty"`
	DisallowedDstCIDRs  *[]string   `json:"disallowed_dst_cidrs,omitempty" yaml:"disallowed_dst_cidrs,omitempty"`
	DisallowedSrcCIDRs  *[]string   `json:"disallowed_src_cidrs,omitempty" yaml:"disallowed_src_cidrs,omitempty"`
	RejectInternet      *bool       `json:"reject_internet,omitempty" yaml:"reject_internet,omitempty"`
	FilterForward       *bool       `json:"filter_forward,omitempty" yaml:"filter_forward,omitempty"`
	FilterInput         *bool       `json:"filter_input,omitempty" yaml:"filter_input,omitempty"`
	InputAllowICMP      *bool       `json:"input_allow_icmp,omitempty" yaml:"input_allow_icmp,omitempty"`
	InputAllowICMP6     *bool       `json:"input_allow_icmp6,omitempty" yaml:"input_allow_icmp6,omitempty"`
	InputTCPPorts       *[]string   `json:"input_tcp_ports,omitempty" yaml:"input_tcp_ports,omitempty"`
	InputUDPPorts       *[]string   `json:"input_udp_ports,omitempty" yaml:"input_udp_ports,omitempty"`
	SNAT                *SNATConfig `json:"snat,omitempty" yaml:"snat,omitempty"`
	ForwardSNAT         *bool       `json:"forward_snat,omitempty" yaml:"forward_snat,omitempty"`
	ForwardSNATTarget   *string     `json:"forward_snat_target,omitempty" yaml:"forward_snat_target,omitempty"`
	DSCPIngress         *string     `json:"dscp_ingress,omitempty" yaml:"dscp_ingress,omitempty"`
	DSCPEgress          *string     `json:"dscp_egress,omitempty" yaml:"dscp_egress,omitempty"`
	BlockIngressNew     *string     `json:"block_ingress_new,omitempty" yaml:"block_ingress_new,omitempty"`
	IngressNewWhitelist *[]string   `json:"ingress_new_whitelist,omitempty" yaml:"ingress_new_whitelist,omitempty"`
	ROA4                *string     `json:"roa4,omitempty" yaml:"roa4,omitempty"`
	ROA6                *string     `json:"roa6,omitempty" yaml:"roa6,omitempty"`
	ROAStrict           *bool       `json:"roa_strict,omitempty" yaml:"roa_strict,omitempty"`
	Fwmark              *string     `json:"fwmark,omitempty" yaml:"fwmark,omitempty"`
	Preference          *int        `json:"preference,omitempty" yaml:"preference,omitempty"`
	Mark                *string     `json:"mark,omitempty" yaml:"mark,omitempty"`
	RoutingPolicy       *string     `json:"routing_policy,omitempty" yaml:"routing_policy,omitempty"`
	AddPaths            *string     `json:"add_paths,omitempty" yaml:"add_paths,omitempty"`
	BirdImportFilter    *string     `json:"bird_import_filter,omitempty" yaml:"bird_import_filter,omitempty"`
	BirdExportFilter    *string     `json:"bird_export_filter,omitempty" yaml:"bird_export_filter,omitempty"`
	BirdPreSnippet      *string     `json:"bird_pre_snippet,omitempty" yaml:"bird_pre_snippet,omitempty"`
	BirdPostSnippet     *string     `json:"bird_post_snippet,omitempty" yaml:"bird_post_snippet,omitempty"`
}

// BlockPatch holds partial changes to a topology block
type BlockPatch struct {
	ID     *string   `json:"id,omitempty" yaml:"id,omitempty"`
	Name   *string   `json:"name,omitempty" yaml:"name,omitempty"`
	Color  *string   `json:"color,omitempty" yaml:"color,omitempty"`
	X      *float64  `json:"x,omitempty" yaml:"x,omitempty"`
	Y      *float64  `json:"y,omitempty" yaml:"y,omitempty"`
	Width  *float64  `json:"width,omitempty" yaml:"width,omitempty"`
	Height *float64  `json:"height,omitempty" yaml:"height,omitempty"`
	Nodes  *[]string `json:"nodes,omitempty" yaml:"nodes,omitempty"`
}

// ConfigTemplatePatch holds partial changes to a config template
type ConfigTemplatePatch struct {
	ID          *string `json:"id,omitempty" yaml:"id,omitempty"`
	Name        *string `json:"name,omitempty" yaml:"name,omitempty"`
	Type        *string `json:"type,omitempty" yaml:"type,omitempty"`
	Description *string `json:"description,omitempty" yaml:"description,omitempty"`
	Content     *string `json:"content,omitempty" yaml:"content,omitempty"`
}

// ServerTaskPatch holds partial changes to a predefined server task
type ServerTaskPatch struct {
	ID       string  `json:"id" yaml:"id"`
	CronExpr *string `json:"cron_expr,omitempty" yaml:"cron_expr,omitempty"`
	Enabled  *bool   `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// CronTaskPatch holds partial changes to a cron task
type CronTaskPatch struct {
	ID          *string            `json:"id,omitempty" yaml:"id,omitempty"`
	Name        *string            `json:"name,omitempty" yaml:"name,omitempty"`
	Description *string            `json:"description,omitempty" yaml:"description,omitempty"`
	TaskType    *string            `json:"task_type,omitempty" yaml:"task_type,omitempty"`
	CronExpr    *string            `json:"cron_expr,omitempty" yaml:"cron_expr,omitempty"`
	Selector    *map[string]string `json:"selector,omitempty" yaml:"selector,omitempty"`
	Params      *map[string]string `json:"params,omitempty" yaml:"params,omitempty"`
	TimeoutSec  *int               `json:"timeout_sec,omitempty" yaml:"timeout_sec,omitempty"`
	Enabled     *bool              `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// SSHKeyRulePatch holds partial changes to an SSH key rule
type SSHKeyRulePatch struct {
	ID          *string            `json:"id,omitempty" yaml:"id,omitempty"`
	Type        *string            `json:"type,omitempty" yaml:"type,omitempty"`
	SrcSelector *map[string]string `json:"src_selector,omitempty" yaml:"src_selector,omitempty"`
	SourceKeys  *string            `json:"source_keys,omitempty" yaml:"source_keys,omitempty"`
	DstSelector *map[string]string `json:"dst_selector,omitempty" yaml:"dst_selector,omitempty"`
	Enabled     *bool              `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// AppPatch holds partial changes to an app
type AppPatch struct {
	ID          *string            `json:"id,omitempty" yaml:"id,omitempty"`
	Name        string             `json:"name" yaml:"name"`
	Description *string            `json:"description,omitempty" yaml:"description,omitempty"`
	Group       *string            `json:"group,omitempty" yaml:"group,omitempty"`
	Tags        *[]string          `json:"tags,omitempty" yaml:"tags,omitempty"`
	TagsAdd     *[]string          `json:"tags_add,omitempty" yaml:"tags_add,omitempty"`
	TagsDel     *[]string          `json:"tags_del,omitempty" yaml:"tags_del,omitempty"`
	Note        *string            `json:"note,omitempty" yaml:"note,omitempty"`
	URL         *string            `json:"url,omitempty" yaml:"url,omitempty"`
	Version     *string            `json:"version,omitempty" yaml:"version,omitempty"`
	AppType     *string            `json:"app_type,omitempty" yaml:"app_type,omitempty"`
	MainContent *string            `json:"main_content,omitempty" yaml:"main_content,omitempty"`
	EnvContent  *string            `json:"env_content,omitempty" yaml:"env_content,omitempty"`
	Files       *map[string]string `json:"files,omitempty" yaml:"files,omitempty"`
	Artifact    *ArtifactSpec      `json:"artifact,omitempty" yaml:"artifact,omitempty"`
	Selector    *map[string]string `json:"selector,omitempty" yaml:"selector,omitempty"`
	Published   *bool              `json:"published,omitempty" yaml:"published,omitempty"`
	Enabled     *bool              `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// NetworkSettingsPatch holds partial changes to global network settings
type NetworkSettingsPatch struct {
	Name                   *string   `json:"name,omitempty" yaml:"name,omitempty"`
	PublicASN              *uint64   `json:"public_asn,omitempty" yaml:"public_asn,omitempty"`
	Prefixes               *[]string `json:"prefixes,omitempty" yaml:"prefixes,omitempty"`
	DisallowedDN42Networks *[]string `json:"disallowed_dn42_networks,omitempty" yaml:"disallowed_dn42_networks,omitempty"`
	DisallowedDN42CIDRs    *[]string `json:"disallowed_dn42_cidrs,omitempty" yaml:"disallowed_dn42_cidrs,omitempty"`
	FlapAlertedAddress     *string   `json:"flapalerted_address,omitempty" yaml:"flapalerted_address,omitempty"`
	FlapAlertedPort        *int      `json:"flapalerted_port,omitempty" yaml:"flapalerted_port,omitempty"`
	FlapAlertedASN         *uint64   `json:"flapalerted_asn,omitempty" yaml:"flapalerted_asn,omitempty"`
	FlapAlertedURL         *string   `json:"flapalerted_url,omitempty" yaml:"flapalerted_url,omitempty"`
	ExtraHosts             *string   `json:"extra_hosts,omitempty" yaml:"extra_hosts,omitempty"`
	BirdImportFilter       *string   `json:"bird_import_filter,omitempty" yaml:"bird_import_filter,omitempty"`
	BirdExportFilter       *string   `json:"bird_export_filter,omitempty" yaml:"bird_export_filter,omitempty"`
	BirdPreSnippet         *string   `json:"bird_pre_snippet,omitempty" yaml:"bird_pre_snippet,omitempty"`
	BirdPostSnippet        *string   `json:"bird_post_snippet,omitempty" yaml:"bird_post_snippet,omitempty"`
}

// NodePatch holds partial changes to a node
type NodePatch struct {
	Name                    string             `json:"name" yaml:"name"`
	Host                    *string            `json:"host,omitempty" yaml:"host,omitempty"`
	IsExternal              *bool              `json:"is_external,omitempty" yaml:"is_external,omitempty"`
	IsClient                *bool              `json:"is_client,omitempty" yaml:"is_client,omitempty"`
	ClientParent            *string            `json:"client_parent,omitempty" yaml:"client_parent,omitempty"`
	ClientAllowedIPs        *[]string          `json:"client_allowed_ips,omitempty" yaml:"client_allowed_ips,omitempty"`
	ClientAdvertiseMainIP   *bool              `json:"client_advertise_main_ip,omitempty" yaml:"client_advertise_main_ip,omitempty"`
	Caption                 *string            `json:"caption,omitempty" yaml:"caption,omitempty"`
	Description             *string            `json:"description,omitempty" yaml:"description,omitempty"`
	Note                    *string            `json:"note,omitempty" yaml:"note,omitempty"`
	IP                      *string            `json:"ip,omitempty" yaml:"ip,omitempty"`
	IP6                     *string            `json:"ip6,omitempty" yaml:"ip6,omitempty"`
	ExternalIP              *string            `json:"external_ip,omitempty" yaml:"external_ip,omitempty"`
	ExternalIP6             *string            `json:"external_ip6,omitempty" yaml:"external_ip6,omitempty"`
	Interface               *string            `json:"interface,omitempty" yaml:"interface,omitempty"`
	ASN                     *uint64            `json:"asn,omitempty" yaml:"asn,omitempty"`
	Entrypoints             *[]Entrypoint      `json:"entrypoints,omitempty" yaml:"entrypoints,omitempty"`
	Tags                    *[]string          `json:"tags,omitempty" yaml:"tags,omitempty"`
	TagsAdd                 *[]string          `json:"tags_add,omitempty" yaml:"tags_add,omitempty"`
	TagsDel                 *[]string          `json:"tags_del,omitempty" yaml:"tags_del,omitempty"`
	Table                   *int               `json:"table,omitempty" yaml:"table,omitempty"`
	ExternalTable           *int               `json:"external_table,omitempty" yaml:"external_table,omitempty"`
	InternetTable           *int               `json:"internet_table,omitempty" yaml:"internet_table,omitempty"`
	Metric                  *int               `json:"metric,omitempty" yaml:"metric,omitempty"`
	StaticRoutes            *[]string          `json:"static_routes,omitempty" yaml:"static_routes,omitempty"`
	StaticRoutesAdd         *[]string          `json:"static_routes_add,omitempty" yaml:"static_routes_add,omitempty"`
	StaticRoutesDel         *[]string          `json:"static_routes_del,omitempty" yaml:"static_routes_del,omitempty"`
	Routes                  *[]KernelRouteRule `json:"routes,omitempty" yaml:"routes,omitempty"`
	ConfigHooks             *[]ConfigHook      `json:"config_hooks,omitempty" yaml:"config_hooks,omitempty"`
	WgTemplate              *string            `json:"wg_template,omitempty" yaml:"wg_template,omitempty"`
	BirdTemplate            *string            `json:"bird_template,omitempty" yaml:"bird_template,omitempty"`
	NftTemplate             *string            `json:"nft_template,omitempty" yaml:"nft_template,omitempty"`
	X                       *float64           `json:"x,omitempty" yaml:"x,omitempty"`
	Y                       *float64           `json:"y,omitempty" yaml:"y,omitempty"`
	Mode                    *string            `json:"mode,omitempty" yaml:"mode,omitempty"`
	EnableFA                *bool              `json:"enable_fa,omitempty" yaml:"enable_fa,omitempty"`
	UpdateHosts             *bool              `json:"update_hosts,omitempty" yaml:"update_hosts,omitempty"`
	ExtraHosts              *string            `json:"extra_hosts,omitempty" yaml:"extra_hosts,omitempty"`
	CustomNetworkScript     *string            `json:"custom_network_script,omitempty" yaml:"custom_network_script,omitempty"`
	RouteReflector          *bool              `json:"route_reflector,omitempty" yaml:"route_reflector,omitempty"`
	EnableDynamicBirdConfig *bool              `json:"enable_dynamic_bird_config,omitempty" yaml:"enable_dynamic_bird_config,omitempty"`
}

// LinkEndPatch holds partial changes to a link endpoint
type LinkEndPatch struct {
	Name                 string                `json:"name" yaml:"name"`
	Type                 *string               `json:"type,omitempty" yaml:"type,omitempty"`
	Interface            *string               `json:"interface,omitempty" yaml:"interface,omitempty"`
	Address              *string               `json:"address,omitempty" yaml:"address,omitempty"`
	Address4             *string               `json:"address4,omitempty" yaml:"address4,omitempty"`
	NeighborAddress      *string               `json:"neighbor_address,omitempty" yaml:"neighbor_address,omitempty"`
	ListenPort           *int                  `json:"listen_port,omitempty" yaml:"listen_port,omitempty"`
	Tag                  *string               `json:"tag,omitempty" yaml:"tag,omitempty"`
	Endpoint             *string               `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	PersistentKeepalive  *int                  `json:"persistent_keepalive,omitempty" yaml:"persistent_keepalive,omitempty"`
	MTU                  *int                  `json:"mtu,omitempty" yaml:"mtu,omitempty"`
	UseIp                *bool                 `json:"use_ip,omitempty" yaml:"use_ip,omitempty"`
	Policy               *string               `json:"policy,omitempty" yaml:"policy,omitempty"`
	Cost                 *int                  `json:"cost,omitempty" yaml:"cost,omitempty"`
	Fwmark               *string               `json:"fwmark,omitempty" yaml:"fwmark,omitempty"`
	Preference           *int                  `json:"preference,omitempty" yaml:"preference,omitempty"`
	Mark                 *string               `json:"mark,omitempty" yaml:"mark,omitempty"`
	RoutingPolicy        *string               `json:"routing_policy,omitempty" yaml:"routing_policy,omitempty"`
	AddPaths             *string               `json:"add_paths,omitempty" yaml:"add_paths,omitempty"`
	Note                 *string               `json:"note,omitempty" yaml:"note,omitempty"`
	Obfuscator           *string               `json:"obfuscator,omitempty" yaml:"obfuscator,omitempty"`
	ObfuscatorParameters *ObfuscatorParameters `json:"obfuscator_parameters,omitempty" yaml:"obfuscator_parameters,omitempty"`
}

// LinkPatch holds partial changes to a link
type LinkPatch struct {
	Type       *string       `json:"type,omitempty" yaml:"type,omitempty"`
	From       *LinkEndPatch `json:"from,omitempty" yaml:"from,omitempty"`
	To         *LinkEndPatch `json:"to,omitempty" yaml:"to,omitempty"`
	Tags       *[]string     `json:"tags,omitempty" yaml:"tags,omitempty"`
	TagsAdd    *[]string     `json:"tags_add,omitempty" yaml:"tags_add,omitempty"`
	TagsDel    *[]string     `json:"tags_del,omitempty" yaml:"tags_del,omitempty"`
	AssignIPv4 *bool         `json:"assign_ipv4,omitempty" yaml:"assign_ipv4,omitempty"`
	Psk        *string       `json:"psk,omitempty" yaml:"psk,omitempty"`
	DisableBFD *bool         `json:"disable_bfd,omitempty" yaml:"disable_bfd,omitempty"`
	Disabled   *bool         `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	Note       *string       `json:"note,omitempty" yaml:"note,omitempty"`
}

// DNSPatch holds partial changes to DNS settings
type DNSPatch struct {
	ZoneID             *string `json:"zone_id,omitempty" yaml:"zone_id,omitempty"`
	APIToken           *string `json:"api_token,omitempty" yaml:"api_token,omitempty"`
	BaseDomain         *string `json:"base_domain,omitempty" yaml:"base_domain,omitempty"`
	PublishIPv6OwnName *bool   `json:"publish_ipv6_own_name,omitempty" yaml:"publish_ipv6_own_name,omitempty"`
}

// DatabaseSettingsPatch holds partial changes to database settings
type DatabaseSettingsPatch struct {
	RetentionDays    *int `json:"retention_days,omitempty" yaml:"retention_days,omitempty"`
	RawRetentionDays *int `json:"raw_retention_days,omitempty" yaml:"raw_retention_days,omitempty"`
}

// IntegrationsSettingsPatch holds partial changes to integrations
type IntegrationsSettingsPatch struct {
	PrometheusEnabled   *bool   `json:"prometheus_enabled,omitempty" yaml:"prometheus_enabled,omitempty"`
	PrometheusAuthToken *string `json:"prometheus_auth_token,omitempty" yaml:"prometheus_auth_token,omitempty"`
	TelegramEnabled     *bool   `json:"telegram_enabled,omitempty" yaml:"telegram_enabled,omitempty"`
	TelegramBotToken    *string `json:"telegram_bot_token,omitempty" yaml:"telegram_bot_token,omitempty"`
	TelegramAdminID     *int64  `json:"telegram_admin_id,omitempty" yaml:"telegram_admin_id,omitempty"`
	TelegramSecretToken *string `json:"telegram_secret_token,omitempty" yaml:"telegram_secret_token,omitempty"`
	ServerURL           *string `json:"server_url,omitempty" yaml:"server_url,omitempty"`
}

// ForbiddenFieldErrors checks for prohibited or internal-only fields
var forbiddenRootKeys = map[string]string{
	"password_hash":  "sensitive authentication secret",
	"encrypted_dek":  "sensitive encryption key",
	"session_secret": "session secret",
}

var forbiddenNodeKeys = map[string]string{
	"modified_at":     "system-managed timestamp",
	"agent_version":   "runtime daemon reported telemetry",
	"agent_last_seen": "runtime daemon reported telemetry",
}

var forbiddenLinkKeys = map[string]string{
	"modified_at":       "system-managed timestamp",
	"resolved_endpoint": "system-derived peer endpoint",
}

var forbiddenAppKeys = map[string]string{
	"created_at": "system-managed timestamp",
	"updated_at": "system-managed timestamp",
}

// ParseAndValidateConfigChange parses a JSON or YAML config snippet and performs strict schema verification
func ParseAndValidateConfigChange(raw []byte) (*ConfigPatch, string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, "", errors.New("config change snippet is empty")
	}

	// Determine format (JSON vs YAML)
	format := "json"
	var jsonData []byte
	if trimmed[0] == '{' || trimmed[0] == '[' {
		jsonData = trimmed
	} else {
		// Parse YAML to generic map, then encode to JSON for unified strict schema decoding
		var yamlObj interface{}
		if err := yaml.Unmarshal(trimmed, &yamlObj); err != nil {
			return nil, "", fmt.Errorf("invalid YAML syntax: %w", err)
		}
		var err error
		jsonData, err = json.Marshal(yamlObj)
		if err != nil {
			return nil, "", fmt.Errorf("failed to convert YAML to JSON: %w", err)
		}
		format = "yaml"
	}

	// 1. Raw JSON structural inspection for forbidden fields
	var genericMap map[string]interface{}
	if err := json.Unmarshal(jsonData, &genericMap); err != nil {
		return nil, format, fmt.Errorf("invalid JSON object: %w", err)
	}

	for k, reason := range forbiddenRootKeys {
		if _, exists := genericMap[k]; exists {
			return nil, format, fmt.Errorf("forbidden field '%s': %s cannot be modified via config change", k, reason)
		}
	}

	// 2. Standard Multi-Resource ConfigPatch decoding with DisallowUnknownFields
	dec := json.NewDecoder(bytes.NewReader(jsonData))
	dec.DisallowUnknownFields()
	var patch ConfigPatch
	if err := dec.Decode(&patch); err != nil {
		return nil, format, fmt.Errorf("strict schema validation failed: %w", err)
	}

	// Check forbidden fields inside nodes
	if patch.Nodes != nil {
		if rawNodes, ok := genericMap["nodes"].([]interface{}); ok {
			for i, rn := range rawNodes {
				if rnm, ok := rn.(map[string]interface{}); ok {
					for k, reason := range forbiddenNodeKeys {
						if _, exists := rnm[k]; exists {
							return nil, format, fmt.Errorf("nodes[%d]: forbidden field '%s': %s cannot be modified via config change", i, k, reason)
						}
					}
				}
			}
		}
		for i := range *patch.Nodes {
			if err := validateNodePatch(&(*patch.Nodes)[i]); err != nil {
				return nil, format, fmt.Errorf("nodes[%d] (%s): %w", i, (*patch.Nodes)[i].Name, err)
			}
		}
	}

	// Check forbidden fields inside links
	if patch.Links != nil {
		if rawLinks, ok := genericMap["links"].([]interface{}); ok {
			for i, rl := range rawLinks {
				if rlm, ok := rl.(map[string]interface{}); ok {
					for k, reason := range forbiddenLinkKeys {
						if _, exists := rlm[k]; exists {
							return nil, format, fmt.Errorf("links[%d]: forbidden field '%s': %s cannot be modified via config change", i, k, reason)
						}
					}
				}
			}
		}
		for i := range *patch.Links {
			if err := validateLinkPatch(&(*patch.Links)[i]); err != nil {
				return nil, format, fmt.Errorf("links[%d]: %w", i, err)
			}
		}
	}

	// Check forbidden fields inside apps
	if patch.Apps != nil {
		if rawApps, ok := genericMap["apps"].([]interface{}); ok {
			for i, ra := range rawApps {
				if ram, ok := ra.(map[string]interface{}); ok {
					for k, reason := range forbiddenAppKeys {
						if _, exists := ram[k]; exists {
							return nil, format, fmt.Errorf("apps[%d]: forbidden field '%s': %s cannot be modified via config change", i, k, reason)
						}
					}
				}
			}
		}
		for i := range *patch.Apps {
			if err := validateAppPatch(&(*patch.Apps)[i]); err != nil {
				return nil, format, fmt.Errorf("apps[%d] (%s): %w", i, (*patch.Apps)[i].Name, err)
			}
		}
	}

	// Validate NetworkPolicies
	if patch.NetworkPolicies != nil {
		for i := range *patch.NetworkPolicies {
			if err := validateNetworkPolicyPatch(&(*patch.NetworkPolicies)[i]); err != nil {
				return nil, format, fmt.Errorf("network_policies[%d]: %w", i, err)
			}
		}
	}

	// Validate Blocks
	if patch.Blocks != nil {
		for i := range *patch.Blocks {
			b := (*patch.Blocks)[i]
			idEmpty := b.ID == nil || strings.TrimSpace(*b.ID) == ""
			nameEmpty := b.Name == nil || strings.TrimSpace(*b.Name) == ""
			if idEmpty && nameEmpty {
				return nil, format, fmt.Errorf("blocks[%d]: either 'id' or 'name' is required", i)
			}
		}
	}

	// Validate Templates
	if patch.Templates != nil {
		for i := range *patch.Templates {
			if err := validateTemplatePatch(&(*patch.Templates)[i]); err != nil {
				return nil, format, fmt.Errorf("templates[%d]: %w", i, err)
			}
		}
	}

	// Validate ServerTasks
	if patch.ServerTasks != nil {
		for i := range *patch.ServerTasks {
			st := &(*patch.ServerTasks)[i]
			st.ID = strings.TrimSpace(st.ID)
			if st.ID == "" {
				return nil, format, fmt.Errorf("server_tasks[%d]: 'id' is required", i)
			}
			if !IsPredefinedServerTask(st.ID) {
				return nil, format, fmt.Errorf("server_tasks[%d]: task '%s' is not an editable server task", i, st.ID)
			}
			if st.CronExpr != nil {
				expr := strings.TrimSpace(*st.CronExpr)
				if err := ValidateCronExpr(expr); err != nil {
					return nil, format, fmt.Errorf("server_tasks[%d] (%s): invalid cron_expr: %w", i, st.ID, err)
				}
			}
		}
	}

	// Validate CronTasks
	if patch.CronTasks != nil {
		for i := range *patch.CronTasks {
			if err := validateCronTaskPatch(&(*patch.CronTasks)[i]); err != nil {
				return nil, format, fmt.Errorf("cron_tasks[%d]: %w", i, err)
			}
		}
	}

	// Validate SSH key rules
	if patch.SSHKeyRules != nil {
		for i := range *patch.SSHKeyRules {
			rp := (*patch.SSHKeyRules)[i]
			if rp.ID != nil && strings.TrimSpace(*rp.ID) != "" {
				if err := ValidateSSHKeyRuleID(strings.TrimSpace(*rp.ID)); err != nil {
					return nil, format, fmt.Errorf("ssh_key_rules[%d]: %w", i, err)
				}
			}
			if rp.Type != nil {
				if _, err := normalizeSSHKeyRuleType(*rp.Type); err != nil {
					return nil, format, fmt.Errorf("ssh_key_rules[%d]: %w", i, err)
				}
			}
			if rp.SrcSelector != nil {
				if err := ValidateSelector(*rp.SrcSelector); err != nil {
					return nil, format, fmt.Errorf("ssh_key_rules[%d]: invalid src_selector: %w", i, err)
				}
			}
			if rp.DstSelector != nil {
				if err := ValidateSelector(*rp.DstSelector); err != nil {
					return nil, format, fmt.Errorf("ssh_key_rules[%d]: invalid dst_selector: %w", i, err)
				}
			}
			if rp.SourceKeys != nil && strings.TrimSpace(*rp.SourceKeys) != "" {
				if _, err := ParseSSHSourceKeys(*rp.SourceKeys); err != nil {
					return nil, format, fmt.Errorf("ssh_key_rules[%d]: invalid source_keys: %w", i, err)
				}
			}
		}
	}

	// Validate NetworkSettings
	if patch.NetworkSettings != nil {
		if err := validateNetworkSettingsPatch(patch.NetworkSettings); err != nil {
			return nil, format, fmt.Errorf("network_settings: %w", err)
		}
	}

	// Validate Database
	if patch.Database != nil {
		if patch.Database.RetentionDays != nil && *patch.Database.RetentionDays <= 0 {
			return nil, format, errors.New("database.retention_days must be > 0")
		}
		if patch.Database.RawRetentionDays != nil && *patch.Database.RawRetentionDays <= 0 {
			return nil, format, errors.New("database.raw_retention_days must be > 0")
		}
	}

	return &patch, format, nil
}

func validateNodePatch(n *NodePatch) error {
	n.Name = strings.TrimSpace(n.Name)
	if n.Name == "" {
		return errors.New("node name is required")
	}
	if !ValidNodeNameRegex.MatchString(n.Name) {
		return fmt.Errorf("invalid node name '%s': must contain only alphanumeric characters, hyphens, and underscores", n.Name)
	}

	if n.IP != nil {
		clean := strings.TrimSpace(*n.IP)
		if clean != "" {
			parsed := net.ParseIP(clean)
			if parsed == nil || parsed.To4() == nil {
				return fmt.Errorf("invalid IPv4 address '%s' for node %s", clean, n.Name)
			}
		}
	}

	if n.ExternalIP != nil {
		clean := strings.TrimSpace(*n.ExternalIP)
		if clean != "" {
			parsed := net.ParseIP(clean)
			if parsed == nil || parsed.To4() == nil {
				return fmt.Errorf("invalid external IPv4 address '%s' for node %s", clean, n.Name)
			}
		}
	}

	if n.IP6 != nil {
		clean := strings.TrimSpace(*n.IP6)
		if idx := strings.Index(clean, "/"); idx != -1 {
			clean = strings.TrimSpace(clean[:idx])
		}
		if clean != "" {
			parsed := net.ParseIP(clean)
			if parsed == nil || parsed.To4() != nil {
				return fmt.Errorf("invalid IPv6 address '%s' for node %s", clean, n.Name)
			}
		}
	}

	if n.ExternalIP6 != nil {
		clean := strings.TrimSpace(*n.ExternalIP6)
		if idx := strings.Index(clean, "/"); idx != -1 {
			clean = strings.TrimSpace(clean[:idx])
		}
		if clean != "" {
			parsed := net.ParseIP(clean)
			if parsed == nil || parsed.To4() != nil {
				return fmt.Errorf("invalid external IPv6 address '%s' for node %s", clean, n.Name)
			}
		}
	}

	if n.ASN != nil && *n.ASN == 0 {
		return fmt.Errorf("ASN must be > 0 for node %s", n.Name)
	}

	validateRouteList := func(routes []string, fieldName string) error {
		for _, r := range routes {
			trimmed := strings.TrimSpace(r)
			if trimmed == "" {
				continue
			}
			routeStr := strings.TrimPrefix(trimmed, "@")
			if _, _, err := net.ParseCIDR(routeStr); err != nil {
				if parsed := net.ParseIP(routeStr); parsed == nil {
					return fmt.Errorf("invalid static route '%s' in %s for node %s: must be a valid CIDR or IP", r, fieldName, n.Name)
				}
			}
		}
		return nil
	}

	if n.StaticRoutes != nil {
		if err := validateRouteList(*n.StaticRoutes, "static_routes"); err != nil {
			return err
		}
	}
	if n.StaticRoutesAdd != nil {
		if err := validateRouteList(*n.StaticRoutesAdd, "static_routes_add"); err != nil {
			return err
		}
	}
	if n.StaticRoutesDel != nil {
		if err := validateRouteList(*n.StaticRoutesDel, "static_routes_del"); err != nil {
			return err
		}
	}

	if n.Table != nil && *n.Table < 0 {
		return fmt.Errorf("routing table must be >= 0 for node %s", n.Name)
	}
	if n.ExternalTable != nil && *n.ExternalTable < 0 {
		return fmt.Errorf("external routing table must be >= 0 for node %s", n.Name)
	}
	if n.InternetTable != nil && *n.InternetTable < 0 {
		return fmt.Errorf("internet routing table must be >= 0 for node %s", n.Name)
	}

	if n.Entrypoints != nil {
		for i, ep := range *n.Entrypoints {
			if ep.MTU < 0 || ep.MTU > 9000 {
				return fmt.Errorf("entrypoints[%d]: invalid MTU %d (must be between 0 and 9000)", i, ep.MTU)
			}
		}
	}

	if n.Mode != nil {
		mode := strings.ToLower(strings.TrimSpace(*n.Mode))
		if mode != "" && mode != "ssh" && mode != "agent" {
			return fmt.Errorf("invalid mode '%s': must be 'ssh' or 'agent'", *n.Mode)
		}
	}

	if n.ExtraHosts != nil && strings.TrimSpace(*n.ExtraHosts) != "" {
		if _, err := ParseExtraHosts(*n.ExtraHosts); err != nil {
			return fmt.Errorf("invalid extra_hosts for node %s: %w", n.Name, err)
		}
	}

	return nil
}

func validateLinkPatch(l *LinkPatch) error {
	if l.From == nil || strings.TrimSpace(l.From.Name) == "" {
		return errors.New("link 'from.name' is required")
	}
	if l.To == nil || strings.TrimSpace(l.To.Name) == "" {
		return errors.New("link 'to.name' is required")
	}

	l.From.Name = strings.TrimSpace(l.From.Name)
	l.To.Name = strings.TrimSpace(l.To.Name)

	if strings.EqualFold(l.From.Name, l.To.Name) {
		return fmt.Errorf("link endpoints cannot be the same node ('%s')", l.From.Name)
	}

	if !ValidNodeNameRegex.MatchString(l.From.Name) {
		return fmt.Errorf("invalid node name '%s' in link from", l.From.Name)
	}
	if !ValidNodeNameRegex.MatchString(l.To.Name) {
		return fmt.Errorf("invalid node name '%s' in link to", l.To.Name)
	}

	if l.From.ListenPort != nil && (*l.From.ListenPort < 0 || *l.From.ListenPort > 65535) {
		return fmt.Errorf("invalid from.listen_port %d: must be 0-65535", *l.From.ListenPort)
	}
	if l.To.ListenPort != nil && (*l.To.ListenPort < 0 || *l.To.ListenPort > 65535) {
		return fmt.Errorf("invalid to.listen_port %d: must be 0-65535", *l.To.ListenPort)
	}

	if l.From.MTU != nil && (*l.From.MTU < 0 || *l.From.MTU > 9000) {
		return fmt.Errorf("invalid from.mtu %d: must be 0-9000", *l.From.MTU)
	}
	if l.To.MTU != nil && (*l.To.MTU < 0 || *l.To.MTU > 9000) {
		return fmt.Errorf("invalid to.mtu %d: must be 0-9000", *l.To.MTU)
	}

	validateEnd := func(side string, end *LinkEndPatch) error {
		if end.Interface != nil && strings.TrimSpace(*end.Interface) != "" {
			iface := strings.TrimSpace(*end.Interface)
			if !IsValidInterfaceName(iface) {
				return fmt.Errorf("invalid %s.interface '%s': must be 1-15 chars [a-zA-Z0-9_-]", side, iface)
			}
			*end.Interface = iface
		}
		for _, addrPtr := range []*string{end.Address, end.Address4} {
			if addrPtr != nil && strings.TrimSpace(*addrPtr) != "" {
				addr := strings.TrimSpace(*addrPtr)
				if _, err := netip.ParsePrefix(addr); err != nil {
					if _, err2 := netip.ParseAddr(addr); err2 != nil {
						return fmt.Errorf("invalid IP/CIDR %q in %s", addr, side)
					}
				}
			}
		}
		return nil
	}
	if err := validateEnd("from", l.From); err != nil {
		return err
	}
	if err := validateEnd("to", l.To); err != nil {
		return err
	}

	return nil
}

func validateNetworkSettingsPatch(s *NetworkSettingsPatch) error {
	if s.PublicASN != nil && *s.PublicASN == 0 {
		return errors.New("public_asn must be > 0")
	}
	if s.FlapAlertedPort != nil && (*s.FlapAlertedPort < 1 || *s.FlapAlertedPort > 65535) {
		return fmt.Errorf("invalid flapalerted_port %d: must be between 1 and 65535", *s.FlapAlertedPort)
	}
	if s.ExtraHosts != nil && strings.TrimSpace(*s.ExtraHosts) != "" {
		if _, err := ParseExtraHosts(*s.ExtraHosts); err != nil {
			return fmt.Errorf("invalid extra_hosts: %w", err)
		}
	}
	return nil
}

func validateAppPatch(a *AppPatch) error {
	a.Name = strings.TrimSpace(a.Name)
	if err := ValidateAppName(a.Name); err != nil {
		return err
	}
	if a.Version != nil && strings.TrimSpace(*a.Version) != "" {
		if err := ValidateSafePathSegment(*a.Version, "app version"); err != nil {
			return err
		}
	}

	if a.AppType != nil {
		appType := strings.TrimSpace(strings.ToLower(*a.AppType))
		if appType != "docker" && appType != "systemd" && appType != "cron" {
			return fmt.Errorf("unsupported app type '%s': must be 'docker', 'systemd', or 'cron'", *a.AppType)
		}
	}

	if a.Selector != nil {
		if err := ValidateSelector(*a.Selector); err != nil {
			return err
		}
	}

	if a.Files != nil {
		for filename := range *a.Files {
			filename = strings.TrimSpace(filename)
			if filename == "" {
				return fmt.Errorf("config filename cannot be empty")
			}
			if strings.Contains(filename, "..") || strings.HasPrefix(filename, "/") || strings.HasPrefix(filename, "\\") {
				return fmt.Errorf("invalid config file path '%s': must be a relative path without '..'", filename)
			}
		}
	}

	if a.Artifact != nil {
		if strings.TrimSpace(a.Artifact.URL) == "" && a.Artifact.Resolver == nil {
			return fmt.Errorf("artifact must specify either url or resolver")
		}
		if a.Artifact.Resolver != nil {
			if strings.TrimSpace(a.Artifact.Resolver.Repo) == "" {
				return fmt.Errorf("artifact resolver repo cannot be empty")
			}
		}
		if len(a.Artifact.Files) == 0 {
			return fmt.Errorf("artifact must specify at least one file to extract")
		}
		for k, v := range a.Artifact.ArchMapping {
			if strings.TrimSpace(k) != "" {
				if err := ValidateSafePathSegment(k, "artifact arch_mapping key"); err != nil {
					return err
				}
			}
			if strings.TrimSpace(v) != "" {
				if err := ValidateSafePathSegment(v, "artifact arch_mapping value"); err != nil {
					return err
				}
			}
		}
		for i, f := range a.Artifact.Files {
			if strings.TrimSpace(f.Name) == "" {
				return fmt.Errorf("artifact file #%d name cannot be empty", i+1)
			}
			if err := ValidateSafePathSegment(f.Name, fmt.Sprintf("artifact file #%d name", i+1)); err != nil {
				return err
			}
			if strings.TrimSpace(f.TargetPath) == "" {
				return fmt.Errorf("artifact file '%s' target_path cannot be empty", f.Name)
			}
			policy := strings.ToLower(strings.TrimSpace(f.PullPolicy))
			if policy != "" && policy != "if_changed" && policy != "always" && policy != "if_not_present" && policy != "never" {
				return fmt.Errorf("artifact file '%s' pull_policy '%s' is invalid", f.Name, f.PullPolicy)
			}
		}
	}

	return nil
}

func validateNetworkPolicyPatch(p *NetworkPolicyPatch) error {
	idEmpty := p.ID == nil || strings.TrimSpace(*p.ID) == ""
	nameEmpty := p.Name == nil || strings.TrimSpace(*p.Name) == ""
	if idEmpty && nameEmpty {
		return errors.New("either 'id' or 'name' is required")
	}
	if p.ID != nil {
		id := strings.TrimSpace(*p.ID)
		if id == PolicyDefault || id == PolicyDN42 || id == PolicyNone {
			return fmt.Errorf("cannot modify built-in policy %q", id)
		}
	}
	if p.Cost != nil && *p.Cost < 0 {
		return fmt.Errorf("cost must be >= 0")
	}
	return nil
}

func validateTemplatePatch(t *ConfigTemplatePatch) error {
	idEmpty := t.ID == nil || strings.TrimSpace(*t.ID) == ""
	nameEmpty := t.Name == nil || strings.TrimSpace(*t.Name) == ""
	if idEmpty && nameEmpty {
		return errors.New("either 'id' or 'name' is required")
	}
	if t.ID != nil {
		id := strings.TrimSpace(*t.ID)
		if id == DefaultWgTemplateID || id == DefaultBirdTemplateID || id == DefaultNftTemplateID || id == "default" {
			return fmt.Errorf("cannot modify system default template %q", id)
		}
	}
	if t.Type != nil && strings.TrimSpace(*t.Type) != "" {
		if !IsValidTemplateType(*t.Type) {
			return fmt.Errorf("invalid template type %q: must be wg, bird, or nft", *t.Type)
		}
	}
	return nil
}

func validateCronTaskPatch(c *CronTaskPatch) error {
	idEmpty := c.ID == nil || strings.TrimSpace(*c.ID) == ""
	nameEmpty := c.Name == nil || strings.TrimSpace(*c.Name) == ""
	if idEmpty && nameEmpty {
		return errors.New("either 'id' or 'name' is required")
	}
	if c.TaskType != nil {
		tt := strings.TrimSpace(*c.TaskType)
		if tt != "ping" && tt != "tcp_ping" && tt != "http" {
			return fmt.Errorf("unsupported task_type %q: must be 'ping', 'tcp_ping', or 'http'", *c.TaskType)
		}
	}
	if c.CronExpr != nil {
		if err := ValidateCronExpr(strings.TrimSpace(*c.CronExpr)); err != nil {
			return fmt.Errorf("invalid cron_expr: %w", err)
		}
	}
	if c.Selector != nil {
		if err := ValidateSelector(*c.Selector); err != nil {
			return fmt.Errorf("invalid selector: %w", err)
		}
	}
	if c.TimeoutSec != nil && (*c.TimeoutSec < 1 || *c.TimeoutSec > 60) {
		return fmt.Errorf("timeout_sec must be between 1 and 60")
	}
	return nil
}
