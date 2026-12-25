use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::fs::{self, File};
use std::io::Write;
use std::net::{SocketAddr, TcpStream, ToSocketAddrs};
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::sync::RwLock;
use std::time::{Duration, Instant};
use tracing::{info, warn};

use crate::collector::proto;
use crate::config::AgentConfig;

#[derive(Serialize, Deserialize, Debug)]
pub struct ProbeConfigFile {
    pub path: String,
    pub content: String,
    pub hash: String,
}

fn is_allowed_config_path(path: &Path) -> bool {
    if !path.is_absolute() {
        return false;
    }
    for comp in path.components() {
        if let std::path::Component::ParentDir = comp {
            return false;
        }
    }
    let p_str = path.to_string_lossy();

    // 1. Exact static configuration files used by easy42
    if p_str == "/etc/easy42.nft"
        || p_str == "/etc/bird_easy42.conf"
        || p_str == "/etc/bird_easy42_dynamic.conf"
    {
        return true;
    }

    // 2. WireGuard interface configs: /etc/wireguard/wg42*.conf
    if let Some(iface) = p_str
        .strip_prefix("/etc/wireguard/")
        .and_then(|s| s.strip_suffix(".conf"))
    {
        if iface.starts_with("wg42") && is_valid_iface_name(iface) {
            return true;
        }
    }

    // 3. Dynamic ROA table configs: /etc/easy42_*_roa4.conf and /etc/easy42_*_roa6.conf
    if let Some(rest) = p_str.strip_prefix("/etc/easy42_") {
        let policy_id = if let Some(id) = rest.strip_suffix("_roa4.conf") {
            Some(id)
        } else {
            rest.strip_suffix("_roa6.conf")
        };
        if let Some(id) = policy_id {
            if !id.is_empty()
                && !id.contains('/')
                && id.chars().all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '-')
            {
                return true;
            }
        }
    }

    // 4. Temporary test directory (only enabled for unit tests or e2e-test builds)
    #[cfg(any(test, feature = "e2e-test"))]
    if p_str.starts_with("/tmp/") {
        return true;
    }

    false
}

fn is_valid_iface_name(iface: &str) -> bool {
    crate::validation::is_valid_iface_name(iface)
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum WgInterfaceState {
    Missing,
    Broken,
    Started,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
struct WgInterfaceInfo {
    state: WgInterfaceState,
    mtu: Option<u32>,
}

fn is_ip_link_up(ip_link_stdout: &str) -> bool {
    (ip_link_stdout.contains("state UP")
        || ip_link_stdout.contains("state UNKNOWN")
        || ip_link_stdout.contains(",UP"))
        && !ip_link_stdout.contains("state DOWN")
}

fn parse_ip_link_mtu(ip_link_stdout: &str) -> Option<u32> {
    let mut tokens = ip_link_stdout.split_whitespace();
    while let Some(tok) = tokens.next() {
        if tok == "mtu" {
            if let Some(val) = tokens.next() {
                if let Ok(mtu) = val.parse::<u32>() {
                    if mtu > 0 {
                        return Some(mtu);
                    }
                }
            }
        }
    }
    None
}

fn extract_wg_conf_mtu(conf_content: &str) -> Option<u32> {
    let mut in_interface = false;
    for line in conf_content.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') || trimmed.starts_with(';') {
            continue;
        }
        if trimmed.starts_with('[') && trimmed.ends_with(']') {
            let section = trimmed[1..trimmed.len() - 1].trim();
            in_interface = section.eq_ignore_ascii_case("interface");
            continue;
        }
        if !in_interface {
            continue;
        }
        if let Some((k, v)) = trimmed.split_once('=') {
            if k.trim().eq_ignore_ascii_case("mtu") {
                if let Ok(mtu) = v.trim().parse::<u32>() {
                    if mtu > 0 {
                        return Some(mtu);
                    }
                }
            }
        }
    }
    None
}

async fn check_wg_interface_state(iface: &str) -> WgInterfaceInfo {
    let link_res = run_cmd("ip", &["link", "show", iface]).await;
    if !link_res.0 {
        return WgInterfaceInfo {
            state: WgInterfaceState::Missing,
            mtu: None,
        };
    }
    let mtu = parse_ip_link_mtu(&link_res.2);
    if !is_ip_link_up(&link_res.2) {
        return WgInterfaceInfo {
            state: WgInterfaceState::Broken,
            mtu,
        };
    }
    let wg_res = run_cmd("wg", &["show", iface]).await;
    if !wg_res.0 {
        return WgInterfaceInfo {
            state: WgInterfaceState::Broken,
            mtu,
        };
    }
    WgInterfaceInfo {
        state: WgInterfaceState::Started,
        mtu,
    }
}

async fn teardown_wg_interface(iface: &str) {
    let _ = run_cmd("wg-quick", &["down", iface]).await;
    let _ = run_cmd("ip", &["link", "del", "dev", iface]).await;
}

pub const DYNAMIC_BIRD_CONFIG_PATH: &str = "/etc/bird_easy42_dynamic.conf";
pub const FUNC_DYNAMIC_IMPORT_FILTER: &str = "easy42_dynamic_import_filter";
pub const FUNC_DYNAMIC_EXPORT_FILTER: &str = "easy42_dynamic_export_filter";

pub fn ensure_dynamic_bird_config(path: &Path) -> std::io::Result<bool> {
    if !path.exists() {
        if let Some(parent) = path.parent() {
            fs::create_dir_all(parent)?;
        }
        let initial_content = "# Dynamic BIRD configuration for easy42\n# Managed dynamically by third-party scripts/programs\n\nfunction easy42_dynamic_import_filter() {\n\n}\n\nfunction easy42_dynamic_export_filter() {\n\n}\n";
        let tmp_path = format!("{}.tmp.{}", path.display(), std::process::id());
        {
            let mut file = File::create(&tmp_path)?;
            file.write_all(initial_content.as_bytes())?;
            file.sync_all()?;
            fs::set_permissions(&tmp_path, fs::Permissions::from_mode(0o644))?;
        }
        fs::rename(&tmp_path, path)?;
        return Ok(true);
    }

    let content = fs::read_to_string(path)?;
    let has_import = content.contains(FUNC_DYNAMIC_IMPORT_FILTER);
    let has_export = content.contains(FUNC_DYNAMIC_EXPORT_FILTER);

    if has_import && has_export {
        return Ok(false);
    }

    let mut new_content = content;
    if !new_content.is_empty() && !new_content.ends_with('\n') {
        new_content.push('\n');
    }

    if !has_import {
        new_content.push_str(&format!("\nfunction {}() {{\n\n}}\n", FUNC_DYNAMIC_IMPORT_FILTER));
    }
    if !has_export {
        new_content.push_str(&format!("\nfunction {}() {{\n\n}}\n", FUNC_DYNAMIC_EXPORT_FILTER));
    }

    let tmp_path = format!("{}.tmp.{}", path.display(), std::process::id());
    {
        let mut file = File::create(&tmp_path)?;
        file.write_all(new_content.as_bytes())?;
        file.sync_all()?;
        fs::set_permissions(&tmp_path, fs::Permissions::from_mode(0o644))?;
    }
    fs::rename(&tmp_path, path)?;
    Ok(true)
}

#[derive(Serialize, Deserialize, Debug)]
pub struct ProbeSystemResult {
    pub hostname: String,
    pub configs: HashMap<String, ProbeConfigFile>,
    #[serde(default)]
    pub hosts_hash: String,
    #[serde(default)]
    pub app_hashes: HashMap<String, String>,
    #[serde(default)]
    pub app_files: HashMap<String, crate::apps::AppInstalledFile>,
}

pub struct CommandExecutor {
    config: RwLock<AgentConfig>,
    apps_manager: std::sync::Arc<crate::apps::AppsManager>,
}

impl Default for CommandExecutor {
    fn default() -> Self {
        Self::new(AgentConfig::default())
    }
}

impl CommandExecutor {
    pub fn new(config: AgentConfig) -> Self {
        let server_url = config.server.clone();
        Self {
            config: RwLock::new(config),
            apps_manager: std::sync::Arc::new(crate::apps::AppsManager::new_with_server(server_url)),
        }
    }

    pub fn apps_manager(&self) -> std::sync::Arc<crate::apps::AppsManager> {
        self.apps_manager.clone()
    }

    /// Refresh hooks and node name from config file if available, returning (pre_sync, post_sync, node_name)
    pub fn get_hooks_and_node(&self) -> (Option<String>, Option<String>, String) {
        if let Ok(mut cfg) = self.config.write() {
            if let Some(ref path) = cfg.config_path {
                if let Ok(content) = fs::read_to_string(path) {
                    if let Ok(new_cfg) = serde_json::from_str::<AgentConfig>(&content) {
                        cfg.pre_sync = new_cfg.pre_sync;
                        cfg.post_sync = new_cfg.post_sync;
                        cfg.disable_apps = new_cfg.disable_apps;
                        if new_cfg.node_name.is_some() {
                            cfg.node_name = new_cfg.node_name;
                        }
                    }
                }
            }
            let pre = cfg.pre_sync_hook().map(String::from);
            let post = cfg.post_sync_hook().map(String::from);
            let node = cfg.node_name.clone().unwrap_or_else(get_system_hostname);
            (pre, post, node)
        } else {
            (None, None, get_system_hostname())
        }
    }

    /// Check if app management is disabled in config
    pub fn is_apps_disabled(&self) -> bool {
        if let Ok(mut cfg) = self.config.write() {
            if let Some(ref path) = cfg.config_path {
                if let Ok(content) = fs::read_to_string(path) {
                    if let Ok(new_cfg) = serde_json::from_str::<AgentConfig>(&content) {
                        cfg.disable_apps = new_cfg.disable_apps;
                    }
                }
            }
            cfg.disable_apps
        } else {
            false
        }
    }

