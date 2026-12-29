export type Role = 'sudo' | 'admin' | 'reseller'

export interface Admin {
  id: number
  username: string
  role: Role
  disabled: boolean
  user_limit: number
  created_at: string
  expire_at: string | null
  data_limit: number
  used_traffic: number
  max_user_data: number
  max_user_devices: number
  sub_title: string // subscription title for this admin's users; '' = the panel's
  users_count: number
}

export type UserStatus = 'active' | 'disabled' | 'limited' | 'expired' | 'on_hold'
export type ResetStrategy = 'no_reset' | 'day' | 'week' | 'month'

export interface User {
  id: number
  username: string
  sub_token: string
  status: UserStatus
  data_limit: number
  used_traffic: number
  lifetime_used: number
  expire_at: string | null
  on_hold_duration: number
  reset_strategy: ResetStrategy
  last_reset_at: string
  device_limit: number
  inbounds: string[]
  group_ids: number[]
  note: string
  admin_id: number
  admin_name?: string // who created the user
  created_at: string
  online_at: string | null
  sub_updated_at: string | null
  sub_user_agent: string
  app_only: boolean // keys only in the Cloudrix VPN app
  online_ips?: string[]
  kicked_ips?: string[]
}

export interface UserInput {
  username: string
  status: 'active' | 'disabled' | 'on_hold'
  data_limit: number
  expire_at: string | null
  on_hold_duration: number
  reset_strategy: ResetStrategy
  device_limit: number
  inbounds: string[]
  group_ids: number[]
  note: string
  admin_id?: number
}

export interface AppPlan {
  name: string
  days: number
  data_limit: number
  price: string
}

export interface AppCode {
  id: number
  code?: string // forgotten once used
  last4: string
  kind: 'new' | 'user'
  plan: string
  days: number
  data_limit: number
  note: string
  username?: string
  by_phone: boolean
  admin_name?: string
  created_at: string
  expires_at: string | null
  used_at: string | null
}

export interface AppPhone {
  model: string
  os: string
  ip: string
  created_at: string
  last_seen: string
}

export interface Group {
  id: number
  name: string
  inbound_ids: number[]
  disabled: boolean
  users: number
  created_at: string
}

export type Protocol = 'vless' | 'vmess' | 'trojan' | 'shadowsocks' | 'hysteria2' | 'tuic' | 'wireguard'
export const PROTOCOLS: Protocol[] = ['vless', 'vmess', 'trojan', 'shadowsocks', 'hysteria2', 'tuic', 'wireguard']

export interface InboundSettings {
  network?: string
  path?: string
  host?: string
  service_name?: string
  header_type?: string
  xhttp_mode?: string
  security?: string
  sni?: string
  alpn?: string[]
  fingerprint?: string
  allow_insecure?: boolean
  exit_node_id?: number
  cert_file?: string
  key_file?: string
  reality_dest?: string
  reality_server_names?: string[]
  reality_private_key?: string
  reality_public_key?: string
  reality_short_ids?: string[]
  reality_spider_x?: string
  flow?: string
  vless_decryption?: string
  vless_encryption?: string
  ss_method?: string
  ss_server_key?: string
  obfs?: string
  obfs_password?: string
  up_mbps?: number
  down_mbps?: number
  congestion_control?: string
  wg_private_key?: string
  wg_public_key?: string
  wg_network?: string
  wg_dns?: string
  mtu?: number

  // advanced editor fields (as in PasarGuard); empty = core defaults
  sniffing?: Sniffing
  accept_proxy_protocol?: boolean
  tcp_fast_open?: boolean
  tcp_congestion?: string
  tcp_keepalive_interval?: number
  udp_timeout?: string
  fallbacks?: Fallback[]
  ss_network?: string
  ws_heartbeat_period?: number
  xhttp_padding_bytes?: string
  xhttp_no_sse_header?: boolean
  xhttp_no_grpc_header?: boolean
  xhttp_sc_max_each_post_bytes?: string
  xhttp_sc_max_buffered_posts?: number
  xhttp_sc_stream_up_server_secs?: string
  xmux_max_concurrency?: string
  xmux_max_connections?: string
  xmux_c_max_reuse_times?: string
  xmux_h_max_request_times?: string
  xmux_h_max_reusable_secs?: string
  xmux_h_keep_alive_period?: string
  kcp_mtu?: number
  kcp_tti?: number
  kcp_uplink_capacity?: number
  kcp_downlink_capacity?: number
  kcp_congestion?: boolean
  kcp_read_buffer_size?: number
  kcp_write_buffer_size?: number
  kcp_header?: string
  kcp_header_domain?: string
  kcp_seed?: string
  tls_min_version?: string
  tls_max_version?: string
  tls_cipher_suites?: string
  tls_reject_unknown_sni?: boolean
  reality_show?: boolean
  reality_xver?: number
  reality_min_client_ver?: string
  reality_max_client_ver?: string
  reality_max_time_diff?: number
  reality_mldsa65_seed?: string
  reality_mldsa65_verify?: string
  masquerade?: string
  ignore_client_bandwidth?: boolean
  zero_rtt_handshake?: boolean
  heartbeat?: string
  auth_timeout?: string
}

