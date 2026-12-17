package unit

import (
	"testing"

	"seti-p2p/internal/config"
)

// TestConfigStage7Defaults verifies default values for Stage 7 extension toggles.
func TestConfigStage7Defaults(t *testing.T) {
	cfg := config.Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Default().Validate() failed: %v", err)
	}
	if !cfg.FileTransferEnabled {
		t.Fatal("expected FileTransferEnabled=true by default")
	}
	if cfg.FileChunkBytes != 32768 {
		t.Fatalf("FileChunkBytes=%d, want 32768", cfg.FileChunkBytes)
	}
	if cfg.FileMaxBytes != 10*1024*1024 {
		t.Fatalf("FileMaxBytes=%d, want 10485760", cfg.FileMaxBytes)
	}
	if cfg.FileTimeoutMs != 30000 {
		t.Fatalf("FileTimeoutMs=%d, want 30000", cfg.FileTimeoutMs)
	}
	if cfg.SybilMaxPerSubnet != 0 {
		t.Fatalf("SybilMaxPerSubnet=%d, want 0", cfg.SybilMaxPerSubnet)
	}
	if cfg.LookupDisjointPaths != 1 {
		t.Fatalf("LookupDisjointPaths=%d, want 1", cfg.LookupDisjointPaths)
	}
}

// TestConfigStage7ValidateRejectsInvalid checks boundary validation for Stage 7 fields.
func TestConfigStage7ValidateRejectsInvalid(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.Config)
	}{
		{"chunk_too_small", func(c *config.Config) { c.FileChunkBytes = 512 }},
		{"chunk_too_large", func(c *config.Config) { c.FileChunkBytes = 65536 }},
		{"max_bytes_too_small", func(c *config.Config) { c.FileMaxBytes = 100 }},
		{"file_timeout_too_small", func(c *config.Config) { c.FileTimeoutMs = 10 }},
		{"negative_sybil_quota", func(c *config.Config) { c.SybilMaxPerSubnet = -1 }},
		{"disjoint_zero", func(c *config.Config) { c.LookupDisjointPaths = 0 }},
		{"disjoint_too_large", func(c *config.Config) { c.LookupDisjointPaths = 9 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}

// TestConfigStage7EnvOverrides verifies SETI_* env parsing for Stage 7 options.
func TestConfigStage7EnvOverrides(t *testing.T) {
	t.Setenv("SETI_FILE_TRANSFER_ENABLED", "false")
	t.Setenv("SETI_FILE_CHUNK_BYTES", "16384")
	t.Setenv("SETI_FILE_MAX_BYTES", "2097152")
	t.Setenv("SETI_FILE_DIR", t.TempDir())
	t.Setenv("SETI_FILE_TIMEOUT_MS", "5000")
	t.Setenv("SETI_SYBIL_MAX_PER_SUBNET", "2")
	t.Setenv("SETI_LOOKUP_DISJOINT_PATHS", "3")
	t.Setenv("SETI_ADVERTISE_HOST", "node-a1")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.FileTransferEnabled {
		t.Fatal("FileTransferEnabled should be false")
	}
	if cfg.FileChunkBytes != 16384 {
		t.Fatalf("FileChunkBytes=%d, want 16384", cfg.FileChunkBytes)
	}
	if cfg.FileMaxBytes != 2097152 {
		t.Fatalf("FileMaxBytes=%d, want 2097152", cfg.FileMaxBytes)
	}
	if cfg.FileTimeoutMs != 5000 {
		t.Fatalf("FileTimeoutMs=%d, want 5000", cfg.FileTimeoutMs)
	}
	if cfg.SybilMaxPerSubnet != 2 {
		t.Fatalf("SybilMaxPerSubnet=%d, want 2", cfg.SybilMaxPerSubnet)
	}
	if cfg.LookupDisjointPaths != 3 {
		t.Fatalf("LookupDisjointPaths=%d, want 3", cfg.LookupDisjointPaths)
	}
	if cfg.AdvertiseHost != "node-a1" {
		t.Fatalf("AdvertiseHost=%q, want node-a1", cfg.AdvertiseHost)
	}
}
