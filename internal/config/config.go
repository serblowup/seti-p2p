package config

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

type Contact struct {
	NodeID string `json:"node_id,omitempty"`
	Host   string `json:"host"`
	Port   uint16 `json:"port"`
}

type Config struct {
	StateDir   string `json:"state_dir"`
	ListenHost string `json:"listen_host"`
	// AdvertiseHost overrides the host advertised in SelfContact (useful in Docker networks where ListenHost is 0.0.0.0).
	AdvertiseHost    string    `json:"advertise_host,omitempty"`
	ListenPort       uint16    `json:"listen_port"`
	BootstrapPeers   []Contact `json:"bootstrap_peers"`
	NodeIDBits       int       `json:"node_id_bits"`
	KBucketSize      int       `json:"k_bucket_size"`
	Alpha            int       `json:"alpha"`
	ConnectTimeoutMs int       `json:"connect_timeout_ms"`
	ReadTimeoutMs    int       `json:"read_timeout_ms"`
	PingTimeoutMs    int       `json:"ping_timeout_ms"`
	WriteTimeoutMs   int       `json:"write_timeout_ms"`
	MaxFramePayload  int       `json:"max_frame_payload"`
	ProtocolVersion  uint8     `json:"protocol_version"`
	LogLevel         string    `json:"log_level"`
	TTLSeconds       int       `json:"ttl_seconds"`

	SecurityEnabled       bool   `json:"security_enabled"`
	SecurityAEAD          string `json:"security_aead"`
	SecuritySessionReplay int    `json:"security_session_replay_lru"`

	TunnelMinRelays          int  `json:"tunnel_min_relays"`
	TunnelMaxHops            int  `json:"tunnel_max_hops"`
	TunnelTTLSeconds         int  `json:"tunnel_ttl_seconds"`
	TunnelAckTimeoutMs       int  `json:"tunnel_ack_timeout_ms"`
	TunnelRelayRatingEnabled bool `json:"tunnel_relay_rating_enabled"`
	TunnelSubnetDiversity    bool `json:"tunnel_subnet_diversity"`
	TunnelPoolSize           int  `json:"tunnel_pool_size"`
	TunnelDegradeThreshold   int  `json:"tunnel_degrade_threshold"`

	ResultsDir       string `json:"results_dir"`
	TunnelExperiment bool   `json:"tunnel_experiment"`
	NetworkSize      int    `json:"network_size"`

	// Stage 7 file transfer settings (E7-3, E7-4).
	FileTransferEnabled bool   `json:"file_transfer_enabled"`
	FileChunkBytes      int    `json:"file_chunk_bytes"`
	FileMaxBytes        int64  `json:"file_max_bytes"`
	FileDir             string `json:"file_dir"`
	FileTimeoutMs       int    `json:"file_timeout_ms"`

	// Stage 7 Sybil/Eclipse defense toggles (E7-3, E7-8).
	SybilMaxPerSubnet   int `json:"sybil_max_per_subnet"`
	LookupDisjointPaths int `json:"lookup_disjoint_paths"`
}