    pub async fn execute(&self, cmd: proto::CommandRequest) -> proto::CommandResponse {
        let req_id = cmd.request_id;
        let start = Instant::now();

        let (success, exit_code, stdout, stderr, started_at, ended_at) = match cmd.command {
            Some(proto::command_request::Command::ApplyConfig(apply)) => {
                let (s, c, o, e) = self.apply_config_file(apply);
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::ManageIface(manage)) => {
                let (s, c, o, e) = self.manage_interface(manage).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::ReloadBird(reload)) => {
                let (s, c, o, e) = self.reload_bird(reload).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::ApplyNft(apply_nft)) => {
                let (s, c, o, e) = self.apply_nftables(apply_nft).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::RestartService(svc)) => {
                let (s, c, o, e) = self.restart_service(svc).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::LookingGlass(lg)) => {
                let (s, c, o, e) = self.run_looking_glass(lg).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::ProbeSystem(_)) => {
                let (s, c, o, e) = self.probe_system();
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::FlushCache(_)) => {
                (true, 0, "interface cache flushed".to_string(), String::new(), 0, 0)
            }
            Some(proto::command_request::Command::SyncHosts(sync)) => {
                let (s, c, o, e) = self.sync_hosts(sync);
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::FetchSshKeys(_)) => {
                let (s, c, o, e) = self.fetch_ssh_keys();
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::SyncAction(sync_act)) => {
                let (s, c, o, e) = self.execute_sync_action(sync_act).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::DeleteConfig(del)) => {
                let (s, c, o, e) = self.delete_config_file(del).await;
                (s, c, o, e, 0, 0)
            }
            Some(proto::command_request::Command::AppAction(app_act)) => {
                if self.is_apps_disabled() {
                    (
                        false,
                        1,
                        String::new(),
                        "App management is disabled on this node (disable_apps = true in agent.json)".to_string(),
                        0,
                        0,
                    )
                } else {
                    self.apps_manager.handle_action(app_act).await
                }
            }
            None => (false, -1, String::new(), "unknown command".to_string(), 0, 0),
        };

        let duration_ms = start.elapsed().as_millis() as u64;

        proto::CommandResponse {
            request_id: req_id,
            success,
            exit_code,
            stdout,
            stderr,
            duration_ms,
            started_at,
            ended_at,
        }
    }

    fn apply_config_file(&self, req: proto::ApplyConfigFile) -> (bool, i32, String, String) {
        // Verify SHA-256 hash if provided
        if !req.sha256_hash.is_empty() {
            let mut hasher = Sha256::new();
            hasher.update(&req.content);
            let calculated: String = hasher.finalize().iter().map(|b| format!("{b:02x}")).collect();
            if !calculated.eq_ignore_ascii_case(&req.sha256_hash) {
                return (
                    false,
                    -1,
                    String::new(),
                    format!(
                        "SHA-256 mismatch: expected {}, got {}",
                        req.sha256_hash, calculated
                    ),
                );
            }
        }

        let target_path = Path::new(&req.path);
        if !is_allowed_config_path(target_path) {
            return (
                false,
                -1,
                String::new(),
                format!("path '{}' not allowed by agent security policy", req.path),
            );
        }

        if let Some(parent) = target_path.parent() {
            if let Err(e) = fs::create_dir_all(parent) {
                return (
                    false,
                    -1,
                    String::new(),
                    format!("failed to create dir {:?}: {}", parent, e),
                );
            }
            // Ensure parent directories have appropriate permissions (0700 for wireguard, 0755 otherwise)
            let mut curr = Some(parent);
            while let Some(dir) = curr {
                if dir == Path::new("/") || dir == Path::new("/etc") || dir.as_os_str().is_empty() {
                    break;
                }
                let perm_mode = if dir.starts_with("/etc/wireguard") { 0o700 } else { 0o755 };
                let _ = fs::set_permissions(dir, fs::Permissions::from_mode(perm_mode));
                curr = dir.parent();
            }
        }

        let tmp_path = format!("{}.tmp.{}", req.path, std::process::id());
        let mode = if req.path.ends_with(".nft") || req.path.ends_with(".sh") {
            0o755
        } else if req.path.starts_with("/etc/wireguard") {
            0o600
        } else if req.file_mode != 0 {
            req.file_mode
        } else {
            0o644
        };

        match File::create(&tmp_path) {
            Ok(mut file) => {
                if let Err(e) = file.write_all(&req.content) {
                    let _ = fs::remove_file(&tmp_path);
                    return (
                        false,
                        -1,
                        String::new(),
                        format!("failed to write tmp file: {}", e),
                    );
                }
                if let Err(e) = file.sync_all() {
                    let _ = fs::remove_file(&tmp_path);
                    return (
                        false,
                        -1,
                        String::new(),
                        format!("failed to sync tmp file: {}", e),
                    );
                }
                let _ = fs::set_permissions(&tmp_path, fs::Permissions::from_mode(mode));

                if let Err(e) = fs::rename(&tmp_path, &req.path) {
                    let _ = fs::remove_file(&tmp_path);
                    return (
                        false,
                        -1,
                        String::new(),
                        format!("failed to atomic rename to {}: {}", req.path, e),
                    );
                }
                let _ = fs::set_permissions(&req.path, fs::Permissions::from_mode(mode));
                info!("Successfully wrote file {} (mode {:o})", req.path, mode);
                (true, 0, format!("wrote {}", req.path), String::new())
            }
            Err(e) => (
                false,
                -1,
                String::new(),
                format!("failed to create tmp file {}: {}", tmp_path, e),
            ),
        }
    }

    async fn delete_config_file(&self, req: proto::DeleteConfigFile) -> (bool, i32, String, String) {
        let path_str = req.path.trim();
        if path_str.is_empty() {
            return (
                false,
                -1,
                String::new(),
                "file path cannot be empty".to_string(),
            );
        }
        let target_path = Path::new(path_str);
        if !is_allowed_config_path(target_path) {
            return (
                false,
                -1,
                String::new(),
                format!("path '{}' not allowed by agent security policy", path_str),
            );
        }

        // If target file is a WireGuard configuration (/etc/wireguard/wg42*.conf),
        // also bring down the interface and remove ip link
        if let Some(iface) = path_str
            .strip_prefix("/etc/wireguard/")
            .and_then(|s| s.strip_suffix(".conf"))
        {
            if iface.starts_with("wg42") && is_valid_iface_name(iface) {
                let _ = run_cmd("wg-quick", &["down", iface]).await;
                let _ = run_cmd("ip", &["link", "del", "dev", iface]).await;
            }
        }

        if target_path.exists() {
            if let Err(e) = fs::remove_file(target_path) {
                return (
                    false,
                    -1,
                    String::new(),
                    format!("failed to delete file '{}': {}", path_str, e),
                );
            }
            info!("Successfully deleted file: {}", path_str);
            (true, 0, format!("deleted file {}", path_str), String::new())
        } else {
            (
                true,
                0,
                format!("file '{}' does not exist, nothing to delete", path_str),
                String::new(),
            )
        }
    }

    async fn manage_interface(&self, req: proto::ManageInterface) -> (bool, i32, String, String) {
        let action = match proto::manage_interface::Action::try_from(req.action) {
            Ok(a) => a,
            Err(_) => {
                return (
                    false,
                    -1,
                    String::new(),
                    "invalid interface action".to_string(),
                )
            }
        };

        let iface = req.interface_name;
        if !is_valid_iface_name(&iface) {
            return (
                false,
                -1,
                String::new(),
                format!("invalid interface name: {}", iface),
            );
        }

        match action {
            proto::manage_interface::Action::Up => {
                match check_wg_interface_state(&iface).await.state {
                    WgInterfaceState::Started => {
                        (true, 0, format!("interface {} is already up", iface), String::new())
                    }
                    WgInterfaceState::Broken => {
                        warn!(
                            "WireGuard interface {} exists in broken/down state; tearing down before bringing up",
                            iface
                        );
                        teardown_wg_interface(&iface).await;
                        run_cmd("wg-quick", &["up", &iface]).await
                    }
                    WgInterfaceState::Missing => run_cmd("wg-quick", &["up", &iface]).await,
                }
            }
            proto::manage_interface::Action::Down => {
                let res = run_cmd("wg-quick", &["down", &iface]).await;
                if res.0 {
                    res
                } else {
                    let ip_del = run_cmd("ip", &["link", "del", "dev", &iface]).await;
                    if ip_del.0 {
                        (true, 0, ip_del.2, ip_del.3)
                    } else {
                        res
                    }
                }
            }
            proto::manage_interface::Action::Restart => {
                teardown_wg_interface(&iface).await;
                run_cmd("wg-quick", &["up", &iface]).await
            }
            proto::manage_interface::Action::SyncWg => {
                let expected_conf = format!("/etc/wireguard/{}.conf", iface);
                let conf_file = if req.config_file.is_empty() {
                    expected_conf.clone()
                } else {
                    req.config_file
                };
                if conf_file != expected_conf {
                    return (
                        false,
                        -1,
                        String::new(),
                        format!("config path '{}' not allowed for interface '{}'", conf_file, iface),
                    );
                }
                let info = check_wg_interface_state(&iface).await;
                match info.state {
                    WgInterfaceState::Started => {
                        let strip_out = tokio::process::Command::new("wg-quick")
                            .args(["strip", &conf_file])
                            .output()
                            .await;
                        let synced = match strip_out {
                            Ok(out) if out.status.success() => {
                                let mut child = match tokio::process::Command::new("wg")
                                    .args(["syncconf", &iface, "/dev/stdin"])
                                    .stdin(std::process::Stdio::piped())
                                    .stdout(std::process::Stdio::piped())
                                    .stderr(std::process::Stdio::piped())
                                    .spawn()
                                {
                                    Ok(c) => c,
                                    Err(_) => {
                                        teardown_wg_interface(&iface).await;
                                        return run_cmd("wg-quick", &["up", &iface]).await;
                                    }
                                };
                                if let Some(mut stdin) = child.stdin.take() {
                                    use tokio::io::AsyncWriteExt;
                                    let _ = stdin.write_all(&out.stdout).await;
                                }
                                match child.wait_with_output().await {
                                    Ok(res) if res.status.success() => Some((
                                        true,
                                        0,
                                        String::from_utf8_lossy(&res.stdout).to_string(),
                                        String::from_utf8_lossy(&res.stderr).to_string(),
                                    )),
                                    _ => None,
                                }
                            }
                            _ => None,
                        };
                        if let Some(res) = synced {
                            if let Ok(conf_content) = fs::read_to_string(&conf_file) {
                                if let Some(target_mtu) = extract_wg_conf_mtu(&conf_content) {
                                    if info.mtu != Some(target_mtu) {
                                        info!(
                                            "Updating MTU of WireGuard interface {} from {:?} to {}",
                                            iface, info.mtu, target_mtu
                                        );
                                        let mtu_str = target_mtu.to_string();
                                        let mtu_res = run_cmd(
                                            "ip",
                                            &["link", "set", "dev", &iface, "mtu", &mtu_str],
                                        )
                                        .await;
                                        if !mtu_res.0 {
                                            warn!(
                                                "Failed to set MTU on {} via ip link ({}); falling back to restart",
                                                iface, mtu_res.3
                                            );
                                            teardown_wg_interface(&iface).await;
                                            return run_cmd("wg-quick", &["up", &iface]).await;
                                        }
                                    }
                                }
                            }
                            res
                        } else {
                            teardown_wg_interface(&iface).await;
                            run_cmd("wg-quick", &["up", &iface]).await
                        }
                    }
                    WgInterfaceState::Broken => {
                        warn!(
                            "WireGuard interface {} exists in broken/down state; tearing down before bringing up",
                            iface
                        );
                        teardown_wg_interface(&iface).await;
                        run_cmd("wg-quick", &["up", &iface]).await
                    }
                    WgInterfaceState::Missing => run_cmd("wg-quick", &["up", &iface]).await,
                }
            }
            proto::manage_interface::Action::Delete => {
                let _ = run_cmd("wg-quick", &["down", &iface]).await;
                let _ = run_cmd("ip", &["link", "del", "dev", &iface]).await;
                let mut files_to_delete = vec![format!("/etc/wireguard/{}.conf", iface)];
                if !req.config_file.is_empty() && !files_to_delete.contains(&req.config_file) {
                    files_to_delete.push(req.config_file);
                }
                for f in &files_to_delete {
                    let p = Path::new(f);
                    if is_allowed_config_path(p) && p.exists() {
                        let _ = std::fs::remove_file(p);
                    }
                }
                (true, 0, format!("deleted interface {}", iface), String::new())
            }
        }
    }

