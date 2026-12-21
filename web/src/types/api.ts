export interface PortSpec {
  port?: number;
  external_port?: number;
  range?: string;
}

export interface Entrypoint {
  ip?: string;
  ports?: PortSpec[];
  tags?: string[];
  mtu?: number;
}

export interface KernelRouteRule {
  table: number;
  prefixes: string[];
}

export interface ConfigHook {
  type: string;
  target?: string;
  content: string;
}

export interface NetworkSettings {
  name?: string;
  public_asn?: number;
  confed_members?: string;
  prefixes?: string[];
  local_dn42_networks?: string[];
  disallowed_dn42_networks?: string[];
  disallowed_dn42_cidrs?: string[];
  flapalerted_address?: string;
  flapalerted_port?: number;
  flapalerted_asn?: number;
  flapalerted_url?: string;
  extra_hosts?: string;
  bird_import_filter?: string;
  bird_export_filter?: string;
  bird_pre_snippet?: string;
  bird_post_snippet?: string;
  data?: Record<string, unknown>;
}

export interface FlapAlertedMetrics {
  ActiveFlapCount: number;
  ActiveFlapTotalPathChangeCount: number;
  TotalPathChangeCount: number;
  AverageRouteChanges90: string | number;
  Sessions: number;
}

export type DNSCustomRecordType = "A" | "AAAA" | "CNAME" | "TXT" | "SRV";

export interface DNSCustomRecordRule {
  target_nodes: Record<string, string>;
  name: string;
  type: DNSCustomRecordType;
  value: string;
  ttl?: string;
  proxied?: boolean;
}

export type DNSSSHFPAlgorithm = 3 | 4 | 6;

export interface DNSSSHFPRule {
  target_nodes: Record<string, string>;
  algorithms: DNSSSHFPAlgorithm[];
}

export interface CloudflareDNSConfig {
  zone_id?: string;
  api_token?: string;
  base_domain?: string;
  publish_ipv6_own_name?: boolean;
  custom_records?: DNSCustomRecordRule[];
  sshfp_rules?: DNSSSHFPRule[];
}

export interface DNSSyncResult {
  created: number;
  updated: number;
  deleted: number;
  ignored: number;
  errors?: string[];
  message?: string;
}

export interface SNATConfig {
  enabled: boolean;
  condition?: string;
  target?: string;
}

export interface NetworkPolicy {
  id: string;
  name: string;
  description?: string;
  is_internal?: boolean;
  cost?: number;
  local_networks?: string[];
  allowed_dst_cidrs?: string[];
  allowed_src_cidrs?: string[];
  disallowed_dst_cidrs?: string[];
  disallowed_src_cidrs?: string[];
  reject_internet?: boolean;
  filter_forward?: boolean;
  filter_input?: boolean;
  input_allow_icmp?: boolean;
  input_allow_icmp6?: boolean;
  input_tcp_ports?: string[];
  input_udp_ports?: string[];
  snat?: SNATConfig;
  forward_snat?: boolean;
  forward_snat_target?: string;
  dscp_ingress?: string;
  dscp_egress?: string;
  block_ingress_new?: string;
  ingress_new_whitelist?: string[];
  roa4?: string;
  roa6?: string;
  roa_strict?: boolean;
  fwmark?: string;
  preference?: number;
  mark?: string;
  routing_policy?: string;
  add_paths?: "off" | "on" | "rx" | "tx" | string;
  bird_import_filter?: string;
  bird_export_filter?: string;
  bird_export_fillter?: string;
  bird_pre_snippet?: string;
  bird_post_snippet?: string;
  updated_at?: string;
}

export interface ConfigTemplate {
  id: string;
  name: string;
  type: "wg" | "bird" | "nft" | string;
  description?: string;
  content: string;
  is_builtin?: boolean;
  modified_at?: string;
}

export interface CustomAPI {
  id: string;
  name?: string;
  description?: string;
  content_type: string;
  token?: string;
  extra_headers?: Record<string, string>;
  template: string;
  disabled?: boolean;
  created_at?: string;
  modified_at?: string;
}

export interface CustomAPITestRequest {
  api: CustomAPI;
  request?: {
    method?: string;
    path?: string;
    query?: Record<string, string>;
    headers?: Record<string, string>;
    body?: string;
  };
}

