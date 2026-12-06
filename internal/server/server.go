// Package server 实现 QClip 的服务端子命令。
//
// 子命令：
//
//	qclip serve    启动 HTTP 服务（默认）
//	qclip token    签发一枚新的设备令牌
//	qclip sweep    立即清理一次过期条目
//	qclip version  打印版本
package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
	"github.com/sky/cloud-clipdaboard/internal/blob"
	"github.com/sky/cloud-clipdaboard/internal/config"
	"github.com/sky/cloud-clipdaboard/internal/httpapi"
	"github.com/sky/cloud-clipdaboard/internal/sign"
	"github.com/sky/cloud-clipdaboard/internal/store"
	"github.com/sky/cloud-clipdaboard/internal/version"
)

// Version 是服务端版本号（与服务端 HTTP 的 version 字段一致）。
var Version = version.Version

// Run 执行服务端子命令。参数是 os.Args[1:] 去掉子命令后的剩余部分。
func Run(args []string) error {
	if len(args) == 0 {
		return errors.New("missing server command")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		return runServe()
	case "token":
		return runToken(rest)
	case "owner":
		return runOwner(rest)
	case "passwd":
		return runPasswd(rest)
	case "tenant":
		return runTenant(rest)
	case "reindex":
		return runReindex()
	case "sweep":
		return runSweep()
	case "version":
		fmt.Println("qclip", Version)
		return nil
	default:
		return fmt.Errorf("unknown server command %q", cmd)
	}
}

// Usage 返回服务端子命令帮助。
func Usage() string { return usage }

const usage = `qclip — QClip server

usage:
  qclip [serve]      start the HTTP server
  qclip token NAME [--tenant HANDLE] [--read-only]   issue a device token (agent tokens should use --read-only)
  qclip owner HANDLE   make HANDLE the sole owner (admin) of this instance
  qclip passwd [--tenant HANDLE]    set the login password for an account
  qclip tenant create HANDLE   create another tenant (for family / team sharing)
  qclip reindex      backfill embeddings + summaries for existing items
  qclip sweep        delete expired transient items now
  qclip version

environment:
  CTX_DATABASE_URL   postgres DSN (required)
  CTX_KEK            32-byte master key, hex or base64 (required unless CTX_KEK_FILE is set)
  CTX_KEK_FILE       file holding the master key (used when CTX_KEK is empty)
  CTX_KEK_AUTOGEN    create CTX_KEK_FILE on first start when it is missing (1/true)
  CTX_ADDR           listen address (default 127.0.0.1:8787)
  CTX_BLOB_DIR       ciphertext directory (default ./data/blobs)
  CTX_PUBLIC_URL     public base URL used to sign download links
  CTX_TTL_HOURS      transient lifetime (default 168)
  CTX_MAX_UPLOAD_MB  per-item size cap (default 50)
`

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("CTX_LOG_DEBUG") != "" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