    async fn reload_bird(&self, req: proto::ReloadBirdCmd) -> (bool, i32, String, String) {
        let bird_conf = Path::new("/etc/bird_easy42.conf");
        if bird_conf.exists() {
            if let Ok(content) = fs::read_to_string(bird_conf) {
                if content.contains("/etc/bird_easy42_dynamic.conf") {
                    if let Err(e) = ensure_dynamic_bird_config(Path::new(DYNAMIC_BIRD_CONFIG_PATH)) {
                        return (false, -1, String::new(), format!("Failed to ensure dynamic BIRD config: {}", e));
                    }
                }
            }
        }
        if req.check_only {
            run_shell("bird -p").await
        } else {
            run_shell("birdc configure").await
        }
    }

    async fn apply_nftables(&self, req: proto::ApplyNftablesCmd) -> (bool, i32, String, String) {
        let script = if req.script_path.is_empty() {
            "/etc/easy42.nft"
        } else {
            &req.script_path
        };
        if script != "/etc/easy42.nft" {
            return (
                false,
                -1,
                String::new(),
                format!("script path '{}' not allowed by agent security policy", script),
            );
        }
        let script_path = Path::new(script);
        if let Ok(metadata) = fs::metadata(script_path) {
            let mut perms = metadata.permissions();
            perms.set_mode(0o755);
            let _ = fs::set_permissions(script_path, perms);
        }
        run_cmd(script, &[]).await
    }

    async fn restart_service(&self, req: proto::RestartServiceCmd) -> (bool, i32, String, String) {
        match req.service_name.as_str() {
            "bird" => {
                run_shell("systemctl restart bird 2>/dev/null || service bird restart 2>&1").await
            }
            "wireguard" => {
                let cmd = r#"for i in $( { for c in /etc/wireguard/*.conf; do [ -f "$c" ] && { name="${c##*/}"; printf "%s\n" "${name%.conf}"; }; done; wg show interfaces 2>/dev/null | tr " " "\n"; } | sort -u ); do
  [ -n "$i" ] || continue
  wg-quick down "$i" 2>/dev/null || ip link del dev "$i" 2>/dev/null
  [ -f "/etc/wireguard/$i.conf" ] && wg-quick up "$i"
done"#;
                run_shell(cmd).await
            }
            other => (
                false,
                -1,
                String::new(),
                format!("unsupported service restart: {}", other),
            ),
        }
    }

    async fn run_looking_glass(&self, req: proto::LookingGlassCmd) -> (bool, i32, String, String) {
        let tool = match proto::looking_glass_cmd::Tool::try_from(req.tool) {
            Ok(t) => t,
            Err(_) => proto::looking_glass_cmd::Tool::Custom,
        };

        match tool {
            proto::looking_glass_cmd::Tool::Ping => {
                if !crate::validation::is_valid_host(&req.target) {
                    return (false, -1, String::new(), format!("invalid target host: {}", req.target));
                }
                let count_num: u32 = req.args.first()
                    .and_then(|s| s.parse().ok())
                    .unwrap_or(4)
                    .clamp(1, 30);
                let mut cmd_args = vec!["-c".to_string(), count_num.to_string()];
                if !req.interface.is_empty() {
                    let iface = req.interface.trim();
                    if !crate::validation::is_valid_iface_name(iface) {
                        return (false, -1, String::new(), format!("invalid interface name: {}", iface));
                    }
                    cmd_args.push("-I".to_string());
                    cmd_args.push(iface.to_string());
                }
                cmd_args.push(req.target.clone());
                let args_ref: Vec<&str> = cmd_args.iter().map(|s| s.as_str()).collect();
                run_cmd("ping", &args_ref).await
            }
            proto::looking_glass_cmd::Tool::Traceroute => {
                if !crate::validation::is_valid_host(&req.target) {
                    return (false, -1, String::new(), format!("invalid target host: {}", req.target));
                }
                run_cmd("traceroute", &[&req.target]).await
            }
            proto::looking_glass_cmd::Tool::Birdc => {
                for arg in &req.args {
                    let a = arg.trim();
                    if a.is_empty() || a.contains(';') || a.contains('&') || a.contains('|') || a.contains('`') || a.contains('$') {
                        return (false, -1, String::new(), "invalid character in birdc arguments".to_string());
                    }
                }
                let mut full_args = vec!["show"];
                let args_ref: Vec<&str> = req.args.iter().map(|s| s.as_str()).collect();
                full_args.extend(args_ref);
                run_cmd("birdc", &full_args).await
            }
            proto::looking_glass_cmd::Tool::Custom => {
                if req.command.is_empty() {
                    return (false, -1, String::new(), "empty custom command".to_string());
                }
                if let Err(e) = crate::validation::validate_adhoc_command(&req.command) {
                    return (false, -1, String::new(), e);
                }
                let words: Vec<&str> = req.command.split_whitespace().collect();
                if words.is_empty() {
                    return (false, -1, String::new(), "empty custom command".to_string());
                }
                let program = words[0];
                match program {
                    "ping" | "traceroute" | "birdc" | "ip" | "wg" | "mtr" | "whois" | "dig" => {
                        run_cmd(program, &words[1..]).await
                    }
                    _ => (
                        false,
                        -1,
                        String::new(),
                        format!(
                            "command '{}' not allowed by agent security policy",
                            program
                        ),
                    ),
                }
            }
            proto::looking_glass_cmd::Tool::TcpPing => {
                if !crate::validation::is_valid_host_port(&req.target) {
                    return (false, -1, String::new(), format!("invalid target host:port: {}", req.target));
                }
                // Native TCP ping: dial target, measure RTT, return JSON
                let target = req.target.clone();
                let timeout_secs = if req.timeout_seconds > 0 { req.timeout_seconds.min(30) } else { 10 };
                // Repeat count from args[0], default 4
                let count: u32 = req.args.first()
                    .and_then(|s| s.parse().ok())
                    .unwrap_or(4)
                    .clamp(1, 20);

                run_tcp_ping(&target, count, timeout_secs).await
            }
            proto::looking_glass_cmd::Tool::Http => {
                // Native HTTP probe: GET the URL, measure TTFB until response headers arrive.
                let timeout_secs = if req.timeout_seconds > 0 { req.timeout_seconds.min(30) } else { 10 };
                let count: u32 = req.args.first()
                    .and_then(|s| s.parse().ok())
                    .unwrap_or(1);
                run_http_probe(&req.target, count, timeout_secs).await
            }
        }
    }

    fn probe_system(&self) -> (bool, i32, String, String) {
        let hostname = fs::read_to_string("/proc/sys/kernel/hostname")
            .unwrap_or_default()
            .trim()
            .to_string();

        let mut configs = HashMap::new();
        if let Ok(entries) = fs::read_dir("/etc/wireguard") {
            for entry in entries.flatten() {
                let path = entry.path();
                if let Some(file_name) = path.file_name().and_then(|n| n.to_str()) {
                    if file_name.starts_with("wg42") && file_name.ends_with(".conf") {
                        let iface = file_name.trim_end_matches(".conf").to_string();
                        if let Ok(content) = fs::read_to_string(&path) {
                            let mut hasher = Sha256::new();
                            let normalized = content.replace("\r\n", "\n");
                            let normalized_trimmed = normalized.trim_end();
                            hasher.update(normalized_trimmed.as_bytes());
                            let hash: String = hasher.finalize().iter().map(|b| format!("{b:02x}")).collect();

                            configs.insert(
                                iface,
                                ProbeConfigFile {
                                    path: path.to_string_lossy().to_string(),
                                    content,
                                    hash,
                                },
                            );
                        }
                    }
                }
            }
        }

        let hosts_hash = crate::hosts::get_current_hosts_hash(&crate::hosts::get_hosts_path());
        let (app_hashes, app_files) = self.apps_manager.get_installed_app_info();
        let result = ProbeSystemResult {
            hostname,
            configs,
            hosts_hash,
            app_hashes,
            app_files,
        };

        match serde_json::to_string(&result) {
            Ok(json) => (true, 0, json, String::new()),
            Err(e) => (
                false,
                -1,
                String::new(),
                format!("failed to serialize probe result: {}", e),
            ),
        }
    }