func Default() Config {
	return Config{
		ListenHost:             "127.0.0.1",
		NodeIDBits:             256,
		KBucketSize:            4,
		Alpha:                  3,
		ConnectTimeoutMs:       3000,
		ReadTimeoutMs:          5000,
		PingTimeoutMs:          5000,
		WriteTimeoutMs:         5000,
		MaxFramePayload:        65536,
		ProtocolVersion:        1,
		LogLevel:               "INFO",
		TTLSeconds:             180,
		SecurityEnabled:        true,
		SecurityAEAD:           "aes-gcm",
		SecuritySessionReplay:  1024,
		TunnelMinRelays:        3,
		TunnelMaxHops:          5,
		TunnelTTLSeconds:       120,
		TunnelAckTimeoutMs:     3000,
		TunnelPoolSize:         3,
		TunnelDegradeThreshold: 2,
		ResultsDir:             "results",
		FileTransferEnabled:    true,
		FileChunkBytes:         32768,
		FileMaxBytes:           10 * 1024 * 1024,
		FileTimeoutMs:          30000,
		SybilMaxPerSubnet:      0,
		LookupDisjointPaths:    1,
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return cfg, err
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return cfg, err
		}
	}
	if err := applyEnv(&cfg); err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) error {
	if v := os.Getenv("SETI_STATE_DIR"); v != "" {
		cfg.StateDir = v
	}
	if v := os.Getenv("SETI_LISTEN_HOST"); v != "" {
		cfg.ListenHost = v
	}
	if v := os.Getenv("SETI_ADVERTISE_HOST"); v != "" {
		cfg.AdvertiseHost = v
	}
	if v := os.Getenv("SETI_LISTEN_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 0 || p > 65535 {
			return fmt.Errorf("SETI_LISTEN_PORT=%q: invalid port", v)
		}
		cfg.ListenPort = uint16(p)
	}
	if v := os.Getenv("SETI_BOOTSTRAP_PEERS"); v != "" {
		peers, err := parsePeers(v)
		if err != nil {
			return fmt.Errorf("SETI_BOOTSTRAP_PEERS=%q: %w", v, err)
		}
		cfg.BootstrapPeers = peers
	}
	if v := os.Getenv("SETI_K_BUCKET_SIZE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_K_BUCKET_SIZE=%q: invalid int", v)
		}
		cfg.KBucketSize = n
	}
	if v := os.Getenv("SETI_ALPHA"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_ALPHA=%q: invalid int", v)
		}
		cfg.Alpha = n
	}
	if v := os.Getenv("SETI_TTL_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_TTL_SECONDS=%q: invalid int", v)
		}
		cfg.TTLSeconds = n
	}
	if v := os.Getenv("SETI_WRITE_TIMEOUT_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_WRITE_TIMEOUT_MS=%q: invalid int", v)
		}
		cfg.WriteTimeoutMs = n
	}
	if v := os.Getenv("SETI_SECURITY_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("SETI_SECURITY_ENABLED=%q: invalid bool", v)
		}
		cfg.SecurityEnabled = b
	}
	if v := os.Getenv("SETI_SECURITY_AEAD"); v != "" {
		cfg.SecurityAEAD = v
	}
	if v := os.Getenv("SETI_SECURITY_SESSION_REPLAY_LRU"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_SECURITY_SESSION_REPLAY_LRU=%q: invalid int", v)
		}
		cfg.SecuritySessionReplay = n
	}
	if v := os.Getenv("SETI_RESULTS_DIR"); v != "" {
		cfg.ResultsDir = v
	}
	if v := os.Getenv("SETI_TUNNEL_EXPERIMENT"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("SETI_TUNNEL_EXPERIMENT=%q: invalid bool", v)
		}
		cfg.TunnelExperiment = b
	}
	if v := os.Getenv("SETI_TUNNEL_POOL_SIZE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_TUNNEL_POOL_SIZE=%q: invalid int", v)
		}
		cfg.TunnelPoolSize = n
	}
	if v := os.Getenv("SETI_NETWORK_SIZE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("SETI_NETWORK_SIZE=%q: invalid int", v)
		}
		cfg.NetworkSize = n
	}
	// Stage 7 environment overrides for file transfer and Sybil/Eclipse defenses.
	if v := os.Getenv("SETI_FILE_TRANSFER_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("SETI_FILE_TRANSFER_ENABLED=%q: invalid bool", v)
		}
		cfg.FileTransferEnabled = b
	}
	if v := os.Getenv("SETI_FILE_CHUNK_BYTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_FILE_CHUNK_BYTES=%q: invalid int", v)
		}
		cfg.FileChunkBytes = n
	}
	if v := os.Getenv("SETI_FILE_MAX_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("SETI_FILE_MAX_BYTES=%q: invalid int64", v)
		}
		cfg.FileMaxBytes = n
	}
	if v := os.Getenv("SETI_FILE_DIR"); v != "" {
		cfg.FileDir = v
	}
	if v := os.Getenv("SETI_FILE_TIMEOUT_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_FILE_TIMEOUT_MS=%q: invalid int", v)
		}
		cfg.FileTimeoutMs = n
	}
	if v := os.Getenv("SETI_SYBIL_MAX_PER_SUBNET"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_SYBIL_MAX_PER_SUBNET=%q: invalid int", v)
		}
		cfg.SybilMaxPerSubnet = n
	}
	if v := os.Getenv("SETI_LOOKUP_DISJOINT_PATHS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SETI_LOOKUP_DISJOINT_PATHS=%q: invalid int", v)
		}
		cfg.LookupDisjointPaths = n
	}
	return nil
}

func parsePeers(s string) ([]Contact, error) {
	parts := strings.Split(s, ",")
	out := make([]Contact, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		var nodeID string
		hostPort := p
		if at := strings.IndexByte(p, '@'); at >= 0 {
			nodeID = strings.TrimSpace(p[:at])
			hostPort = strings.TrimSpace(p[at+1:])
			if b, err := hex.DecodeString(nodeID); err != nil || len(b) != 32 {
				return nil, fmt.Errorf("bootstrap peer node_id %q invalid (want 64 hex chars)", nodeID)
			}
		}
		host, portStr, err := net.SplitHostPort(hostPort)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("port %q invalid", portStr)
		}
		out = append(out, Contact{NodeID: nodeID, Host: host, Port: uint16(port)})
	}
	return out, nil
}