export interface CustomAPITestResponse {
  output: string;
  content_type: string;
  headers?: Record<string, string>;
}

export interface Node {
  name: string;
  host?: string;
  is_external?: boolean;
  is_client?: boolean;
  client_parent?: string;
  client_allowed_ips?: string[];
  client_advertise_main_ip?: boolean;
  caption?: string;
  description?: string;
  note?: string;
  ip?: string;
  ip6?: string;
  external_ip?: string;
  external_ip6?: string;
  interface?: string;
  asn: number;
  entrypoints?: Entrypoint[];
  tags?: string[];
  table?: number;
  external_table?: number;
  internet_table?: number;
  metric?: number;
  static_routes?: string[];
  routes?: KernelRouteRule[];
  config_hooks?: ConfigHook[];
  wg_template?: string;
  bird_template?: string;
  nft_template?: string;
  x?: number;
  y?: number;
  modified_at?: string;
  mode?: "ssh" | "agent" | string;
  agent_token?: string;
  agent_version?: string;
  agent_last_seen?: string;
  enable_fa?: boolean;
  update_hosts?: boolean;
  extra_hosts?: string;
  custom_network_script?: string;
  route_reflector?: boolean;
  enable_dynamic_bird_config?: boolean;
}

export interface ObfuscatorParameters {
  local_port?: number;
  server_port?: number;
  wireguard_port?: number;
  tun_name?: string;
  tun_local?: string;
  tun_peer?: string;
  extra_args?: string[];
}

export interface LinkEnd {
  name: string;
  type?: "wireguard" | "manual" | "virtual" | string;
  interface: string;
  address: string;
  address4?: string;
  /** System-managed: derived from the peer end's address; not manually editable */
  neighbor_address?: string;
  listen_port: number;
  tag?: string;
  endpoint?: string;
  private_key?: string;
  public_key: string;
  psk?: string;
  persistent_keepalive: number;
  mtu?: number;
  use_ip?: boolean;
  resolved_endpoint?: string;
  policy?: string;
  routing_policy?: string;
  add_paths?: "off" | "on" | "rx" | "tx" | string;
  cost?: number;
  fwmark?: string;
  preference?: number;
  mark?: string;
  note?: string;
  obfuscator?: "none" | "phantun_client" | "phantun_server" | string;
  obfuscator_parameters?: ObfuscatorParameters;
}

export interface Link {
  type?: "wireguard" | "manual" | "virtual" | string;
  from: LinkEnd;
  to: LinkEnd;
  tags?: string[];
  assign_ipv4?: boolean;
  psk?: string;
  disable_bfd?: boolean;
  disabled?: boolean;
  note?: string;
  modified_at?: string;
}

export interface RevealLinkPskRequest {
  from: string;
  to: string;
  interface?: string;
  password: string;
}

export interface RevealLinkPskResponse {
  from: string;
  to: string;
  interface?: string;
  psk: string;
}

export interface ResetLinkPskRequest {
  from: string;
  to: string;
  interface?: string;
  psk?: string;
}

export interface ResetLinkPskResponse {
  from: string;
  to: string;
  interface?: string;
  psk: string;
  message: string;
}

export interface RevealLinkPrivateKeyRequest {
  from: string;
  to: string;
  node?: string;
  interface?: string;
  password: string;
}

export interface RevealLinkPrivateKeyResponse {
  from: string;
  to: string;
  node: string;
  interface?: string;
  private_key: string;
  public_key: string;
}

export interface ResetLinkPrivateKeyRequest {
  from: string;
  to: string;
  node?: string;
  interface?: string;
  private_key?: string;
}

export interface ResetLinkPrivateKeyResponse {
  from: string;
  to: string;
  node: string;
  interface?: string;
  private_key: string;
  public_key: string;
  message: string;
}

export interface InterfaceInfo {
  name: string;
  addresses: string[];
  up: boolean;
  type?: string;
  mtu?: number;
  flags?: number;
  rx_bytes?: number;
  tx_bytes?: number;
}

export const IFACE_FLAG_PRIMARY = 1 << 0;
export const IFACE_FLAG_PHYSICAL = 1 << 1;

export interface WgPeerStatus {
  public_key: string;
  endpoint: string;
  allowed_ips: string[];
  latest_handshake: string;
  transfer_rx_bytes: number;
  transfer_tx_bytes: number;
  persistent_keepalive: number;
}