export interface Sniffing {
  enabled: boolean
  dest_override?: string[]
  metadata_only?: boolean
  route_only?: boolean
}

export interface Fallback {
  name?: string
  alpn?: string
  path?: string
  dest: string
  xver?: number
}

export interface Inbound {
  id: number
  tag: string
  protocol: Protocol
  listen: string
  port: number
  address: string
  remark: string
  core_id: number
  node_id: number | null // only on this node of the core (installer-made Hysteria2)
  enabled: boolean
  settings: InboundSettings
  hosts?: Host[]
}

// Core is a core configuration, as in PasarGuard: a set of inbounds that
// every node running it serves.
export interface Core {
  id: number
  name: string
  created_at: string
  inbounds: number
  nodes: number
  default: boolean
}

// Host is one client link of an inbound (address, name, SNI…), as in
// Marzban and PasarGuard; the inbound keeps the server side.
export interface Host {
  id: number
  inbound_id: number
  priority: number
  enabled: boolean
  remark: string
  address: string[]
  port?: number
  status?: UserStatus[]
  host?: string[]
  path?: string
  security?: '' | 'tls' | 'none'
  sni?: string[]
  alpn?: string[]
  fingerprint?: string
  allow_insecure?: boolean
  use_sni_as_host?: boolean
  fragment?: { packets: string; length: string; interval: string }
  description?: string
  all_addresses?: boolean // a key per address instead of a random one
  no_number?: boolean // keep the name as is: no "#1", "#2" among same names
}

export type NodeStatus = 'connected' | 'connecting' | 'error' | 'disabled'

export interface Node {
  id: number
  name: string
  address: string
  bridge_port: number
  api_port: number
  usage_coefficient: number
  core_id: number
  status: NodeStatus
  message: string
  core_version: string
  last_seen: string | null
  upload_bytes: number
  download_bytes: number
  created_at: string
}

export interface Device {
  hwid: string
  platform: string
  os_version: string
  device_model: string
  user_agent: string
  ip: string // where it last fetched the subscription
  online: boolean // a node sees the user connected from that IP now
  no_hwid?: boolean // the app sends no device ID; listed by app name
  first_seen: string
  last_seen: string
}

export interface AuditEntry {
  id: number
  admin: string
  action: string
  target: string
  details: string
  ip: string
  created_at: string
}

export interface DailyTraffic {
  day: string
  bytes: number
}

export interface Stats {
  users: {
    total: number
    active: number
    disabled: number
    limited: number
    expired: number
    on_hold: number
    online: number
    traffic: number
    expiring_soon: number
  }
  days: number
  traffic: DailyTraffic[]
  system: { version: string; uptime: number; goroutines: number; mem_alloc: number; cpus: number }
  nodes?: { total: number; connected: number }
}

export interface UserDrive {
  available: boolean
  url?: string
  synced_at?: string
  error?: string
}

export interface DriveSettings {
  enabled: boolean
  api_key: string
  client_id: string
  has_client_secret: boolean
  connected: boolean
  account: string
  format: 'base64' | 'plain'
  interval_minutes: number
  connect: { pending: boolean; user_code?: string; verification_url?: string; expires_at: string; error?: string }
  files: number
  errors: number
  last_run: { at?: string; files: number; uploaded: number; failed: number; seconds: number }
}

export interface Branding {
  title: string
  announce: string
  update_hours: number
  support_url: string
  web_page_url: string
  happ_only: boolean
  strict_hwid: boolean // refuse apps without a device ID to users with a device limit
  hide_offline?: boolean // leave out keys of nodes without contact
  mirror_url?: string // proxy on another domain that forwards subscription requests with their headers
  mirror_secret?: string // the proxy sends it to pass on the user's real IP
  provider_id: string
  hide_settings: boolean
  always_hwid: boolean
  ping_type?: '' | 'proxy' | 'proxy-head' | 'tcp' | 'icmp'
  ping_mode?: '' | 'default' | 'double' | 'keepalive'
  ping_url?: string
}

export interface SubscriptionInfo {
  username: string
  status: UserStatus
  data_limit: number
  used_traffic: number
  expire_at: string | null
  reset_strategy: ResetStrategy
  url?: string
  happ_link?: string
  protected: boolean
  app_only?: boolean
  gdrive_url?: string
  title: string
  announce?: string
  support_url?: string
  links: string[]
  wireguard: string[]
}