func (c Config) Validate() error {
	if c.NodeIDBits != 256 {
		return fmt.Errorf("node_id_bits must be 256, got %d", c.NodeIDBits)
	}
	if c.KBucketSize < 1 {
		return fmt.Errorf("k_bucket_size must be >= 1, got %d", c.KBucketSize)
	}
	if c.Alpha < 1 {
		return fmt.Errorf("alpha must be >= 1, got %d", c.Alpha)
	}
	if c.ConnectTimeoutMs <= 0 {
		return fmt.Errorf("connect_timeout_ms must be > 0")
	}
	if c.ReadTimeoutMs <= 0 {
		return fmt.Errorf("read_timeout_ms must be > 0")
	}
	if c.PingTimeoutMs <= 0 {
		return fmt.Errorf("ping_timeout_ms must be > 0")
	}
	if c.WriteTimeoutMs <= 0 {
		return fmt.Errorf("write_timeout_ms must be > 0")
	}
	if c.MaxFramePayload <= 0 || c.MaxFramePayload > 65536 {
		return fmt.Errorf("max_frame_payload must be in (0, 65536], got %d", c.MaxFramePayload)
	}
	if c.ProtocolVersion != 1 {
		return fmt.Errorf("protocol_version must be 1, got %d", c.ProtocolVersion)
	}
	if c.TTLSeconds < 2 {
		return fmt.Errorf("ttl_seconds must be >= 2, got %d", c.TTLSeconds)
	}
	if !c.SecurityEnabled {
		return fmt.Errorf("security_enabled must be true")
	}
	if c.SecurityAEAD != "aes-gcm" {
		return fmt.Errorf("security_aead must be aes-gcm, got %q", c.SecurityAEAD)
	}
	if c.SecuritySessionReplay < 1 {
		return fmt.Errorf("security_session_replay_lru must be >= 1")
	}
	if c.TunnelMinRelays < 1 {
		return fmt.Errorf("tunnel_min_relays must be >= 1")
	}
	if c.TunnelMaxHops < c.TunnelMinRelays+1 {
		return fmt.Errorf("tunnel_max_hops must be >= tunnel_min_relays+1")
	}
	if c.TunnelTTLSeconds < 1 {
		return fmt.Errorf("tunnel_ttl_seconds must be >= 1")
	}
	if c.TunnelAckTimeoutMs < 1 {
		return fmt.Errorf("tunnel_ack_timeout_ms must be >= 1")
	}
	if c.TunnelPoolSize < 1 {
		return fmt.Errorf("tunnel_pool_size must be >= 1")
	}
	if c.TunnelExperiment && c.ResultsDir == "" {
		return fmt.Errorf("results_dir must be set when tunnel_experiment=true")
	}
	// Validate Stage 7 file transfer limits (keep chunks safely below MAX_FRAME_PAYLOAD after JSON+base64+AEAD).
	if c.FileChunkBytes < 1024 || c.FileChunkBytes > 49152 {
		return fmt.Errorf("file_chunk_bytes must be in [1024, 49152], got %d", c.FileChunkBytes)
	}
	if c.FileMaxBytes < 1024 {
		return fmt.Errorf("file_max_bytes must be >= 1024, got %d", c.FileMaxBytes)
	}
	if c.FileTimeoutMs < 100 {
		return fmt.Errorf("file_timeout_ms must be >= 100, got %d", c.FileTimeoutMs)
	}
	// Validate Stage 7 Sybil/Eclipse defense parameters.
	if c.SybilMaxPerSubnet < 0 {
		return fmt.Errorf("sybil_max_per_subnet must be >= 0, got %d", c.SybilMaxPerSubnet)
	}
	if c.LookupDisjointPaths < 1 || c.LookupDisjointPaths > 8 {
		return fmt.Errorf("lookup_disjoint_paths must be in [1, 8], got %d", c.LookupDisjointPaths)
	}
	for i, p := range c.BootstrapPeers {
		if p.NodeID != "" {
			if b, err := hex.DecodeString(p.NodeID); err != nil || len(b) != 32 {
				return fmt.Errorf("bootstrap_peers[%d].node_id invalid (want 64 hex chars)", i)
			}
		}
		if p.Host == "" {
			return fmt.Errorf("bootstrap_peers[%d].host empty", i)
		}
		if p.Port == 0 {
			return fmt.Errorf("bootstrap_peers[%d].port zero", i)
		}
	}
	return nil
}