export interface WgInterfaceStatus {
  name: string;
  public_key: string;
  listen_port: number;
  peers: WgPeerStatus[];
}

export interface DiskMetrics {
  path: string;
  total_bytes: number;
  used_bytes: number;
  free_bytes: number;
}

export interface SystemMetrics {
  cpu_percent: number;
  cpu_cores?: number;
  memory_used_bytes: number;
  memory_total_bytes: number;
  uptime_seconds?: number;
  load_avg?: number[];
  disks?: DiskMetrics[];
}

export interface NodeStatus {
  name: string;
  host: string;
  connected: boolean;
  last_seen: string;
  hostname: string;
  interfaces?: InterfaceInfo[];
  wg_interfaces?: WgInterfaceStatus[];
  error?: string;
  mode?: "ssh" | "agent" | string;
  agent_version?: string;
  remote_ip?: string;
  primary_interface?: string;
  metrics?: SystemMetrics;
  disks?: DiskMetrics[];
}

export interface ProbeResult {
  hostname: string;
  suggested_name: string;
  suggested_ip: string;
  suggested_ip6?: string;
  suggested_interface: string;
  suggested_asn: number;
  interfaces: InterfaceInfo[];
  detected_entrypoints: Entrypoint[];
}

export interface AuthStatus {
  authenticated: boolean;
  unlocked: boolean;
  has_config: boolean;
  version?: string;
  network_name?: string;
}

export interface VersionInfo {
  version: string;
  commit?: string;
  date?: string;
  built_by?: string;
  go_version: string;
  platform: string;
  agent_version: string;
  github_url: string;
  listen_address?: string;
  data_dir?: string;
  config_file?: string;
}

export interface SyncAction {
  node_name: string;
  host: string;
  type: string;
  interface: string;
  target_file: string;
  file_content?: string;
  diff?: string;
  command?: string;
  description: string;
  needs_apply?: boolean;
  status?: "pending" | "synced";
  diff_status?: "create" | "update" | "delete" | "synced";
}

export interface SyncResult {
  node_name: string;
  action: string;
  success: boolean;
  error?: string;
  output?: string;
  duration_ms: number;
}

export interface SyncStatus {
  last_sync: string;
  results: SyncResult[];
}

export interface StateInterface {
  name: string;
  target_file: string;
  config_hash: string;
  peer_node?: string;
  peer_pub_key?: string;
  listen_port?: number;
  address?: string;
  status: string;
  latest_handshake?: string;
  working_state?: "working" | "not_working" | "unknown";
  transfer_rx_bytes?: number;
  transfer_tx_bytes?: number;
  applied_at?: string;
}

export interface StateNode {
  name: string;
  host: string;
  last_seen?: string;
  bird_config_hash?: string;
  bird_applied_at?: string;
  nftables_config_hash?: string;
  nftables_applied_at?: string;
  interfaces: Record<string, StateInterface>;
}

export interface NetworkState {
  version: number;
  updated_at: string;
  nodes: Record<string, StateNode>;
}

export interface UpdateStateResponse {
  success: boolean;
  state: NetworkState;
  warnings?: string[];
  failed_nodes?: Record<string, string>;
}

export interface TaskMeta {
  id: string;
  title: string;
  description: string;
  category: string;
  weight: number;
  custom?: boolean;
  /** Optional node scope conditions. Supported keys: name, tag, env:<NAME>. */
  selector?: Record<string, string>;
}

export interface OnlineTask {
  id: string;
  title: string;
  description: string;
  category: string;
  weight: number;
  files?: string[];
  author?: string;
  version?: string;
}

export interface OnlineManifest {
  tasks: OnlineTask[];
}

export interface OnlineSourcesResponse {
  default_source: string;
  sources: string[];
}

export type TaskCheckStatus = "ready" | "done" | "incompatible" | "error";

export interface TaskStatusResult {
  task_id: string;
  node_name: string;
  status: TaskCheckStatus;
  message: string;
  exit_code: number;
  duration_ms: number;
}

export interface TaskRunResult {
  task_id: string;
  node_name: string;
  success: boolean;
  output: string;
  exit_code: number;
  duration_ms: number;
}

export interface TaskSourceFile {
  name: string;
  path: string;
  content: string;
  shared?: boolean;
}