    /// Collects the root SSH public keys and reports the current hashes of the
    /// Easy42 blocks in known_hosts / authorized_keys.
    fn fetch_ssh_keys(&self) -> (bool, i32, String, String) {
        #[derive(Serialize)]
        struct SerializableSshKey {
            algorithm: String,
            key: String,
            comment: String,
            path: String,
            kind: String,
        }

        #[derive(Serialize)]
        struct SshKeysResult {
            ssh_keys: Vec<SerializableSshKey>,
            ssh_keys_enabled: bool,
            known_hosts_hash: String,
            authorized_keys_hash: String,
        }

        let enabled = !self.is_apps_disabled();
        let keys = if enabled {
            crate::ssh_keys::collect_all_public_keys(
                &crate::ssh_keys::get_ssh_dir(),
                &crate::ssh_keys::get_host_key_dirs(),
            )
        } else {
            Vec::new()
        };
        let result = SshKeysResult {
            ssh_keys: keys
                .into_iter()
                .map(|k| SerializableSshKey {
                    algorithm: k.algorithm,
                    key: k.key,
                    comment: k.comment,
                    path: k.path,
                    kind: k.kind,
                })
                .collect(),
            ssh_keys_enabled: enabled,
            known_hosts_hash: crate::ssh_keys::get_current_block_hash(
                &crate::ssh_keys::known_hosts_path(),
            ),
            authorized_keys_hash: crate::ssh_keys::get_current_block_hash(
                &crate::ssh_keys::authorized_keys_path(),
            ),
        };

        match serde_json::to_string(&result) {
            Ok(json) => (true, 0, json, String::new()),
            Err(e) => (
                false,
                -1,
                String::new(),
                format!("failed to serialize SSH keys result: {}", e),
            ),
        }
    }

    /// Atomically writes the desired Easy42 block into known_hosts or authorized_keys.
    fn sync_ssh_keys(&self, req: &proto::SyncActionCmd) -> (bool, i32, String, String) {
        if self.is_apps_disabled() {
            return (
                false,
                1,
                String::new(),
                "SSH key management is disabled on this node (disable_apps = true in agent.json)"
                    .to_string(),
            );
        }
        let kind = match crate::ssh_keys::SshKeyFileKind::from_target_path(&req.target_file) {
            Some(k) => k,
            None => {
                return (
                    false,
                    -1,
                    String::new(),
                    format!(
                        "target file '{}' is not managed by Easy42 (expected /root/.ssh/known_hosts or /root/.ssh/authorized_keys)",
                        req.target_file
                    ),
                )
            }
        };
        // The controller sends the fully rendered block in `file_content`, which
        // is authoritative (known_hosts entries carry host name lists that are
        // not part of `ssh_keys`). `ssh_keys` is only used by older controllers.
        let desired_block = std::str::from_utf8(&req.file_content).ok();
        match crate::ssh_keys::update_key_file(
            &crate::ssh_keys::get_ssh_dir(),
            kind,
            &req.ssh_keys,
            desired_block,
            &format!(".ez42tmp.{}", std::process::id()),
        ) {
            Ok((modified, hash)) => (
                true,
                0,
                format!(
                    "{} updated: modified={}, hash={}",
                    req.target_file, modified, hash
                ),
                String::new(),
            ),
            Err(e) => (
                false,
                1,
                String::new(),
                format!("failed to update {}: {}", req.target_file, e),
            ),
        }
    }

    fn sync_hosts(&self, req: proto::SyncHostsCmd) -> (bool, i32, String, String) {
        match crate::hosts::update_hosts_file(
            &crate::hosts::get_hosts_path(),
            &crate::hosts::get_hosts_tmp_path(),
            req.hosts,
        ) {
            Ok((updated, hash)) => {
                (
                    true,
                    0,
                    format!("hosts updated: modified={}, hash={}", updated, hash),
                    String::new(),
                )
            }
            Err(e) => {
                (
                    false,
                    1,
                    String::new(),
                    format!("failed to update /etc/hosts: {}", e),
                )
            }
        }
    }

    async fn execute_sync_action(&self, req: proto::SyncActionCmd) -> (bool, i32, String, String) {
        let (pre_hook_opt, post_hook_opt, node_name) = self.get_hooks_and_node();

        let mut envs = HashMap::new();
        envs.insert("EASY42_SYNC_NODE".to_string(), node_name);
        envs.insert("EASY42_SYNC_ACTION".to_string(), req.action_type.clone());
        envs.insert("EASY42_SYNC_INTERFACE".to_string(), req.interface_name.clone());
        envs.insert("EASY42_SYNC_TARGET_FILE".to_string(), req.target_file.clone());
        envs.insert("EASY42_SYNC_DESCRIPTION".to_string(), req.description.clone());
        envs.insert("EASY42_SYNC_DIFF_STATUS".to_string(), req.diff_status.clone());

        // 1. Run pre_sync hook if defined
        if let Some(ref hook) = pre_hook_opt {
            let mut pre_envs = envs.clone();
            pre_envs.insert("EASY42_SYNC_PHASE".to_string(), "pre".to_string());
            pre_envs.insert("EASY42_HOOK".to_string(), "pre_sync".to_string());
            info!("Executing pre_sync hook for action: {}", req.action_type);

            let (hook_ok, hook_code, hook_out, hook_err) =
                run_hook_script(hook, &pre_envs, Duration::from_secs(60)).await;

            if !hook_ok {
                let err_msg = if !hook_err.trim().is_empty() {
                    format!("pre_sync hook failed (exit code {}): {}", hook_code, hook_err.trim())
                } else if !hook_out.trim().is_empty() {
                    format!("pre_sync hook failed (exit code {}): {}", hook_code, hook_out.trim())
                } else {
                    format!("pre_sync hook failed with exit code {}", hook_code)
                };
                return (false, hook_code, hook_out, err_msg);
            }
        }

        // 2. Execute the sync action
        let is_delete = matches!(
            req.action_type.as_str(),
            "delete_config" | "delete_wg" | "down_wg" | "delete_file" | "down_interface"
        ) || req.diff_status.as_str() == "delete";

        let (action_ok, action_code, mut action_out, action_err) = if is_delete
            && crate::ssh_keys::SshKeyFileKind::from_target_path(&req.target_file).is_some()
        {
            // Managed SSH key files are never deleted as a whole: a "delete"
            // action removes only the Easy42 block and keeps every foreign line
            // (removing the file would wipe manually added trusted hosts/keys).
            self.sync_ssh_keys(&req)
        } else if is_delete {
            let mut iface = req.interface_name.clone();
            if iface.is_empty() && !req.target_file.is_empty() {
                if let Some(name) = Path::new(&req.target_file)
                    .file_stem()
                    .and_then(|s| s.to_str())
                {
                    if name.starts_with("wg42") && is_valid_iface_name(name) {
                        iface = name.to_string();
                    }
                }
            }

            if !iface.is_empty() && is_valid_iface_name(&iface) {
                let _ = run_cmd("wg-quick", &["down", &iface]).await;
                let _ = run_cmd("ip", &["link", "del", "dev", &iface]).await;
            }

            let mut files_to_delete = Vec::new();
            if !req.target_file.is_empty() {
                files_to_delete.push(req.target_file.clone());
            }
            if !iface.is_empty() {
                let default_wg_path = format!("/etc/wireguard/{}.conf", iface);
                if !files_to_delete.contains(&default_wg_path) {
                    files_to_delete.push(default_wg_path);
                }
            }

            let mut del_err = String::new();
            let mut del_success = true;
            for f in &files_to_delete {
                let p = Path::new(f);
                if !is_allowed_config_path(p) {
                    del_success = false;
                    del_err = format!("path '{}' not allowed by agent security policy", f);
                    break;
                }
                if p.exists() {
                    if let Err(e) = fs::remove_file(p) {
                        del_success = false;
                        del_err = format!("failed to remove file {}: {}", f, e);
                        break;
                    }
                    info!("Successfully removed config file {}", f);
                }
            }

            if del_success {
                let msg = if !iface.is_empty() {
                    format!("deleted interface {} and removed config file", iface)
                } else if !files_to_delete.is_empty() {
                    format!("deleted file(s): {}", files_to_delete.join(", "))
                } else {
                    "delete action completed".to_string()
                };
                (true, 0, msg, String::new())
            } else {
                (false, -1, String::new(), del_err)
            }
        } else {
            match req.action_type.as_str() {
                "sync_hosts" => {
                    self.sync_hosts(proto::SyncHostsCmd {
                        hosts: req.hosts,
                    })
                }
                "sync_ssh_keys" => self.sync_ssh_keys(&req),
            "sync_bird" => {
                let content_str = String::from_utf8_lossy(&req.file_content);
                if content_str.contains("/etc/bird_easy42_dynamic.conf") {
                    if let Err(e) = ensure_dynamic_bird_config(Path::new(DYNAMIC_BIRD_CONFIG_PATH)) {
                        return (false, -1, String::new(), format!("Failed to ensure dynamic BIRD config: {}", e));
                    }
                }
                let (write_ok, write_code, write_out, write_err) = self.apply_config_file(proto::ApplyConfigFile {
                    path: req.target_file.clone(),
                    content: req.file_content,
                    file_mode: if req.file_mode != 0 { req.file_mode } else { 0o644 },
                    sha256_hash: req.sha256_hash,
                });
                if !write_ok {
                    (write_ok, write_code, write_out, write_err)
                } else {
                    self.reload_bird(proto::ReloadBirdCmd { check_only: false }).await
                }
            }
            "sync_nftables" => {
                let file_mode = if req.file_mode != 0 { req.file_mode } else { 0o755 };
                let (write_ok, write_code, write_out, write_err) = self.apply_config_file(proto::ApplyConfigFile {
                    path: req.target_file.clone(),
                    content: req.file_content,
                    file_mode,
                    sha256_hash: req.sha256_hash,
                });
                if !write_ok {
                    (write_ok, write_code, write_out, write_err)
                } else {
                    self.apply_nftables(proto::ApplyNftablesCmd {
                        script_path: req.target_file.clone(),
                    })
                    .await
                }
            }
            "sync_roa" => {
                let (write_ok, write_code, write_out, write_err) = self.apply_config_file(proto::ApplyConfigFile {
                    path: req.target_file.clone(),
                    content: req.file_content,
                    file_mode: if req.file_mode != 0 { req.file_mode } else { 0o644 },
                    sha256_hash: req.sha256_hash,
                });
                if !write_ok {
                    (write_ok, write_code, write_out, write_err)
                } else {
                    self.reload_bird(proto::ReloadBirdCmd { check_only: false }).await
                }
            }
            _ => {
                // Default: WireGuard sync (sync_wg)
                let file_mode = if req.file_mode != 0 { req.file_mode } else { 0o600 };
                let (write_ok, write_code, write_out, write_err) = self.apply_config_file(proto::ApplyConfigFile {
                    path: req.target_file.clone(),
                    content: req.file_content,
                    file_mode,
                    sha256_hash: req.sha256_hash,
                });
                if !write_ok {
                    (write_ok, write_code, write_out, write_err)
                } else {
                    self.manage_interface(proto::ManageInterface {
                        interface_name: req.interface_name.clone(),
                        action: proto::manage_interface::Action::SyncWg as i32,
                        config_file: req.target_file.clone(),
                    })
                    .await
                }
            }
        }
    };

        // 3. Run post_sync hook if defined
        if let Some(ref hook) = post_hook_opt {
            let mut post_envs = envs;
            post_envs.insert("EASY42_SYNC_PHASE".to_string(), "post".to_string());
            post_envs.insert("EASY42_HOOK".to_string(), "post_sync".to_string());
            post_envs.insert(
                "EASY42_SYNC_SUCCESS".to_string(),
                if action_ok { "true".to_string() } else { "false".to_string() },
            );
            post_envs.insert(
                "EASY42_SYNC_STATUS".to_string(),
                if action_ok { "success".to_string() } else { "failed".to_string() },
            );
            post_envs.insert("EASY42_SYNC_EXIT_CODE".to_string(), action_code.to_string());
            post_envs.insert("EASY42_SYNC_ERROR".to_string(), action_err.clone());
            info!("Executing post_sync hook for action: {}", req.action_type);

            let (post_ok, post_code, post_out, post_err) =
                run_hook_script(hook, &post_envs, Duration::from_secs(60)).await;

            if !post_ok {
                let err_msg = if !post_err.trim().is_empty() {
                    format!("post_sync hook failed (exit code {}): {}", post_code, post_err.trim())
                } else if !post_out.trim().is_empty() {
                    format!("post_sync hook failed (exit code {}): {}", post_code, post_out.trim())
                } else {
                    format!("post_sync hook failed with exit code {}", post_code)
                };
                if action_ok {
                    return (false, post_code, action_out, err_msg);
                } else {
                    return (
                        false,
                        action_code,
                        action_out,
                        format!("{}; {}", action_err, err_msg),
                    );
                }
            } else if !post_out.trim().is_empty() {
                if !action_out.is_empty() {
                    action_out.push('\n');
                }
                action_out.push_str(&post_out);
            }
        }

        (action_ok, action_code, action_out, action_err)
    }
}

