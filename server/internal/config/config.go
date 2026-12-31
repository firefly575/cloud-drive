package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const Version = "1.0.0"

type WebDAVConfig struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen"`
}

type ManagerConfig struct {
	Listen    string `json:"listen"`
	ServerExe string `json:"server_exe"`
	PublicURL string `json:"public_url"`
}

type EmailConfig struct {
	Enabled  bool   `json:"enabled"`
	SMTPHost string `json:"smtp_host"`
	SMTPPort int    `json:"smtp_port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"from_name"`
}

// DiscoveryConfig controls the LAN autodiscovery responder (UDP broadcast).
// Clients on the same network can find this server without Tailscale or a
// manually typed address.
type DiscoveryConfig struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Name    string `json:"name,omitempty"`
}

type Config struct {
	Listen      string          `json:"listen"`
	StorageRoot string          `json:"storage_root"` // 普通文件存储目录
	VaultRoot   string          `json:"vault_root"`   // 加密（加密空间/隐藏）文件存储目录
	TrashRoot   string          `json:"trash_root"`   // 回收站（litter）存储目录
	DataDir     string          `json:"data_dir"`
	WebDAV      WebDAVConfig    `json:"webdav"`
	Manager     ManagerConfig   `json:"manager"`
	Discovery   DiscoveryConfig `json:"discovery"`
	FFmpegPath  string          `json:"ffmpeg_path,omitempty"`
	WebDir      string          `json:"web_dir,omitempty"`
	Email       EmailConfig     `json:"email"`
}

// DefaultBaseDir returns the per-user directory used for fresh installs, e.g.
// C:\Users\<user>\FireflyServer on Windows. Everything defaults inside it so the
// server works out of the box without editing config.json.
func DefaultBaseDir() string {
	home := ""
	if h, err := os.UserHomeDir(); err == nil {
		home = strings.TrimSpace(h)
	}
	if home == "" {
		home = strings.TrimSpace(os.Getenv("USERPROFILE"))
	}
	if home == "" {
		home = "."
	}
	return filepath.Join(home, "FireflyServer")
}

func DefaultStorageRoot() string { return filepath.Join(DefaultBaseDir(), "files") }
func DefaultVaultRoot() string   { return filepath.Join(DefaultBaseDir(), "encrypted") }
func DefaultTrashRoot() string   { return filepath.Join(DefaultBaseDir(), "trash") }
func DefaultDataDir() string     { return filepath.Join(DefaultBaseDir(), "data") }

func isPlaceholderPath(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">")
}

func usableRoot(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || isPlaceholderPath(s) {
		return ""
	}
	return s
}

// EffectiveVaultRoot returns the encrypted-file storage root. Old configs that
// only have storage_root keep the legacy <storage_root>/encryption layout.
func (c *Config) EffectiveVaultRoot() string {
	if s := usableRoot(c.VaultRoot); s != "" {
		return s
	}
	if s := usableRoot(c.StorageRoot); s != "" {
		return filepath.Join(s, "encryption")
	}
	return DefaultVaultRoot()
}

// EffectiveTrashRoot returns the recycle-bin storage root. Old configs that
// only have storage_root keep the legacy <storage_root>/litter layout.
func (c *Config) EffectiveTrashRoot() string {
	if s := usableRoot(c.TrashRoot); s != "" {
		return s
	}
	if s := usableRoot(c.StorageRoot); s != "" {
		return filepath.Join(s, "litter")
	}
	return DefaultTrashRoot()
}

// Default returns a configuration suitable for a fresh install: user files are
// stored under the current Windows user's profile folder (C:\Users\<user>\FireflyServer).
func Default() *Config {
	return &Config{
		Listen:      "0.0.0.0:8080",
		StorageRoot: DefaultStorageRoot(),
		VaultRoot:   DefaultVaultRoot(),
		TrashRoot:   DefaultTrashRoot(),
		DataDir:     DefaultDataDir(),
		WebDAV: WebDAVConfig{
			Enabled: true,
			Listen:  "0.0.0.0:8081",
		},
		Manager: ManagerConfig{
			Listen:    "127.0.0.1:8090",
			ServerExe: "",
			PublicURL: "",
		},
		Discovery: DiscoveryConfig{
			Enabled: true,
			Port:    8097,
		},
		FFmpegPath: "",
		Email: EmailConfig{
			Enabled:  false,
			SMTPHost: "<SMTP_HOST>",
			SMTPPort: 465,
			Username: "<SMTP_USERNAME>",
			Password: "<SMTP_PASSWORD_OR_AUTH_CODE>",
			From:     "<SMTP_FROM>",
			FromName: "firefly网盘",
		},
	}
}