// Looking Glass Types
export type ParameterType = "string" | "ip_or_cidr" | "number" | "select" | "boolean" | "host_port" | "url";

export interface TaskParam {
  key: string;
  label: string;
  type: ParameterType;
  description?: string;
  default_value?: string;
  required: boolean;
  options?: string[];
  regex?: string;
}

export interface LookingGlassTask {
  id: string;
  name: string;
  description?: string;
  category: string;
  command_tmpl: string;
  parser: string;
  params: TaskParam[];
  is_builtin?: boolean;
  timeout_sec?: number;
  updated_at?: string;
}

export interface TasksResponse {
  builtin: LookingGlassTask[];
  custom: LookingGlassTask[];
}

export interface LGRunRequest {
  nodes: string[];
  task_id?: string;
  ad_hoc?: boolean;
  custom_command?: string;
  custom_parser?: string;
  params?: Record<string, string>;
  timeout_sec?: number;
}

export interface BirdProtocolEntry {
  name: string;
  proto: string;
  table: string;
  state: string;
  since: string;
  info: string;
  connected: boolean;
}

export interface BirdRouteEntry {
  network: string;
  best: boolean;
  from_proto: string;
  since: string;
  metric?: string;
  via?: string;
  interface?: string;
  next_hop?: string;
  as_path?: string[];
  communities?: string[];
  local_pref?: string;
  origin?: string;
}

export interface BirdRouteResult {
  target?: string;
  routes: BirdRouteEntry[];
}

export interface PingPacket {
  seq: number;
  ttl: number;
  time_ms: number;
  host?: string;
}

export interface PingResult {
  host: string;
  ip?: string;
  packets_sent: number;
  packets_received: number;
  packet_loss_pct: number;
  min_rtt_ms: number;
  avg_rtt_ms: number;
  max_rtt_ms: number;
  mdev_rtt_ms: number;
  packets?: PingPacket[];
}

export interface TcpPingResult {
  target: string;
  resolved_addr: string;
  packets_sent: number;
  packets_received: number;
  packet_loss_pct: number;
  min_rtt_ms: number;
  avg_rtt_ms: number;
  max_rtt_ms: number;
  mdev_rtt_ms: number;
  rtts: number[];
  local_mss?: number;
  remote_mss?: number;
  tcp_timestamps?: boolean;
}

export interface HttpProbe {
  status_code: number;
  status: string;
  ttfb_ms: number;
  remote_addr?: string;
  error?: string;
}

export interface HttpResult {
  target: string;
  resolved_addr?: string;
  packets_sent: number;
  packets_received: number;
  packet_loss_pct: number;
  min_ttfb_ms: number;
  avg_ttfb_ms: number;
  max_ttfb_ms: number;
  mdev_ttfb_ms: number;
  status_codes: number[];
  probes: HttpProbe[];
}

export interface PingTableItem {
  from_node: string;
  to_node: string;
  target_ip?: string;
  interface?: string;
  latency_ms?: number | null;
  packet_loss_pct: number;
  status: "pending" | "running" | "success" | "failed" | "unreachable" | "no_agent" | "no_link" | "self";
  error?: string;
}

export interface PingTableTask {
  id: string;
  created_at: number;
  finished_at: number;
  latency_type: "e2e" | "link";
  status: "running" | "completed" | "cancelled" | "failed";
  total_pairs: number;
  completed_pairs: number;
  nodes: string[];
  results: Record<string, Record<string, PingTableItem>>;
  error?: string;
}

export interface PingTableTaskSummary {
  id: string;
  created_at: number;
  finished_at: number;
  latency_type: "e2e" | "link";
  status: "running" | "completed" | "cancelled" | "failed";
  total_pairs: number;
  completed_pairs: number;
  node_count: number;
  error?: string;
}

export interface TracerouteHop {
  hop: number;
  host: string;
  ip?: string;
  asn?: string;
  times_ms: number[];
  loss_pct?: number;
  timed_out: boolean;
}

export interface TracerouteResult {
  target: string;
  hops: TracerouteHop[];
}

export interface MTRHop {
  hop: number;
  host: string;
  ip?: string;
  loss_pct: number;
  sent: number;
  last_ms: number;
  avg_ms: number;
  best_ms: number;
  worst_ms: number;
  stdev_ms: number;
}

export interface MTRResult {
  target: string;
  hops: MTRHop[];
}