func bootstrap() (*config.Config, *store.Store, *blob.Switcher, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, err
	}

	// 先按环境变量建一个基础实现（开发用本地目录），
	// 再读数据库里的运行时配置，能连上就切到 S3。
	base, err := blob.NewFromEnv()
	if err != nil {
		return nil, nil, nil, err
	}
	switcher := blob.NewSwitcher(base)

	st, err := store.Open(context.Background(), cfg.DatabaseURL, cfg.KEK, switcher)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := st.Migrate(context.Background()); err != nil {
		st.Close()
		return nil, nil, nil, err
	}

	// 自动生成的密钥只在空库上成立。库里已有账号说明旧 DEK 是用另一把
	// KEK 包裹的，这时候"生成一把新的然后照常启动"只会让所有内容变成
	// 解不开的乱码——宁可启动失败，也不要把数据静默写坏。
	if cfg.KEKSource == config.KEKSourceGenerated {
		n, err := st.CountTenants(context.Background())
		if err != nil {
			st.Close()
			return nil, nil, nil, fmt.Errorf("store: count tenants: %w", err)
		}
		if n > 0 {
			st.Close()
			return nil, nil, nil, fmt.Errorf(
				"config: a new master key was generated at %s, but the database already has %d account(s); "+
					"restore the original key (set CTX_KEK, or put the old key back into CTX_KEK_FILE) instead of generating a new one",
				cfg.KEKFile, n)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if dbCfg, secrets, err := st.GetStorageConfig(ctx); err == nil && dbCfg.Provider == "s3" {
		s3, buildErr := blob.NewS3(blob.S3Config{
			Endpoint: dbCfg.Endpoint, Region: dbCfg.Region, Bucket: dbCfg.Bucket,
			AccessKey: secrets.AccessKey, SecretKey: secrets.SecretKey,
			UseSSL: dbCfg.UseSSL, PathStyle: dbCfg.PathStyle,
		})
		if buildErr == nil && s3.HealthCheck(ctx) == nil {
			switcher.Set(s3)
		}
	}
	return &cfg, st, switcher, nil
}

func runServe() error {
	log := newLogger()

	cfg, st, blobs, err := bootstrap()
	if err == nil {
		log.Info("blob storage configured", "impl", blobs.Kind())
	}
	if err != nil {
		return err
	}
	defer st.Close()

	// 自动生成的密钥丢了就再也解不开已有内容，必须把这句话说清楚。
	if cfg.KEKSource == config.KEKSourceGenerated {
		log.Warn("generated a new master key on first start — back it up now",
			"path", cfg.KEKFile, "hint", "losing this file makes all stored content unreadable")
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 对象存储探活：失败只警告，不阻塞启动——时间线与检索不依赖它。
	if err := blobs.HealthCheck(rootCtx); err != nil {
		log.Warn("blob storage unhealthy (uploads will fail until fixed)", "impl", blobs.Kind(), "err", err)
	}

	// 初始化账号：默认不自动建号，让用户在网页上自己创建管理员。
	// 容器化部署可以用 CTX_BOOTSTRAP_PASSWORD 预置。
	bootHandle := os.Getenv("CTX_BOOTSTRAP_HANDLE")
	if bootHandle == "" {
		bootHandle = "default"
	}
	var bootHash string
	if pw := os.Getenv("CTX_BOOTSTRAP_PASSWORD"); pw != "" {
		if h, herr := auth.HashPassword(pw); herr == nil {
			bootHash = h
		} else {
			log.Error("CTX_BOOTSTRAP_PASSWORD invalid", "err", herr)
		}
	}
	boot, err := st.Bootstrap(rootCtx, bootHandle, bootHash)
	if err != nil {
		return err
	}
	if boot.Fresh {
		log.Warn("bootstrap account created from environment", "handle", bootHandle)
	} else if n, cerr := st.CountTenants(rootCtx); cerr == nil && n == 0 {
		log.Info("no accounts yet — open the web UI to create the admin account")
	}

	// 全新部署时第一个租户可能在迁移之后才创建，补一次 owner。
	if handle, promoted, oerr := st.EnsureOwner(rootCtx); oerr != nil {
		log.Error("ensure owner failed", "err", oerr)
	} else if promoted {
		log.Info("promoted first tenant to owner", "handle", handle)
	}

	api := httpapi.New(httpapi.Options{
		Store:     st,
		Blobs:     blobs,
		Signer:    sign.New(cfg.KEK),
		PublicURL: cfg.PublicURL,
		MaxInline: cfg.MaxInline,
		MaxUpload: cfg.MaxUpload,
		TTL:       cfg.TTL,
		Logger:    log,
		Version:   Version,
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go sweepLoop(rootCtx, st, log)

	errCh := make(chan error, 1)
	go func() {
		log.Info("qclip listening", "addr", cfg.Addr, "public_url", cfg.PublicURL,
			"db", st.Driver(), "ttl_hours", int(cfg.TTL.Hours()))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-rootCtx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func sweepLoop(ctx context.Context, st *store.Store, log *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	sweep := func() {
		n, err := st.Sweep(ctx)
		if err != nil {
			log.Error("sweep items failed", "err", err)
		} else if n > 0 {
			log.Info("swept expired items", "count", n)
		}
		// 过期/已撤销的会话一起清掉，否则 sessions 表只增不减。
		if m, err := st.CleanupSessions(ctx); err == nil && m > 0 {
			log.Info("cleaned sessions", "count", m)
		}
		if n, err := st.CleanupDeviceGrants(ctx); err == nil && n > 0 {
			log.Info("cleaned device grants", "count", n)
		}
	}

	sweep()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

func runToken(args []string) error {
	name := "device"
	tenantHandle := ""
	readOnly := false
	for i := 0; i < len(args); i++ {
		if args[i] == "--tenant" && i+1 < len(args) {
			tenantHandle = args[i+1]
			i++
			continue
		}
		if args[i] == "--read-only" {
			readOnly = true
			continue
		}
		if len(args[i]) > 0 && args[i][0] != '-' {
			name = args[i]
		}
	}

	_, st, _, err := bootstrap()
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tenantID, err := st.DefaultTenant(ctx)
	if tenantHandle != "" {
		tenantID, err = st.TenantIDByHandle(ctx, tenantHandle)
	}
	if err != nil {
		return fmt.Errorf("找不到租户（先启动一次 qclip serve 完成初始化）: %w", err)
	}
	var scopes []string
	if readOnly {
		scopes = []string{"read:self"}
	}
	token, err := st.CreateDeviceScoped(ctx, tenantID, name, "cli", scopes)
	if err != nil {
		return err
	}
	mode := "读写"
	if readOnly {
		mode = "只读"
	}
	fmt.Printf("tenant: %s\nscope:  %s\ntoken:  %s\n\nAdd it to your shell:\n  export CTX_TOKEN=%s\n",
		tenantID, mode, token, token)
	return nil
}

// runTenant 创建第二个租户。M2 的共享是租户之间的，所以需要一个真实的接收方。
// runPasswd 设置登录密码。交互式输入两次，避免手滑。
// runOwner 显式移交/修复管理员。
func runOwner(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: qclip owner HANDLE")
	}
	handle := args[0]
	_, st, _, err := bootstrap()
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := st.SetOwner(ctx, handle); err != nil {
		return fmt.Errorf("找不到账号 %q 或写入失败: %w", handle, err)
	}
	fmt.Printf("已把 %s 设为唯一 owner。\n", handle)
	return nil
}

func runPasswd(args []string) error {
	handle := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--tenant" && i+1 < len(args) {
			handle = args[i+1]
			i++
		}
	}

	_, st, _, err := bootstrap()
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tenantID, err := st.DefaultTenant(ctx)
	if handle != "" {
		tenantID, err = st.TenantIDByHandle(ctx, handle)
	}
	if err != nil {
		return errors.New("找不到账号（先启动一次 qclip serve 完成初始化）")
	}

	first, err := readSecret("新密码：")
	if err != nil {
		return err
	}
	second, err := readSecret("再输一次：")
	if err != nil {
		return err
	}
	if first != second {
		return errors.New("两次输入不一致")
	}
	hash, err := auth.HashPassword(first)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, tenantID, hash); err != nil {
		return err
	}
	fmt.Println("密码已更新。")
	return nil
}

// stdinReader 必须是全局唯一的：每次 new 一个 bufio.Reader 会把多行输入
// 一次性读进各自的缓冲区，第二次读就拿到 EOF（密码确认那一步会立刻失败）。
var stdinReader = bufio.NewReader(os.Stdin)

// readSecret 读一行输入并临时关掉终端回显。
func readSecret(prompt string) (string, error) {
	fmt.Print(prompt)

	// stty 只在有终端时有意义；管道输入时直接读即可。
	if fi, err := os.Stdin.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		_ = exec.Command("stty", "-echo").Run()
		defer func() {
			_ = exec.Command("stty", "echo").Run()
			fmt.Println()
		}()
	}

	line, err := stdinReader.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func newRandomPassword() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func runTenant(args []string) error {
	if len(args) < 2 || args[0] != "create" {
		return errors.New("usage: qclip tenant create HANDLE")
	}
	handle := args[1]

	_, st, _, err := bootstrap()
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tenantID, token, err := st.CreateTenant(ctx, handle, handle+"-cli")
	if err != nil {
		return err
	}
	password, err := newRandomPassword()
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, tenantID, hash); err != nil {
		return err
	}
	fmt.Printf("tenant:   %s\nhandle:   %s\npassword: %s\ntoken:    %s\n\n（密码只显示这一次，可用 ctxd passwd --tenant %s 修改）\n",
		tenantID, handle, password, token, handle)
	return nil
}

// runReindex 给存量数据补检索索引与摘要（换分词方案后也用这个重算）。
func runReindex() error {
	_, st, _, err := bootstrap()
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	total := 0
	for {
		n, err := st.ReindexPending(ctx, 100)
		if err != nil {
			return err
		}
		total += n
		if n == 0 {
			break
		}
		fmt.Printf("indexed %d item(s)…\n", total)
	}
	fmt.Printf("done: %d item(s) indexed\n", total)
	return nil
}

func runSweep() error {
	_, st, _, err := bootstrap()
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	n, err := st.Sweep(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("swept %d expired item(s)\n", n)
	return nil
}