#[cfg(target_os = "linux")]
fn get_tcp_mss(stream: &TcpStream) -> (Option<u32>, Option<u32>, bool) {
    use std::mem::MaybeUninit;
    use std::os::unix::io::AsRawFd;

    let fd = stream.as_raw_fd();
    let mut info = MaybeUninit::<libc::tcp_info>::zeroed();
    let mut len = std::mem::size_of::<libc::tcp_info>() as libc::socklen_t;

    let ret = unsafe {
        libc::getsockopt(
            fd,
            libc::IPPROTO_TCP,
            libc::TCP_INFO,
            info.as_mut_ptr() as *mut libc::c_void,
            &mut len,
        )
    };

    if ret == 0 {
        let info = unsafe { info.assume_init() };
        let local_mss = if info.tcpi_advmss > 0 {
            Some(info.tcpi_advmss as u32)
        } else {
            None
        };
        let remote_mss = if info.tcpi_snd_mss > 0 {
            Some(info.tcpi_snd_mss as u32)
        } else {
            None
        };
        // TCPI_OPT_TIMESTAMPS = 1 in linux/tcp.h
        let ts = (info.tcpi_options & 1) != 0;
        (local_mss, remote_mss, ts)
    } else {
        (None, None, false)
    }
}

#[cfg(not(target_os = "linux"))]
fn get_tcp_mss(_stream: &TcpStream) -> (Option<u32>, Option<u32>, bool) {
    (None, None, false)
}