export interface LGNodeResult {
  node_name: string;
  task_id?: string;
  command: string;
  raw_output: string;
  exit_code: number;
  duration_ms: number;
  error?: string;
  parser: string;
  parsed?: any;
}

export interface LGRunResponse {
  task_id?: string;
  command: string;
  results: Record<string, LGNodeResult>;
}

export interface GraphBlock {
  id: string;
  name: string;
  color: string;
  x: number;
  y: number;
  width: number;
  height: number;
  nodes?: string[];
}

export interface NodeMetricPoint {
  timestamp: number;
  cpu_percent: number;
  memory_used_bytes: number;
  memory_total_bytes: number;
  uptime_seconds: number;
  load_1m: number;
  load_5m: number;
  load_15m: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  net_rx_rate: number;
  net_tx_rate: number;
  traffic_rx_bytes?: number;
  traffic_tx_bytes?: number;
}

export interface NodeMetricsResponse {
  node: string;
  range: string;
  interface?: string;
  interfaces?: string[];
  points: NodeMetricPoint[];
}

export interface InterfaceTrafficPoint {
  timestamp: number;
  raw_rx_bytes: number;
  raw_tx_bytes: number;
  accum_rx_bytes: number;
  accum_tx_bytes: number;
  traffic_rx_bytes: number;
  traffic_tx_bytes: number;
  rx_rate: number;
  tx_rate: number;
  reset_detected: boolean;
}

export interface NodeInterfaceTrafficSummary {
  node_name: string;
  interface_name: string;
  start_time: number;
  end_time: number;
  total_rx_bytes: number;
  total_tx_bytes: number;
  points: InterfaceTrafficPoint[];
}

export interface FleetMetricsSummary {
  total_nodes: number;
  online_nodes: number;
  offline_nodes: number;
  no_agent_nodes?: number;
  total_rx_rate: number;
  total_tx_rate: number;
  average_cpu: number;
  average_mem_perc: number;
  total_cpu_cores?: number;
  total_memory_bytes?: number;
  agent_version?: string;
}

export interface NodeLiveStatus {
  name: string;
  hostname: string;
  os_info: string;
  agent_version: string;
  uptime_seconds: number;
  cpu_cores?: number;
  connected: boolean;
  agent_installed?: boolean;
  last_seen: string;
  remote_ip?: string;
  primary_interface?: string;
  metrics?: NodeMetricPoint;
}

export interface FleetLiveResponse {
  summary: FleetMetricsSummary;
  nodes: NodeLiveStatus[];
}

export interface CronTask {
  id: string;
  name: string;
  description?: string;
  task_type: "ping" | "tcp_ping" | "http";
  cron_expr: string;
  /** Optional node scope conditions. Supported keys: name, tag, env:<NAME>. Empty matches all nodes. */
  selector?: Record<string, string>;
  params: Record<string, string>;
  timeout_sec?: number;
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
}

export interface CronTaskResultRecord {
  id: number;
  task_id: string;
  task_name: string;
  task_type: string;
  node_name: string;
  executed_at: number;
  duration_ms: number;
  exit_code: number;
  error?: string;
  target: string;
  packets_sent: number;
  packets_received: number;
  packet_loss_pct: number;
  min_rtt_ms: number;
  avg_rtt_ms: number;
  max_rtt_ms: number;
  mdev_rtt_ms: number;
  raw_output: string;
  parsed_json?: string;
  runs_count?: number;
}

export interface CronTaskStatsSummary {
  task_id: string;
  task_name: string;
  task_type: string;
  target: string;
  total_runs: number;
  latest_run_time: number;
  latest_avg_rtt_ms: number;
  latest_loss_pct: number;
  overall_avg_rtt_ms: number;
  overall_loss_pct: number;
  last_status: "ok" | "degraded" | "failed" | "unknown";
}

export interface NodeCronTasksResultsResponse {
  results: CronTaskResultRecord[];
  summary: CronTaskStatsSummary[];
  tasks: CronTask[];
}

export interface ServerTask {
  id: string;
  name: string;
  description: string;
  cron_expr: string;
  enabled: boolean;
  next_run?: string;
  last_run?: string;
  last_status: "never_run" | "running" | "success" | "error";
  last_duration_ms: number;
  last_message: string;
}