// ResolvePath finds the config file from the -config flag or sensible defaults.
func ResolvePath(flagValue string) string {
	if strings.TrimSpace(flagValue) != "" {
		return flagValue
	}
	if env := strings.TrimSpace(os.Getenv("FIREFLY_CONFIG")); env != "" {
		return env
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "config.json")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if _, err := os.Stat("config.json"); err == nil {
		return "config.json"
	}
	return "config.json"
}

// Load reads the config file, creating a default one when it does not exist.
func Load(path string) (*Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(abs)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		if dir := filepath.Dir(abs); dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		if werr := Save(abs, cfg); werr != nil {
			return nil, werr
		}
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg := Default()
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if strings.TrimSpace(cfg.Listen) == "" {
		cfg.Listen = "0.0.0.0:8080"
	}
	// Storage roots: empty or leftover "<...>" placeholders fall back to the
	// per-user defaults. Configs written before vault_root/trash_root existed
	// keep the legacy <storage_root>/encryption and <storage_root>/litter layout.
	var present map[string]json.RawMessage
	_ = json.Unmarshal(raw, &present)
	_, hasVaultKey := present["vault_root"]
	_, hasTrashKey := present["trash_root"]
	storageUsable := usableRoot(cfg.StorageRoot) != ""
	if !storageUsable {
		cfg.StorageRoot = DefaultStorageRoot()
	} else {
		cfg.StorageRoot = strings.TrimSpace(cfg.StorageRoot)
	}
	if !hasVaultKey || usableRoot(cfg.VaultRoot) == "" {
		if storageUsable {
			cfg.VaultRoot = filepath.Join(cfg.StorageRoot, "encryption")
		} else {
			cfg.VaultRoot = DefaultVaultRoot()
		}
	} else {
		cfg.VaultRoot = strings.TrimSpace(cfg.VaultRoot)
	}
	if !hasTrashKey || usableRoot(cfg.TrashRoot) == "" {
		if storageUsable {
			cfg.TrashRoot = filepath.Join(cfg.StorageRoot, "litter")
		} else {
			cfg.TrashRoot = DefaultTrashRoot()
		}
	} else {
		cfg.TrashRoot = strings.TrimSpace(cfg.TrashRoot)
	}
	if usableRoot(cfg.DataDir) == "" {
		cfg.DataDir = DefaultDataDir()
	} else {
		cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	}
	if strings.TrimSpace(cfg.WebDAV.Listen) == "" {
		cfg.WebDAV.Listen = "0.0.0.0:8081"
	}
	if strings.TrimSpace(cfg.Manager.Listen) == "" {
		cfg.Manager.Listen = "127.0.0.1:8090"
	}
	if cfg.Discovery.Port <= 0 || cfg.Discovery.Port > 65535 {
		cfg.Discovery.Port = 8097
	}
	if strings.TrimSpace(cfg.Email.SMTPHost) == "" {
		cfg.Email.SMTPHost = "<SMTP_HOST>"
	}
	if cfg.Email.SMTPPort == 0 {
		cfg.Email.SMTPPort = 465
	}
	if strings.TrimSpace(cfg.Email.From) == "" {
		cfg.Email.From = cfg.Email.Username
	}
	if strings.TrimSpace(cfg.Email.FromName) == "" {
		cfg.Email.FromName = "firefly网盘"
	}
	return cfg, nil
}

// Save writes the config atomically with indentation.
func Save(path string, cfg *Config) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := abs + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, abs)
}

// EnsureDirs makes sure storage and data folders exist.
func (c *Config) EnsureDirs() error {
	for _, d := range []string{
		c.StorageRoot,
		c.EffectiveVaultRoot(),
		c.EffectiveTrashRoot(),
		c.DataDir,
		filepath.Join(c.DataDir, "logs"),
		filepath.Join(c.DataDir, "uploads"),
		filepath.Join(c.DataDir, "tmp"),
		filepath.Join(c.DataDir, "thumbs"),
		filepath.Join(c.DataDir, "hls"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	return nil
}

// ServerAddr returns host:port for the API server (used by the manager).
func (c *Config) ServerAddr() string {
	addr := c.Listen
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	if strings.HasPrefix(addr, "[::]:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "[::]:")
	}
	return addr
}