/// run_tcp_ping connects to `host:port` `count` times, measuring TCP handshake RTT each time.
/// Returns JSON-encoded TCPPingResult on stdout, or an error message on stderr.
pub(crate) async fn run_tcp_ping(target: &str, count: u32, timeout_secs: u32) -> (bool, i32, String, String) {
    // Parse "host:port" or "[ipv6]:port"
    let addrs: Vec<SocketAddr> = match target.to_socket_addrs() {
        Ok(iter) => iter.collect(),
        Err(e) => {
            return (
                false,
                -1,
                String::new(),
                format!("failed to resolve '{}': {}", target, e),
            )
        }
    };
    if addrs.is_empty() {
        return (
            false,
            -1,
            String::new(),
            format!("no addresses resolved for '{}'", target),
        );
    }
    let addr = addrs[0];
    let timeout = Duration::from_secs(timeout_secs as u64);

    let mut rtts: Vec<f64> = Vec::new();
    let mut failures: u32 = 0;
    let mut local_mss: Option<u32> = None;
    let mut remote_mss: Option<u32> = None;
    let mut tcp_timestamps = false;

    for _ in 0..count {
        let addr_clone = addr;
        let timeout_clone = timeout;
        let probe_start = Instant::now();
        let result = tokio::task::spawn_blocking(move || {
            let stream = TcpStream::connect_timeout(&addr_clone, timeout_clone)?;
            let mss = get_tcp_mss(&stream);
            Ok::<_, std::io::Error>(mss)
        })
        .await;

        match result {
            Ok(Ok((lm, rm, ts))) => {
                let rtt_ms = probe_start.elapsed().as_secs_f64() * 1000.0;
                rtts.push(rtt_ms);
                if local_mss.is_none() && lm.is_some() {
                    local_mss = lm;
                }
                if remote_mss.is_none() && rm.is_some() {
                    remote_mss = rm;
                }
                tcp_timestamps = ts;
            }
            _ => {
                failures += 1;
            }
        }

        // Small pause between probes to avoid overwhelming the target
        if count > 1 {
            tokio::time::sleep(Duration::from_millis(200)).await;
        }
    }

    let packets_sent = count;
    let packets_received = rtts.len() as u32;
    let loss_pct = if packets_sent > 0 {
        (failures as f64 / packets_sent as f64) * 100.0
    } else {
        100.0
    };

    let (min_rtt, max_rtt, avg_rtt, mdev_rtt) = if !rtts.is_empty() {
        let min = rtts.iter().cloned().fold(f64::INFINITY, f64::min);
        let max = rtts.iter().cloned().fold(f64::NEG_INFINITY, f64::max);
        let avg = rtts.iter().sum::<f64>() / rtts.len() as f64;
        let variance = rtts.iter().map(|&r| (r - avg).powi(2)).sum::<f64>() / rtts.len() as f64;
        let mdev = variance.sqrt();
        (min, max, avg, mdev)
    } else {
        (0.0, 0.0, 0.0, 0.0)
    };

    // Build structured JSON output matching TCPPingResult on the server side
    let target_json = serde_json::to_string(target).unwrap_or_else(|_| "\"\"".to_string());
    let addr_json = serde_json::to_string(&addr.to_string()).unwrap_or_else(|_| "\"\"".to_string());
    let mut json = format!(
        r#"{{"target":{target},"resolved_addr":{addr},"packets_sent":{ps},"packets_received":{pr},"packet_loss_pct":{loss:.2},"min_rtt_ms":{min:.3},"avg_rtt_ms":{avg:.3},"max_rtt_ms":{max:.3},"mdev_rtt_ms":{mdev:.3},"rtts":[{rtts_json}]"#,
        target = target_json,
        addr = addr_json,
        ps = packets_sent,
        pr = packets_received,
        loss = loss_pct,
        min = min_rtt,
        avg = avg_rtt,
        max = max_rtt,
        mdev = mdev_rtt,
        rtts_json = rtts.iter().map(|r| format!("{:.3}", r)).collect::<Vec<_>>().join(","),
    );
    if let Some(lm) = local_mss {
        json.push_str(&format!(r#","local_mss":{}"#, lm));
    }
    if let Some(rm) = remote_mss {
        json.push_str(&format!(r#","remote_mss":{}"#, rm));
    }
    if tcp_timestamps {
        json.push_str(r#","tcp_timestamps":true"#);
    }
    json.push('}');

    let success = packets_received > 0;
    let exit_code = if success { 0 } else { 1 };
    (success, exit_code, json, String::new())
}

/// Validates that `raw` is an http:// or https:// URL with a host and no embedded
/// credentials / control characters, mirroring the server-side validation.
pub(crate) fn is_valid_http_url(raw: &str) -> bool {
    let s = raw.trim();
    if s.is_empty() || s.len() > 2048 {
        return false;
    }
    // Reject control characters and whitespace up front
    if s.chars().any(|c| c.is_control() || c.is_whitespace()) {
        return false;
    }
    let rest = match s.get(..8).filter(|p| p.eq_ignore_ascii_case("https://")) {
        Some(_) => &s[8..],
        None => match s.get(..7).filter(|p| p.eq_ignore_ascii_case("http://")) {
            Some(_) => &s[7..],
            None => return false,
        },
    };
    // No userinfo (user:pass@) is permitted
    if rest.contains('@') {
        return false;
    }
    let authority = rest.split(['/', '?', '#']).next().unwrap_or("");
    if authority.is_empty() {
        return false;
    }
    // Validate the host portion, dropping an optional port suffix.
    if let Some(bracketed) = authority.strip_prefix('[') {
        // [ipv6] or [ipv6]:port
        let Some((_, after)) = bracketed.split_once(']') else {
            return false;
        };
        return match after {
            "" => true,
            _ => match after.strip_prefix(':') {
                Some(port) => !port.is_empty() && port.chars().all(|c| c.is_ascii_digit()),
                None => false,
            },
        };
    }
    let host = match authority.rsplit_once(':') {
        Some((h, port)) => {
            if port.is_empty() || !port.chars().all(|c| c.is_ascii_digit()) {
                return false;
            }
            h
        }
        None => authority,
    };
    !host.is_empty()
}

struct HttpProbeOutcome {
    status_code: u16,
    status: String,
    ttfb_ms: f64,
}

/// Performs a single GET request and measures time-to-first-byte.
/// The request is a plain GET, redirects are not followed, and the response
/// body is never read: only the status code from the response header is used.
fn http_probe_once(url: &str, timeout: Duration) -> Result<HttpProbeOutcome, String> {
    let started = Instant::now();
    let response = ureq::get(url)
        .config()
        .http_status_as_error(false)
        .max_redirects(0)
        .timeout_global(Some(timeout))
        .build()
        .call();
    let res = match response {
        Ok(r) => r,
        Err(e) => return Err(format!("request failed: {}", e)),
    };
    let ttfb_ms = started.elapsed().as_secs_f64() * 1000.0;

    let status = res.status();
    let status_code = status.as_u16();
    let reason = status.canonical_reason().unwrap_or("").to_string();
    // Drop the response/connection immediately without reading the body.
    drop(res);

    Ok(HttpProbeOutcome {
        status_code,
        status: format!("{} {}", status_code, reason).trim().to_string(),
        ttfb_ms,
    })
}

/// run_http_probe sends `count` GET requests to `url`, measuring time-to-first-byte
/// for each response. Redirects are not followed and response bodies are not read.
/// Returns JSON-encoded HTTPResult on stdout, or an error message on stderr.
pub(crate) async fn run_http_probe(url: &str, count: u32, timeout_secs: u32) -> (bool, i32, String, String) {
    if !is_valid_http_url(url) {
        return (
            false,
            -1,
            String::new(),
            format!("invalid http(s) URL: {}", url),
        );
    }

    let count = count.clamp(1, 5);
    let timeout = Duration::from_secs(timeout_secs.max(1) as u64);

    let mut probes: Vec<(Option<HttpProbeOutcome>, Option<String>)> = Vec::new();
    for _ in 0..count {
        let url_owned = url.to_string();
        let result = tokio::task::spawn_blocking(move || http_probe_once(&url_owned, timeout)).await;
        match result {
            Ok(Ok(outcome)) => probes.push((Some(outcome), None)),
            Ok(Err(e)) => probes.push((None, Some(e))),
            Err(e) => probes.push((None, Some(format!("probe task failed: {}", e)))),
        }
        if count > 1 {
            tokio::time::sleep(Duration::from_millis(200)).await;
        }
    }

    let packets_sent = count;
    let ttfb_samples: Vec<f64> = probes
        .iter()
        .filter_map(|(o, _)| o.as_ref().map(|o| o.ttfb_ms))
        .collect();
    let packets_received = ttfb_samples.len() as u32;
    let loss_pct = if packets_sent > 0 {
        ((packets_sent - packets_received) as f64 / packets_sent as f64) * 100.0
    } else {
        100.0
    };

    let (min_ttfb, max_ttfb, avg_ttfb, mdev_ttfb) = if !ttfb_samples.is_empty() {
        let min = ttfb_samples.iter().cloned().fold(f64::INFINITY, f64::min);
        let max = ttfb_samples.iter().cloned().fold(f64::NEG_INFINITY, f64::max);
        let avg = ttfb_samples.iter().sum::<f64>() / ttfb_samples.len() as f64;
        let variance = ttfb_samples.iter().map(|&r| (r - avg).powi(2)).sum::<f64>() / ttfb_samples.len() as f64;
        (min, max, avg, variance.sqrt())
    } else {
        (0.0, 0.0, 0.0, 0.0)
    };

    let mut status_codes: Vec<u16> = probes
        .iter()
        .filter_map(|(o, _)| o.as_ref().map(|o| o.status_code))
        .collect();
    status_codes.dedup();

    let probes_json: Vec<serde_json::Value> = probes
        .iter()
        .map(|(outcome, err)| match outcome {
            Some(o) => serde_json::json!({
                "status_code": o.status_code,
                "status": o.status,
                "ttfb_ms": (o.ttfb_ms * 1000.0).round() / 1000.0,
            }),
            None => serde_json::json!({
                "status_code": 0,
                "status": "",
                "ttfb_ms": 0.0,
                "error": err.clone().unwrap_or_default(),
            }),
        })
        .collect();

    let payload = serde_json::json!({
        "target": url,
        "packets_sent": packets_sent,
        "packets_received": packets_received,
        "packet_loss_pct": (loss_pct * 100.0).round() / 100.0,
        "min_ttfb_ms": (min_ttfb * 1000.0).round() / 1000.0,
        "avg_ttfb_ms": (avg_ttfb * 1000.0).round() / 1000.0,
        "max_ttfb_ms": (max_ttfb * 1000.0).round() / 1000.0,
        "mdev_ttfb_ms": (mdev_ttfb * 1000.0).round() / 1000.0,
        "status_codes": status_codes,
        "probes": probes_json,
    });

    let json = match serde_json::to_string(&payload) {
        Ok(s) => s,
        Err(e) => {
            return (
                false,
                -1,
                String::new(),
                format!("failed to serialize http probe result: {}", e),
            )
        }
    };

    let success = packets_received > 0;
    let exit_code = if success { 0 } else { 1 };
    // Surface the last probe error on stderr when every attempt failed.
    let stderr = if success {
        String::new()
    } else {
        probes
            .last()
            .and_then(|(_, e)| e.clone())
            .unwrap_or_default()
    };
    (success, exit_code, json, stderr)
}

pub(crate) async fn run_cmd(program: &str, args: &[&str]) -> (bool, i32, String, String) {
    use tokio::process::Command;
    let mut cmd = Command::new(program);
    cmd.args(args);
    match tokio::time::timeout(std::time::Duration::from_secs(30), cmd.output()).await {
        Ok(Ok(output)) => {
            let code = output.status.code().unwrap_or(-1);
            let stdout = String::from_utf8_lossy(&output.stdout).to_string();
            let stderr = String::from_utf8_lossy(&output.stderr).to_string();
            (output.status.success(), code, stdout, stderr)
        }
        Ok(Err(e)) => (
            false,
            -1,
            String::new(),
            format!("failed to execute {}: {}", program, e),
        ),
        Err(_) => (
            false,
            -1,
            String::new(),
            format!("command {} timed out after 30s", program),
        ),
    }
}

pub(crate) async fn run_shell(cmd_str: &str) -> (bool, i32, String, String) {
    run_shell_with_timeout(cmd_str, std::time::Duration::from_secs(30)).await
}

pub(crate) async fn run_shell_with_timeout(
    cmd_str: &str,
    timeout_duration: std::time::Duration,
) -> (bool, i32, String, String) {
    use tokio::process::Command;
    let mut cmd = Command::new("sh");
    cmd.arg("-c").arg(cmd_str);
    match tokio::time::timeout(timeout_duration, cmd.output()).await {
        Ok(Ok(output)) => {
            let code = output.status.code().unwrap_or(-1);
            let stdout = String::from_utf8_lossy(&output.stdout).to_string();
            let stderr = String::from_utf8_lossy(&output.stderr).to_string();
            (output.status.success(), code, stdout, stderr)
        }
        Ok(Err(e)) => (false, -1, String::new(), format!("failed to run sh: {}", e)),
        Err(_) => (
            false,
            -1,
            String::new(),
            format!("command timed out after {}s", timeout_duration.as_secs()),
        ),
    }
}

fn get_system_hostname() -> String {
    std::fs::read_to_string("/proc/sys/kernel/hostname")
        .map(|s| s.trim().to_string())
        .unwrap_or_else(|_| "unknown".to_string())
}

async fn run_hook_script(
    cmd_str: &str,
    envs: &HashMap<String, String>,
    timeout_duration: Duration,
) -> (bool, i32, String, String) {
    use tokio::process::Command;
    let mut cmd = Command::new("sh");
    cmd.arg("-c").arg(cmd_str);
    for (k, v) in envs {
        cmd.env(k, v);
    }
    match tokio::time::timeout(timeout_duration, cmd.output()).await {
        Ok(Ok(output)) => {
            let code = output.status.code().unwrap_or(-1);
            let stdout = String::from_utf8_lossy(&output.stdout).to_string();
            let stderr = String::from_utf8_lossy(&output.stderr).to_string();
            (output.status.success(), code, stdout, stderr)
        }
        Ok(Err(e)) => (false, -1, String::new(), format!("failed to run hook: {}", e)),
        Err(_) => (
            false,
            -1,
            String::new(),
            format!("hook timed out after {:?}", timeout_duration),
        ),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::Path;

    #[test]
    fn test_allowed_config_paths() {
        // Valid exact paths
        assert!(is_allowed_config_path(Path::new("/etc/easy42.nft")));
        assert!(is_allowed_config_path(Path::new("/etc/bird_easy42.conf")));
        assert!(is_allowed_config_path(Path::new("/etc/bird_easy42_dynamic.conf")));
        assert!(!is_allowed_config_path(Path::new("/etc/easy42/agent.json")));

        // Valid WireGuard configs
        assert!(is_allowed_config_path(Path::new("/etc/wireguard/wg42_node1.conf")));
        assert!(is_allowed_config_path(Path::new("/etc/wireguard/wg42.conf")));

        // Valid ROA configs
        assert!(is_allowed_config_path(Path::new("/etc/easy42_policy1_roa4.conf")));
        assert!(is_allowed_config_path(Path::new("/etc/easy42_policy1_roa6.conf")));

        // Valid test paths
        assert!(is_allowed_config_path(Path::new("/tmp/test.conf")));
        assert!(is_allowed_config_path(Path::new("/tmp/sub/dir/test.txt")));

        // Invalid paths - loose prefixes that must be rejected
        assert!(!is_allowed_config_path(Path::new("/etc/wireguard/other.conf")));
        assert!(!is_allowed_config_path(Path::new("/etc/wireguard/wg42_toolongname12345.conf")));
        assert!(!is_allowed_config_path(Path::new("/etc/bird/bird.conf")));
        assert!(!is_allowed_config_path(Path::new("/etc/bird.conf")));
        assert!(!is_allowed_config_path(Path::new("/etc/nftables.conf")));
        assert!(!is_allowed_config_path(Path::new("/etc/easy42/evil.sh")));
        assert!(!is_allowed_config_path(Path::new("/etc/cron.d/backdoor")));
        assert!(!is_allowed_config_path(Path::new("/root/.ssh/id_ed25519")));
        assert!(!is_allowed_config_path(Path::new("/root/.ssh/config")));
        assert!(!is_allowed_config_path(Path::new("/etc/sudoers.d/easy42")));

        // Path traversal attempts
        assert!(!is_allowed_config_path(Path::new("/etc/wireguard/../cron.d/backdoor")));
        assert!(!is_allowed_config_path(Path::new("/tmp/../etc/shadow")));

        // Relative paths
        assert!(!is_allowed_config_path(Path::new("etc/easy42.nft")));
    }

    #[test]
    fn test_valid_iface_name() {
        assert!(is_valid_iface_name("wg42"));
        assert!(is_valid_iface_name("wg42_a_b"));
        assert!(is_valid_iface_name("wg-0"));
        assert!(is_valid_iface_name("eth0"));

        assert!(!is_valid_iface_name(""));
        assert!(!is_valid_iface_name("this_name_is_way_too_long_for_ifname"));
        assert!(!is_valid_iface_name("wg42;rm -rf"));
        assert!(!is_valid_iface_name("wg 42"));
        assert!(!is_valid_iface_name("wg$foo"));
    }

    #[tokio::test]
    async fn test_sync_action_hooks_success_and_env_vars() {
        let tmp_dir = tempfile::tempdir().unwrap();
        let pre_flag = tmp_dir.path().join("pre_ran.txt");
        let post_flag = tmp_dir.path().join("post_ran.txt");
        let target_file = tmp_dir.path().join("test_roa.conf");

        let pre_hook = format!(
            "echo $EASY42_SYNC_NODE:$EASY42_SYNC_ACTION:$EASY42_SYNC_TARGET_FILE:$EASY42_SYNC_PHASE > {}",
            pre_flag.to_str().unwrap()
        );
        let post_hook = format!(
            "echo $EASY42_SYNC_NODE:$EASY42_SYNC_SUCCESS:$EASY42_SYNC_STATUS:$EASY42_SYNC_PHASE > {}",
            post_flag.to_str().unwrap()
        );

        let mut config = AgentConfig::default();
        config.node_name = Some("node-test-1".to_string());
        config.pre_sync = Some(pre_hook);
        config.post_sync = Some(post_hook);

        let executor = CommandExecutor::new(config);
        let req = proto::SyncActionCmd {
            action_type: "sync_roa".to_string(),
            interface_name: String::new(),
            target_file: target_file.to_str().unwrap().to_string(),
            file_content: b"roa 10.0.0.0/24 max 24 as 4200000000;".to_vec(),
            file_mode: 0o644,
            sha256_hash: String::new(),
            hosts: Vec::new(),
            description: "Apply ROA test".to_string(),
            diff_status: "update".to_string(),
            ssh_keys: Vec::new(),
        };

        let (success, code, _stdout, stderr) = executor.execute_sync_action(req).await;
        assert!(success, "sync action should succeed, err: {}", stderr);
        assert_eq!(code, 0);

        // Verify pre hook ran with proper env vars
        let pre_content = fs::read_to_string(&pre_flag).unwrap();
        assert_eq!(
            pre_content.trim(),
            format!("node-test-1:sync_roa:{}:pre", target_file.to_str().unwrap())
        );

        // Verify post hook ran with proper env vars
        let post_content = fs::read_to_string(&post_flag).unwrap();
        assert_eq!(post_content.trim(), "node-test-1:true:success:post");

        // Verify file was written
        assert!(target_file.exists());
        let file_content = fs::read_to_string(&target_file).unwrap();
        assert_eq!(file_content, "roa 10.0.0.0/24 max 24 as 4200000000;");
    }

    #[tokio::test]
    async fn test_sync_action_pre_hook_failure_blocks_sync() {
        let tmp_dir = tempfile::tempdir().unwrap();
        let target_file = tmp_dir.path().join("blocked_roa.conf");

        let mut config = AgentConfig::default();
        config.node_name = Some("node-test-2".to_string());
        // pre hook intentionally exits with 42
        config.pre_sync = Some("echo 'pre-check failed' >&2; exit 42".to_string());
        config.post_sync = Some("echo 'post should not run' >> /tmp/should_not_exist".to_string());

        let executor = CommandExecutor::new(config);
        let req = proto::SyncActionCmd {
            action_type: "sync_roa".to_string(),
            interface_name: String::new(),
            target_file: target_file.to_str().unwrap().to_string(),
            file_content: b"should not be written".to_vec(),
            file_mode: 0o644,
            sha256_hash: String::new(),
            hosts: Vec::new(),
            description: "Apply blocked ROA".to_string(),
            diff_status: "update".to_string(),
            ssh_keys: Vec::new(),
        };

        let (success, code, _stdout, stderr) = executor.execute_sync_action(req).await;
        assert!(!success, "sync action should fail due to pre_sync hook");
        assert_eq!(code, 42);
        assert!(stderr.contains("pre_sync hook failed"));
        assert!(stderr.contains("pre-check failed"));

        // File must NOT have been written
        assert!(!target_file.exists(), "Target file must not be created when pre_sync fails");
    }

    #[tokio::test]
    async fn test_sync_action_dynamic_config_reload() {
        let tmp_dir = tempfile::tempdir().unwrap();
        let config_path = tmp_dir.path().join("agent.json");
        let flag_file = tmp_dir.path().join("dynamic_hook.txt");
        let target_file = tmp_dir.path().join("dynamic_test.conf");

        // 1. Initially agent.json has no hooks
        let initial_json = r#"{"server":"https://easy42.local","token":"abc"}"#;
        fs::write(&config_path, initial_json).unwrap();

        let config = AgentConfig::load_from_file(&config_path).unwrap();
        let executor = CommandExecutor::new(config);

        // 2. User modifies agent.json on disk to add hooks
        let updated_json = format!(
            r#"{{"server":"https://easy42.local","token":"abc","pre_sync":"echo reloaded > {}"}}"#,
            flag_file.to_str().unwrap()
        );
        fs::write(&config_path, updated_json).unwrap();

        // 3. Next sync action automatically picks up the updated hooks
        let req = proto::SyncActionCmd {
            action_type: "sync_roa".to_string(),
            interface_name: String::new(),
            target_file: target_file.to_str().unwrap().to_string(),
            file_content: b"test content".to_vec(),
            file_mode: 0o644,
            sha256_hash: String::new(),
            hosts: Vec::new(),
            description: "Dynamic reload test".to_string(),
            diff_status: "update".to_string(),
            ssh_keys: Vec::new(),
        };

        let (success, code, _, _) = executor.execute_sync_action(req).await;
        assert!(success);
        assert_eq!(code, 0);

        // Verify the dynamically added pre_sync hook ran!
        assert!(flag_file.exists(), "Dynamically reloaded pre_sync hook must run");
        assert_eq!(fs::read_to_string(&flag_file).unwrap().trim(), "reloaded");
    }

    #[tokio::test]
    async fn test_run_tcp_ping_with_mss() {
        use std::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();

        // Spawn a background thread to accept incoming connections
        let handle = std::thread::spawn(move || {
            for _ in 0..2 {
                if let Ok((mut stream, _)) = listener.accept() {
                    let _ = stream.write_all(b"OK");
                }
            }
        });

        let target = format!("127.0.0.1:{}", port);
        let (success, code, stdout, stderr) = run_tcp_ping(&target, 2, 2).await;

        let _ = handle.join();

        assert!(success);
        assert_eq!(code, 0);
        assert!(stderr.is_empty());
        assert!(stdout.contains(r#""packets_sent":2"#));
        assert!(stdout.contains(r#""packets_received":2"#));

        #[cfg(target_os = "linux")]
        {
            assert!(stdout.contains(r#""local_mss":"#), "stdout should contain local_mss: {}", stdout);
            assert!(stdout.contains(r#""remote_mss":"#), "stdout should contain remote_mss: {}", stdout);
        }
    }

    #[test]
    fn test_is_valid_http_url() {
        assert!(is_valid_http_url("http://example.com"));
        assert!(is_valid_http_url("https://example.com/path?q=1#frag"));
        assert!(is_valid_http_url("HTTPS://example.com:8443/"));
        assert!(is_valid_http_url("http://[2001:db8::1]:80/"));
        assert!(is_valid_http_url("http://1.1.1.1/"));

        assert!(!is_valid_http_url("ftp://example.com"));
        assert!(!is_valid_http_url("example.com"));
        assert!(!is_valid_http_url("http://"));
        assert!(!is_valid_http_url("http://user:pass@example.com"));
        assert!(!is_valid_http_url("http://example.com:abc/"));
        assert!(!is_valid_http_url("http://exa mple.com/"));
        assert!(!is_valid_http_url(""));
    }

    #[tokio::test]
    async fn test_run_http_probe_local() {
        use std::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();

        let handle = std::thread::spawn(move || {
            use std::io::{BufRead, BufReader, Write};
            for _ in 0..2 {
                if let Ok((stream, _)) = listener.accept() {
                    let mut reader = BufReader::new(stream.try_clone().unwrap());
                    let mut line = String::new();
                    // Read the request line and headers up to the blank line
                    while reader.read_line(&mut line).unwrap_or(0) > 0 {
                        if line == "\r\n" {
                            break;
                        }
                        line.clear();
                    }
                    let mut stream = stream;
                    // Send headers only, then keep the connection open so the
                    // probe must not wait for a body.
                    let _ = stream.write_all(b"HTTP/1.1 404 Not Found\r\nContent-Length: 10\r\n\r\n");
                    let _ = stream.flush();
                    std::thread::sleep(Duration::from_millis(300));
                }
            }
        });

        let url = format!("http://127.0.0.1:{}/missing", port);
        let (success, code, stdout, stderr) = run_http_probe(&url, 2, 2).await;
        let _ = handle.join();

        assert!(success, "stderr: {}", stderr);
        assert_eq!(code, 0);
        assert!(stdout.contains(r#""packets_sent":2"#), "stdout: {}", stdout);
        assert!(stdout.contains(r#""packets_received":2"#), "stdout: {}", stdout);
        assert!(stdout.contains(r#""status_code":404"#), "stdout: {}", stdout);
        assert!(stdout.contains(r#""status_codes":[404]"#), "stdout: {}", stdout);
    }

    #[tokio::test]
    async fn test_run_http_probe_invalid_url() {
        let (success, code, _, stderr) = run_http_probe("ftp://example.com", 1, 1).await;
        assert!(!success);
        assert_eq!(code, -1);
        assert!(stderr.contains("invalid http(s) URL"));
    }

    #[tokio::test]
    async fn test_delete_config_file_direct() {
        let tmp_dir = tempfile::tempdir().unwrap();
        let target_file = tmp_dir.path().join("test_delete.conf");
        fs::write(&target_file, "content to delete").unwrap();
        assert!(target_file.exists());

        let executor = CommandExecutor::default();

        // 1. Delete existing allowed file
        let (success, code, _, stderr) = executor
            .delete_config_file(proto::DeleteConfigFile {
                path: target_file.to_str().unwrap().to_string(),
            })
            .await;
        assert!(success, "delete should succeed: {}", stderr);
        assert_eq!(code, 0);
        assert!(!target_file.exists(), "target file should be deleted");

        // 2. Delete non-existent file is idempotent (success)
        let (success, code, _, _) = executor
            .delete_config_file(proto::DeleteConfigFile {
                path: target_file.to_str().unwrap().to_string(),
            })
            .await;
        assert!(success, "deleting non-existent file should succeed idempotently");
        assert_eq!(code, 0);

        // 3. Security check: deleting disallowed path is blocked
        let (success, code, _, stderr) = executor
            .delete_config_file(proto::DeleteConfigFile {
                path: "/etc/shadow".to_string(),
            })
            .await;
        assert!(!success, "disallowed path deletion must be blocked");
        assert_eq!(code, -1);
        assert!(stderr.contains("not allowed by agent security policy"));
    }

    #[tokio::test]
    async fn test_sync_action_delete_config_removes_file_and_ignores_placeholder() {
        let tmp_dir = tempfile::tempdir().unwrap();
        let target_file = tmp_dir.path().join("wg42_del.conf");
        fs::write(&target_file, "[Interface]\nPrivateKey = foo\n").unwrap();
        assert!(target_file.exists());

        let executor = CommandExecutor::default();
        let req = proto::SyncActionCmd {
            action_type: "delete_config".to_string(),
            interface_name: "wg42_del".to_string(),
            target_file: target_file.to_str().unwrap().to_string(),
            file_content: b"# Deleted interface wg42_del is no longer in graph.\n# Action: wg-quick down wg42_del && rm -f ...\n".to_vec(),
            file_mode: 0o600,
            sha256_hash: String::new(),
            hosts: Vec::new(),
            description: "Remove deleted interface wg42_del".to_string(),
            diff_status: "delete".to_string(),
            ssh_keys: Vec::new(),
        };

        let (success, code, stdout, stderr) = executor.execute_sync_action(req).await;
        assert!(success, "sync delete should succeed: {}", stderr);
        assert_eq!(code, 0);
        assert!(stdout.contains("deleted interface wg42_del and removed config file"));

        // Crucial assertion: the file must be deleted from disk, NOT overwritten with the placeholder!
        assert!(!target_file.exists(), "target config file must be removed from disk");
    }

    #[tokio::test]
    async fn test_sync_action_delete_hooks() {
        let tmp_dir = tempfile::tempdir().unwrap();
        let target_file = tmp_dir.path().join("wg42_hook_del.conf");
        fs::write(&target_file, "[Interface]\nPrivateKey = foo\n").unwrap();

        let pre_flag = tmp_dir.path().join("pre_del.txt");
        let post_flag = tmp_dir.path().join("post_del.txt");

        let mut config = AgentConfig::default();
        config.node_name = Some("del-node".to_string());
        config.pre_sync = Some(format!(
            "echo \"$EASY42_SYNC_NODE:$EASY42_SYNC_ACTION:$EASY42_SYNC_DIFF_STATUS\" > {}",
            pre_flag.to_str().unwrap()
        ));
        config.post_sync = Some(format!(
            "echo \"$EASY42_SYNC_NODE:$EASY42_SYNC_SUCCESS:$EASY42_SYNC_STATUS\" > {}",
            post_flag.to_str().unwrap()
        ));

        let executor = CommandExecutor::new(config);
        let req = proto::SyncActionCmd {
            action_type: "delete_config".to_string(),
            interface_name: "wg42_hook_del".to_string(),
            target_file: target_file.to_str().unwrap().to_string(),
            file_content: b"# placeholder".to_vec(),
            file_mode: 0o600,
            sha256_hash: String::new(),
            hosts: Vec::new(),
            description: "Remove wg42_hook_del".to_string(),
            diff_status: "delete".to_string(),
            ssh_keys: Vec::new(),
        };

        let (success, code, _, stderr) = executor.execute_sync_action(req).await;
        assert!(success, "sync delete with hooks should succeed: {}", stderr);
        assert_eq!(code, 0);

        assert!(!target_file.exists(), "target file must be deleted");

        let pre_val = fs::read_to_string(&pre_flag).unwrap();
        assert_eq!(pre_val.trim(), "del-node:delete_config:delete");

        let post_val = fs::read_to_string(&post_flag).unwrap();
        assert_eq!(post_val.trim(), "del-node:true:success");
    }

    #[tokio::test]
    async fn test_app_action_disabled() {
        let mut config = AgentConfig::default();
        config.disable_apps = true;
        let executor = CommandExecutor::new(config);

        let req = proto::CommandRequest {
            request_id: "req-1".to_string(),
            command: Some(proto::command_request::Command::AppAction(proto::AppActionCmd {
                app_name: "test-app".to_string(),
                app_type: 0,
                action: "start".to_string(),
                log_lines: 0,
            })),
        };

        let resp = executor.execute(req).await;
        assert!(!resp.success);
        assert_eq!(resp.exit_code, 1);
        assert!(resp.stderr.contains("App management is disabled on this node"));
    }

    #[test]
    fn test_ensure_dynamic_bird_config() {
        let dir = std::env::temp_dir().join(format!("easy42_dyn_test_{}", std::process::id()));
        let _ = fs::create_dir_all(&dir);
        let dynamic_file = dir.join("bird_easy42_dynamic.conf");

        // Case 1: File doesn't exist -> created with both functions
        let res1 = ensure_dynamic_bird_config(&dynamic_file).expect("ensure failed");
        assert!(res1, "should indicate change when creating file");
        assert!(dynamic_file.exists());
        let c1 = fs::read_to_string(&dynamic_file).unwrap();
        assert!(c1.contains(FUNC_DYNAMIC_IMPORT_FILTER));
        assert!(c1.contains(FUNC_DYNAMIC_EXPORT_FILTER));

        // Case 2: File exists and has both functions -> no change
        let res2 = ensure_dynamic_bird_config(&dynamic_file).expect("ensure failed");
        assert!(!res2, "should not change file when both functions present");
        let c2 = fs::read_to_string(&dynamic_file).unwrap();
        assert_eq!(c1, c2);

        // Case 3: File missing export filter -> appends export filter
        let partial_content = format!("function {}() {{\n    bgp_local_pref = 300;\n}}\n", FUNC_DYNAMIC_IMPORT_FILTER);
        fs::write(&dynamic_file, &partial_content).unwrap();
        let res3 = ensure_dynamic_bird_config(&dynamic_file).expect("ensure failed");
        assert!(res3, "should update file when missing export filter");
        let c3 = fs::read_to_string(&dynamic_file).unwrap();
        assert!(c3.contains("bgp_local_pref = 300;"));
        assert!(c3.contains(FUNC_DYNAMIC_EXPORT_FILTER));

        let _ = fs::remove_dir_all(&dir);
    }

    /// A `delete` sync action for a managed SSH key file must not try to remove
    /// the file (that path is rejected by the security policy and would wipe
    /// manual entries): it removes only the Easy42 block.
    #[tokio::test]
    async fn test_sync_action_delete_ssh_key_file_removes_block_only() {
        let ssh_dir = std::env::temp_dir().join(format!(
            "easy42_exec_ssh_{}_{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        fs::create_dir_all(&ssh_dir).unwrap();
        // SAFETY: tests in this module do not run concurrently against this
        // variable (no other test reads or writes EASY42_SSH_DIR).
        std::env::set_var("EASY42_SSH_DIR", &ssh_dir);

        let auth_path = ssh_dir.join("authorized_keys");
        fs::write(
            &auth_path,
            "manual-key comment\n\n### EASY42_START\nssh-ed25519 AAAA easy42 node1\n### EASY42_END\n",
        )
        .unwrap();

        let executor = CommandExecutor::default();
        let req = proto::SyncActionCmd {
            action_type: "sync_ssh_keys".to_string(),
            interface_name: "ssh_authorized_keys".to_string(),
            target_file: "/root/.ssh/authorized_keys".to_string(),
            file_content: b"### EASY42_START\n### EASY42_END\n".to_vec(),
            file_mode: 0o600,
            sha256_hash: String::new(),
            hosts: Vec::new(),
            description: "Remove Easy42 SSH keys from /root/.ssh/authorized_keys".to_string(),
            diff_status: "delete".to_string(),
            ssh_keys: Vec::new(),
        };

        let (success, code, _stdout, stderr) = executor.execute_sync_action(req).await;
        assert!(success, "delete must not fail on the path policy: {}", stderr);
        assert_eq!(code, 0);
        assert!(auth_path.exists(), "authorized_keys must not be removed");

        let content = fs::read_to_string(&auth_path).unwrap();
        assert!(!content.contains(crate::ssh_keys::START_MARKER));
        assert!(content.contains("manual-key comment"));

        std::env::remove_var("EASY42_SSH_DIR");
        let _ = fs::remove_dir_all(&ssh_dir);
    }

    #[test]
    fn test_is_ip_link_up_detects_broken_down_interface() {
        let healthy_unknown = "5: wg42-bingxinnld: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 qdisc noqueue state UNKNOWN group default qlen 1000\n    link/none";
        assert!(is_ip_link_up(healthy_unknown));

        let healthy_up = "5: wg42node1: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 qdisc noqueue state UP group default qlen 1000";
        assert!(is_ip_link_up(healthy_up));

        let broken_down = "1168: wg42ggyix: <POINTOPOINT,NOARP> mtu 1420 qdisc noop state DOWN group default qlen 1000\n    link/none";
        assert!(!is_ip_link_up(broken_down));

        let admin_up_state_down = "1168: wg42ggyix: <POINTOPOINT,NOARP,UP> mtu 1420 qdisc noop state DOWN group default qlen 1000";
        assert!(!is_ip_link_up(admin_up_state_down));
    }

    #[test]
    fn test_parse_ip_link_mtu_and_extract_wg_conf_mtu() {
        let link_out = "16: wg42gce: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1380 qdisc noqueue state UNKNOWN group default qlen 1000\n    link/none";
        assert_eq!(parse_ip_link_mtu(link_out), Some(1380));
        assert_eq!(parse_ip_link_mtu("link without mtu"), None);

        let conf = "[Interface]\nAddress = fe80::1/64\nMTU = 1360\nPrivateKey = AAA=\n\n[Peer]\nPublicKey = BBB=\n";
        assert_eq!(extract_wg_conf_mtu(conf), Some(1360));

        let conf_no_mtu = "[Interface]\nAddress = fe80::1/64\n";
        assert_eq!(extract_wg_conf_mtu(conf_no_mtu), None);
    }
}