export interface DatabaseInfo {
  retention_days: number;
  raw_retention_days?: number;
  file_path: string;
  total_size_bytes: number;
  total_size_human: string;
  page_size?: number;
  page_count?: number;
  freelist_count?: number;
  wal_size_bytes?: number;
  metrics_count?: number;
  metrics_5m_count?: number;
  interface_metrics_count?: number;
  interface_metrics_5m_count?: number;
  cron_results_count?: number;
  cron_results_5m_count?: number;
}

export interface IntegrationsSettings {
  prometheus_enabled: boolean;
  prometheus_auth_token: string;
  endpoint: string;
  telegram_enabled?: boolean;
  telegram_bot_token?: string;
  telegram_admin_id?: number | string;
  telegram_secret_token?: string;
  server_url?: string;
  telegram_bot_username?: string;
  telegram_webhook_status?: string;
  telegram_webhook_error?: string;
}

export interface TelegramTestResponse {
  success: boolean;
  bot_username?: string;
  message?: string;
}

export interface ConfigChange {
  id: string;
  name: string;
  description?: string;
  content: string;
  format?: string;
  created_at: string;
  modified_at: string;
}

export interface ApplyFieldDiff {
  field: string;
  old_value: any;
  new_value: any;
}

export interface ApplyNodeDiff {
  name: string;
  action: "create" | "update";
  changes: ApplyFieldDiff[];
}

export interface ApplyLinkDiff {
  from: string;
  to: string;
  action: "create" | "update";
  changes: ApplyFieldDiff[];
}

export interface ApplyAppDiff {
  name: string;
  action: "create" | "update";
  changes: ApplyFieldDiff[];
}

export interface ApplySettingsDiff {
  category: string;
  changes: ApplyFieldDiff[];
}

export interface ApplySummary {
  added_nodes: number;
  modified_nodes: number;
  added_links: number;
  modified_links: number;
  added_apps?: number;
  modified_apps?: number;
  total_changes: number;
}

export interface ApplyPreviewResult {
  valid: boolean;
  format: string;
  summary: ApplySummary;
  nodes: ApplyNodeDiff[];
  links: ApplyLinkDiff[];
  apps?: ApplyAppDiff[];
  settings: ApplySettingsDiff[];
  unified_diff: string;
  errors?: string[];
  normalized_json?: string;
}

export interface ApplyResult {
  success: boolean;
  applied_at: string;
  summary: ApplySummary;
  affected_nodes: string[];
  affected_links: string[];
  affected_apps?: string[];
  backup_file?: string;
  plan: ApplyPreviewResult;
}

export interface ValidateApplyResponse {
  valid: boolean;
  format?: string;
  error?: string;
}

export interface MCPSettingsResponse {
  enabled: boolean;
  read_only_token: string;
  full_control_token: string;
  oauth_client_id: string;
  oauth_client_secret: string;
  server_url: string;
  sse_url: string;
  endpoint: string;
  token_url: string;
  authorize_url: string;
}

export interface UpdateMCPSettingsRequest {
  enabled?: boolean;
  read_only_token?: string;
  full_control_token?: string;
  oauth_client_id?: string;
  oauth_client_secret?: string;
}

export interface ResetMCPTokenRequest {
  token_type: "read_only" | "full_control" | "oauth_secret" | "both";
}

// ----------------- Workload Apps -----------------

