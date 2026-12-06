// Package localconfig 保存本机 CLI / MCP 桥使用的连接配置。
//
// 和 server 的配置不同：这里只有"连哪台 QClip、用什么设备 token"两件事。
// 文件必须 0600，因为这个 token 能读用户捕获过的全部内容。
package localconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config 是 ~/.config/qclip/config.json 的内容。
type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// ErrNotConfigured 表示本机还没有执行过 `qclip mcp login`。
var ErrNotConfigured = errors.New("localconfig: not configured")

// Path 返回配置文件路径。
//
// 优先用 CTX_CONFIG（测试与多实例部署），否则跟随系统的用户配置目录：
//   - macOS:   ~/Library/Application Support/qclip/config.json
//   - Linux:   ~/.config/qclip/config.json
//   - Windows: %AppData%\qclip\config.json
func Path() (string, error) {
	if p := os.Getenv("CTX_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, herr := os.UserHomeDir()
		if herr != nil || home == "" {
			return "", fmt.Errorf("localconfig: cannot locate user config directory")
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "qclip", "config.json"), nil
}

// Load 读取配置。文件不存在时返回 ErrNotConfigured。
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("%w (%s)", ErrNotConfigured, path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("localconfig: read %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("localconfig: parse %s: %w", path, err)
	}
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.URL == "" || cfg.Token == "" {
		return Config{}, fmt.Errorf("localconfig: %s is missing url or token", path)
	}
	return cfg, nil
}

// Save 原子写入配置并返回路径。权限固定 0600，目录 0700。
func Save(cfg Config) (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	if cfg.URL == "" || cfg.Token == "" {
		return "", errors.New("localconfig: url and token are required")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("localconfig: mkdir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return "", fmt.Errorf("localconfig: create temp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("localconfig: chmod temp: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("localconfig: write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("localconfig: close temp: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return "", fmt.Errorf("localconfig: rename to %s: %w", path, err)
	}
	// 覆盖已有文件时 Rename 会保留旧 inode 的权限；显式收紧一次。
	_ = os.Chmod(path, 0o600)
	return path, nil
}

// Remove 删除本机配置。文件不存在不算错误。
func Remove() (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("localconfig: remove %s: %w", path, err)
	}
	return path, nil
}