export interface App {
  id: string;
  name: string;
  description?: string;
  group?: string;
  tags?: string[];
  note?: string;
  url?: string;
  version?: string;
  app_type: "docker" | "systemd" | "cron" | "script";
  main_content: string;
  env_content?: string;
  files?: Record<string, string>;
  artifact?: ArtifactSpec;
  /** Optional node scope conditions. Supported keys: name, tag, env:<NAME>. */
  selector?: Record<string, string>;
  published?: boolean;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface ArtifactResolver {
  type: string;
  repo: string;
  version?: string;
  asset_pattern?: string;
}

export interface ArtifactFile {
  name: string;
  extract_path?: string;
  target_path: string;
  file_mode?: number;
  pull_policy?: "if_changed" | "always" | "if_not_present" | "never" | string;
}

export interface ArtifactSpec {
  url?: string;
  resolver?: ArtifactResolver;
  arch_mapping?: Record<string, string>;
  checksums?: Record<string, string>;
  checksum_url?: string;
  files: ArtifactFile[];
}

export interface ExtractedFileInfo {
  name: string;
  local_path: string;
  sha256: string;
  size: number;
}

export interface ArchArtifactStatus {
  arch: string;
  download_url: string;
  archive_size: number;
  archive_sha256: string;
  files_on_disk: boolean;
  extracted_files: ExtractedFileInfo[];
  last_validated: string;
}

export interface VersionArtifactStatus {
  version: string;
  resolved_version?: string;
  architectures: Record<string, ArchArtifactStatus>;
}

export interface AppArtifactStatus {
  app_id: string;
  app_name: string;
  version: string;
  has_artifact: boolean;
  meta_exists: boolean;
  files_on_disk: boolean;
  disk_size_bytes: number;
  disk_size_human: string;
  last_checked?: string;
  last_validated?: string;
  versions?: Record<string, VersionArtifactStatus>;
}

export interface ArtifactValidationResult {
  app_name: string;
  version: string;
  arch: string;
  status: "up_to_date" | "updated" | "re_downloaded" | "error" | string;
  previous_version?: string;
  resolved_version?: string;
  message: string;
  updated: boolean;
}

export interface ArtifactClearCacheResult {
  app_name: string;
  freed_bytes: number;
  freed_human: string;
  meta_preserved: boolean;
  message: string;
}

export interface AppStatusRecord {
  app_id: string;
  name: string;
  app_type: string;
  state: "running" | "stopped" | "failed" | "unknown" | string;
  status_text: string;
  last_updated: number;
  error_message?: string;
}

export interface NodeAppsResponse {
  apps: App[];
  statuses: AppStatusRecord[];
  disable_apps?: boolean;
}

export interface TranspilePreviewResponse {
  script: string;
  conf_d?: string;
  environment?: string;
  error?: string;
}

export interface AppActionResponse {
  request_id: string;
  success: boolean;
  exit_code: number;
  stdout: string;
  stderr: string;
  duration_ms: number;
  started_at?: number;
  ended_at?: number;
}

export interface AppClusterActionResult {
  node_name: string;
  success: boolean;
  exit_code: number;
  stdout?: string;
  stderr?: string;
  duration_ms?: number;
  started_at?: number;
  ended_at?: number;
  error?: string;
}

export interface AppClusterActionResponse {
  app_id: string;
  app_name: string;
  action: string;
  results: AppClusterActionResult[];
}

export interface AppVariable {
  key: string;
  value: string;
  description?: string;
  is_secret?: boolean;
  updated_at?: string;
}

export interface InterpolatePreviewResponse {
  rendered: string;
}

// --- SSH Keys (agent mode only) ---

export type SSHKeyRuleType = "known_hosts" | "authorized_keys" | "all";

export interface SSHPublicKey {
  algorithm: string;
  key: string;
  comment?: string;
  path?: string;
  /** "user" (root login identity, -> authorized_keys) or "host" (SSH server host key, -> known_hosts). */
  kind?: "user" | "host";
  /** Host names the key is valid for (known_hosts entries only). */
  hostnames?: string[];
}

export interface SSHKeyRule {
  id: string;
  type: SSHKeyRuleType;
  src_selector?: Record<string, string>;
  source_keys?: string;
  dst_selector: Record<string, string>;
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
}

export interface SSHKeyNodeState {
  name: string;
  mode?: string;
  connected: boolean;
  agent_version?: string;
  supported: boolean;
  reason?: string;
  keys: SSHPublicKey[];
  file_hashes?: Record<string, string>;
}

export interface SSHKeysSummary {
  nodes_with_keys: number;
  total_keys: number;
  rule_count: number;
  enabled_rules: number;
}

export interface SSHKeysResponse {
  nodes: SSHKeyNodeState[];
  rules: SSHKeyRule[];
  summary: SSHKeysSummary;
}

export interface SSHKeyRuleMatchedKeys {
  rule_id: string;
  type: SSHKeyRuleType;
  source_nodes: string[];
  known_hosts?: string;
  authorized_keys?: string;
}

export type EventType = "node_offline" | "node_online" | "cron_task_failure";

export interface EventItem {
  id: number;
  type: EventType;
  node_name: string;
  task_id?: string;
  title: string;
  message: string;
  metadata?: Record<string, any>;
  created_at: string;
  is_read: boolean;
}

export interface EventsResponse {
  events: EventItem[];
  total: number;
  unread_count: number;
}
