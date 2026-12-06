// Package store 是唯一接触数据库的层。
//
// 两条纪律：
//  1. 任何查询都必须带 tenant_id 条件，不允许出现"全局查询"。
//  2. 正文只以密文形态落库，解密只发生在 Content()。
//
// 支持 Postgres（多租户、多进程、GIN 检索）和 SQLite（个人/单机）。
// 两者共用同一套业务代码，方言差异在 db.go 里收敛。
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sky/cloud-clipdaboard/internal/blob"
	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

//go:embed schema.sql
var schemaSQL string

//go:embed schema_sqlite.sql
var schemaSQLite string

var (
	// ErrNotFound 统一表示"不存在或不属于你"。两者刻意不区分，
	// 否则 404 与 403 的差异本身就成了跨租户探测手段。
	ErrNotFound = errors.New("store: not found")
	// ErrConflict 表示主键冲突（客户端重复提交同一个 id）。
	ErrConflict = errors.New("store: conflict")
)

// Store 封装数据库连接与密钥。
type Store struct {
	db      db
	dialect dialect
	kek     []byte
	blob    blob.Storage

	// 首次初始化需要串行化：SQLite 没有 advisory lock，
	// Postgres 虽然有，但单进程内用 mutex 更简单。
	bootstrapMu sync.Mutex

	dekMu sync.RWMutex
	deks  map[string][]byte
}

// Open 按 DSN 选择后端：
//
//	postgres://...  或 postgresql://...  → Postgres
//	sqlite:///path  或 file:/path        → SQLite
//
// SQLite 只支持单实例；Postgres 用于多租户/多进程部署。
func Open(ctx context.Context, dsn string, kek []byte, blobs blob.Storage) (*Store, error) {
	s := &Store{kek: kek, blob: blobs, deks: map[string][]byte{}}

	switch {
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			return nil, fmt.Errorf("store: connect postgres: %w", err)
		}
		s.db = &pgDB{pool: pool}
		s.dialect = dialectPostgres
	case strings.HasPrefix(dsn, "sqlite://"), strings.HasPrefix(dsn, "file:"), dsn == ":memory:":
		sqldb, err := openSQLite(dsn)
		if err != nil {
			return nil, err
		}
		if err := sqldb.PingContext(ctx); err != nil {
			_ = sqldb.Close()
			return nil, fmt.Errorf("store: connect sqlite: %w", err)
		}
		s.db = &sqliteDB{db: sqldb}
		s.dialect = dialectSQLite
	default:
		return nil, fmt.Errorf("store: unsupported dsn %q (want postgres:// or sqlite://)", dsn)
	}
	return s, nil
}

// Driver 返回 "postgres" / "sqlite"，用于启动日志。
func (s *Store) Driver() string {
	if s.dialect == dialectSQLite {
		return "sqlite"
	}
	return "postgres"
}

// Close 释放连接池。
func (s *Store) Close() { s.db.Close() }

// Ping 探活，供 readiness 用。
func (s *Store) Ping(ctx context.Context) error { return s.db.Ping(ctx) }

// Migrate 建表，幂等。
func (s *Store) Migrate(ctx context.Context) error {
	schema := schemaSQL
	if s.dialect == dialectSQLite {
		schema = schemaSQLite
	}
	if _, err := s.db.Exec(ctx, schema); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	return nil
}

// BootstrapResult 描述自动初始化的结果。Token 只在创建那一刻可见。
type BootstrapResult struct {
	TenantID string
	DeviceID string
	Token    string
	Fresh    bool
}

// CountTenants 返回实例里的账号数。
func (s *Store) CountTenants(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `select count(*) from tenants`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count tenants: %w", err)
	}
	return n, nil
}

// CreateFirstOwner 只在库里没有任何账号时创建管理员。
//
// 用事务级 advisory lock 串行化：否则两个并发的首次初始化请求会各建一个账号，
// 然后其中一个是 owner、另一个不是，形成"双管理员"这种难解释的状态。
func (s *Store) CreateFirstOwner(ctx context.Context, handle, passwordHash string) (string, error) {
	s.bootstrapMu.Lock()
	defer s.bootstrapMu.Unlock()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// SQLite 没有 advisory lock：进程内 mutex + 单连接已经足够。
	if s.dialect == dialectPostgres {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('ctx-first-owner'))`); err != nil {
			return "", fmt.Errorf("store: lock: %w", err)
		}
	}
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from tenants`).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		return "", ErrConflict
	}

	tenantID := id.New()
	dek, err := envelope.NewKey()
	if err != nil {
		return "", err
	}
	wrapped, err := envelope.Seal(s.kek, dek, []byte("tenant|"+tenantID))
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx,
		`insert into tenants (id, handle, dek_wrapped, password_hash, is_owner)
		 values ($1, $2, $3, $4, true)`,
		tenantID, handle, wrapped, passwordHash); err != nil {
		return "", fmt.Errorf("store: create first owner: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return tenantID, nil
}

// Bootstrap 只在显式提供了初始密码时创建账号（容器化/自动化部署用）。
// 否则留空，由用户在网页完成首次初始化。
func (s *Store) Bootstrap(ctx context.Context, handle, passwordHash string) (BootstrapResult, error) {
	if passwordHash == "" {
		return BootstrapResult{Fresh: false}, nil
	}
	s.bootstrapMu.Lock()
	defer s.bootstrapMu.Unlock()
	var n int
	if err := s.db.QueryRow(ctx, `select count(*) from tenants`).Scan(&n); err != nil {
		return BootstrapResult{}, fmt.Errorf("store: count tenants: %w", err)
	}
	if n > 0 {
		return BootstrapResult{Fresh: false}, nil
	}

	tenantID := id.New()
	dek, err := envelope.NewKey()
	if err != nil {
		return BootstrapResult{}, err
	}
	wrapped, err := envelope.Seal(s.kek, dek, []byte("tenant|"+tenantID))
	if err != nil {
		return BootstrapResult{}, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return BootstrapResult{}, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		`insert into tenants (id, handle, dek_wrapped, password_hash, is_owner)
		 values ($1, $2, $3, $4, true)`,
		tenantID, handle, wrapped, passwordHash); err != nil {
		return BootstrapResult{}, fmt.Errorf("store: insert tenant: %w", err)
	}

	token, err := envelope.NewToken()
	if err != nil {
		return BootstrapResult{}, err
	}
	deviceID := id.New()
	if _, err := tx.Exec(ctx,
		`insert into devices (id, tenant_id, name, platform, token_hash)
		 values ($1, $2, 'bootstrap', 'cli', $3)`,
		deviceID, tenantID, envelope.HashToken(token)); err != nil {
		return BootstrapResult{}, fmt.Errorf("store: insert device: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return BootstrapResult{}, fmt.Errorf("store: commit: %w", err)
	}
	return BootstrapResult{TenantID: tenantID, DeviceID: deviceID, Token: token, Fresh: true}, nil
}

// CreateDevice 签发一枚新令牌，用于多端接入或轮换。
// 默认给完整权限（CLI 要能 put）；agent 专用令牌用 CreateDeviceScoped 收紧。
func (s *Store) CreateDevice(ctx context.Context, tenantID, name, platform string) (string, error) {
	return s.CreateDeviceScoped(ctx, tenantID, name, platform, nil)
}

// CreateDeviceScoped 签发指定 scope 的令牌。scopes 为空时使用数据库默认值
// （read:self + write:self），不会出现"忘了传就变成只读"的意外。
func (s *Store) CreateDeviceScoped(ctx context.Context, tenantID, name, platform string, scopes []string) (string, error) {
	token, err := envelope.NewToken()
	if err != nil {
		return "", err
	}
	var execErr error
	if len(scopes) == 0 {
		_, execErr = s.db.Exec(ctx,
			`insert into devices (id, tenant_id, name, platform, token_hash)
			 values ($1, $2, $3, $4, $5)`,
			id.New(), tenantID, name, platform, envelope.HashToken(token))
	} else {
		_, execErr = s.db.Exec(ctx,
			`insert into devices (id, tenant_id, name, platform, token_hash, scopes)
			 values ($1, $2, $3, $4, $5, $6)`,
			id.New(), tenantID, name, platform, envelope.HashToken(token), s.scopeArg(scopes))
	}
	if execErr != nil {
		return "", fmt.Errorf("store: create device: %w", execErr)
	}
	return token, nil
}

// Authenticate 把 bearer token 换成身份。
func (s *Store) Authenticate(ctx context.Context, token string) (model.Principal, error) {
	if token == "" {
		return model.Principal{}, ErrNotFound
	}
	var p model.Principal
	var scopesRaw string
	err := s.db.QueryRow(ctx,
		`select id, tenant_id, `+s.scopeExpr("scopes")+` from devices
		 where token_hash = $1 and revoked_at is null`,
		envelope.HashToken(token)).Scan(&p.TokenID, &p.TenantID, &scopesRaw)
	if errors.Is(err, errNoRows) {
		return model.Principal{}, ErrNotFound
	}
	if err != nil {
		return model.Principal{}, fmt.Errorf("store: authenticate: %w", err)
	}
	p.DeviceID = p.TokenID
	scopes := parseScopes(scopesRaw)
	// 兼容升级前的老行：空 scope 视为完整权限，不要因为迁移把 CLI 变成只读。
	if len(scopes) == 0 {
		scopes = []string{"read:self", "write:self"}
	}
	p.Scopes = scopes
	go func(deviceID string) {
		// 更新时间戳失败不影响请求本身，用独立上下文避免被请求取消带走。
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = s.db.Exec(ctx, `update devices set last_seen_at = now() where id = $1`, deviceID)
	}(p.DeviceID)
	return p, nil
}

// CreateItemInput 是写入一条新捕获所需的全部字段。
type CreateItemInput struct {
	ID          string
	Kind        string
	Title       string
	Mime        string
	Bytes       int64
	Sha256      string
	BlobKey     string
	ContentCT   []byte // 内联密文；与 BlobKey 二选一
	CEK         []byte // 明文 CEK，入库前会用 DEK 包起来，用完即弃
	SourceApp   string
	SourceURL   string
	ThreadID    string
	Sensitivity string
	TTL         time.Duration
}

// CreateItem 写入一条捕获。
func (s *Store) CreateItem(ctx context.Context, tenantID string, in CreateItemInput) (model.Item, error) {
	dek, err := s.dek(ctx, tenantID)
	if err != nil {
		return model.Item{}, err
	}
	if len(in.CEK) != envelope.KeySize {
		return model.Item{}, fmt.Errorf("store: bad cek length %d", len(in.CEK))
	}
	wrapped, err := envelope.Seal(dek, in.CEK, itemAAD(tenantID, in.ID))
	if err != nil {
		return model.Item{}, err
	}

	sens := in.Sensitivity
	if sens == "" {
		sens = string(model.SensitivityNormal)
	}
	var expires *time.Time
	if in.TTL > 0 {
		t := time.Now().Add(in.TTL)
		expires = &t
	}

	_, err = s.db.Exec(ctx, `
		insert into items (id, tenant_id, kind, title, mime, bytes, sha256, blob_key,
		                   content_ct, source_app, source_url, thread_id, sensitivity,
		                   cek_wrapped, expires_at)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		in.ID, tenantID, in.Kind, in.Title, in.Mime, in.Bytes, in.Sha256, in.BlobKey,
		in.ContentCT, in.SourceApp, in.SourceURL, in.ThreadID, sens, wrapped, expires)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") ||
			strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return model.Item{}, ErrConflict
		}
		return model.Item{}, fmt.Errorf("store: insert item: %w", err)
	}
	return s.GetItem(ctx, tenantID, in.ID)
}

const itemCols = `id, tenant_id, kind, title, mime, bytes, sha256, blob_key, content_ct,
                  source_app, source_url, thread_id, state, visibility, sensitivity,
                  cek_wrapped, expires_at, captured_at, last_seen_at, seen_count, summary`

// itemColsQ 是带表别名 "i" 的版本。
// 多表 join 时 grants / thread_items 也有 id，不限定就会报 "column reference id is ambiguous"。
const itemColsQ = `i.id, i.tenant_id, i.kind, i.title, i.mime, i.bytes, i.sha256, i.blob_key,
                   i.content_ct, i.source_app, i.source_url, i.thread_id, i.state,
                   i.visibility, i.sensitivity, i.cek_wrapped, i.expires_at,
                   i.captured_at, i.last_seen_at, i.seen_count, i.summary`

type rowScanner interface {
	Scan(dest ...any) error
}

// scanItem 扫描 itemCols；extra 用于带附加列（例如 embedding）的查询。
func scanItem(sc rowScanner, extra ...any) (model.Item, error) {
	var (
		it  model.Item
		exp nullTime
	)
	dest := []any{&it.ID, &it.TenantID, &it.Kind, &it.Title, &it.Mime, &it.Bytes,
		&it.Sha256, &it.BlobKey, &it.ContentCT, &it.SourceApp, &it.SourceURL,
		&it.ThreadID, &it.State, &it.Visibility, &it.Sensitivity, &it.CEKWrapped,
		&exp, &it.CapturedAt, &it.LastSeenAt, &it.SeenCount, &it.Summary}
	dest = append(dest, extra...)
	err := sc.Scan(dest...)
	if errors.Is(err, errNoRows) {
		return model.Item{}, ErrNotFound
	}
	if err != nil {
		return model.Item{}, fmt.Errorf("store: scan item: %w", err)
	}
	if exp.Valid {
		t := exp.Time
		it.ExpiresAt = &t
	}
	return it, nil
}

// GetItem 按 id 取一条，租户不匹配等同于不存在。
func (s *Store) GetItem(ctx context.Context, tenantID, itemID string) (model.Item, error) {
	return scanItem(s.db.QueryRow(ctx,
		`select `+itemCols+` from items
		 where id = $1 and tenant_id = $2 and deleted_at is null`, itemID, tenantID))
}

// ListOptions 控制列表查询。
type ListOptions struct {
	Limit          int
	Offset         int
	Since          *time.Time
	Kind           string
	IncludeExpired bool
	ExcludeNoAgent bool
}

// ListItems 返回按时间倒序的条目。
func (s *Store) ListItems(ctx context.Context, tenantID string, o ListOptions) ([]model.Item, error) {
	if o.Limit <= 0 || o.Limit > 100 {
		o.Limit = 20
	}
	q := `select ` + itemCols + ` from items
	      where tenant_id = $1 and deleted_at is null`
	args := []any{tenantID}

	if !o.IncludeExpired {
		q += ` and (expires_at is null or expires_at > now())`
	}
	if o.ExcludeNoAgent {
		q += ` and sensitivity <> 'no_agent'`
	}
	if o.Kind != "" {
		args = append(args, o.Kind)
		q += fmt.Sprintf(" and kind = $%d", len(args))
	}
	if o.Since != nil {
		args = append(args, *o.Since)
		q += fmt.Sprintf(" and captured_at >= $%d", len(args))
	}
	args = append(args, o.Limit, o.Offset)
	q += fmt.Sprintf(" order by captured_at desc, id desc limit $%d offset $%d", len(args)-1, len(args))

	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list items: %w", err)
	}
	defer rows.Close()

	out := make([]model.Item, 0, o.Limit)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Promote 把一条从 transient 升级为永久保留，person 显式动作。
func (s *Store) Promote(ctx context.Context, tenantID, itemID string) error {
	tag, err := s.db.Exec(ctx,
		`update items set state = 'promoted', expires_at = null
		 where id = $1 and tenant_id = $2 and deleted_at is null`, itemID, tenantID)
	if err != nil {
		return fmt.Errorf("store: promote: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDelete 打删除标记，内容在 Sweep 中真正消失。
func (s *Store) SoftDelete(ctx context.Context, tenantID, itemID string) error {
	tag, err := s.db.Exec(ctx,
		`update items set deleted_at = now() where id = $1 and tenant_id = $2 and deleted_at is null`,
		itemID, tenantID)
	if err != nil {
		return fmt.Errorf("store: delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Restore 撤销一次软删除。
//
// 只做"取消删除标记"，不回填任何内容——因为内容从来没被真正删掉，
// 这也正是把删除做成软删的理由：撤销是免费的。
func (s *Store) Restore(ctx context.Context, tenantID, itemID string) error {
	tag, err := s.db.Exec(ctx,
		`update items set deleted_at = null
		 where id = $1 and tenant_id = $2 and deleted_at is not null`, itemID, tenantID)
	if err != nil {
		return fmt.Errorf("store: restore: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchSeen 记录 agent 读过哪些条目，用于 already_read 与审计。
func (s *Store) TouchSeen(ctx context.Context, tenantID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, tenantID)
	for i, id := range ids {
		args = append(args, id)
		placeholders[i] = fmt.Sprintf("$%d", len(args))
	}
	_, err := s.db.Exec(ctx,
		`update items set last_seen_at = now(), seen_count = seen_count + 1
		 where tenant_id = $1 and id in (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return fmt.Errorf("store: touch seen: %w", err)
	}
	return nil
}

// RecordBlob 登记一个已上传的密文对象。
func (s *Store) RecordBlob(ctx context.Context, tenantID, key string, size int64, sha string) error {
	_, err := s.db.Exec(ctx,
		`insert into blobs (key, tenant_id, bytes, sha256) values ($1,$2,$3,$4)`,
		key, tenantID, size, sha)
	if err != nil {
		return fmt.Errorf("store: record blob: %w", err)
	}
	return nil
}

// BlobInfo 返回登记信息，用于校验 item 引用的 blob 确实属于本租户。
func (s *Store) BlobInfo(ctx context.Context, tenantID, key string) (size int64, sha string, err error) {
	err = s.db.QueryRow(ctx,
		`select bytes, sha256 from blobs where key = $1 and tenant_id = $2`,
		key, tenantID).Scan(&size, &sha)
	if errors.Is(err, errNoRows) {
		return 0, "", ErrNotFound
	}
	return size, sha, err
}

// Sweep 清理过期的 transient 条目及其密文。返回清理条数。
func (s *Store) Sweep(ctx context.Context) (int, error) {
	rows, err := s.db.Query(ctx, `
		select id, tenant_id, blob_key from items
		 where expires_at is not null and expires_at < now()
		   and state = 'transient' and deleted_at is null
		 limit 500`)
	if err != nil {
		return 0, fmt.Errorf("store: sweep scan: %w", err)
	}

	type victim struct{ id, tenant, blobKey string }
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.tenant, &v.blobKey); err != nil {
			rows.Close()
			return 0, err
		}
		victims = append(victims, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, v := range victims {
		if v.blobKey != "" {
			if err := s.blob.Delete(ctx, v.blobKey); err != nil {
				continue // 密文删不掉就先留着行，下一轮重试
			}
			_, _ = s.db.Exec(ctx, `delete from blobs where key = $1`, v.blobKey)
		}
		if _, err := s.db.Exec(ctx,
			`delete from items where id = $1 and tenant_id = $2`, v.id, v.tenant); err != nil {
			continue
		}
	}
	return len(victims), nil
}

// Audit 记一条审计。失败不阻断业务，但会留下"没记上"的事实。
func (s *Store) Audit(ctx context.Context, tenantID, actorType, actorID, action, target string) {
	_, _ = s.db.Exec(ctx,
		`insert into audit_events (tenant_id, actor_type, actor_id, action, target)
		 values ($1,$2,$3,$4,$5)`, tenantID, actorType, actorID, action, target)
}

// dek 取出并缓存租户的数据密钥。
func (s *Store) dek(ctx context.Context, tenantID string) ([]byte, error) {
	s.dekMu.RLock()
	if k, ok := s.deks[tenantID]; ok {
		s.dekMu.RUnlock()
		return k, nil
	}
	s.dekMu.RUnlock()

	var wrapped []byte
	err := s.db.QueryRow(ctx,
		`select dek_wrapped from tenants where id = $1`, tenantID).Scan(&wrapped)
	if errors.Is(err, errNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: load dek: %w", err)
	}
	key, err := envelope.Open(s.kek, wrapped, []byte("tenant|"+tenantID))
	if err != nil {
		return nil, fmt.Errorf("store: unwrap dek: %w", err)
	}
	s.dekMu.Lock()
	s.deks[tenantID] = key
	s.dekMu.Unlock()
	return key, nil
}

func itemAAD(tenantID, itemID string) []byte {
	return []byte("item|" + tenantID + "|" + itemID)
}

// scopeExpr 把 devices.scopes 统一成逗号串：
// Postgres 是 text[]，用 array_to_string；SQLite 本身就是 text。
func (s *Store) scopeExpr(col string) string {
	if s.dialect == dialectSQLite {
		return col
	}
	return "array_to_string(" + col + ", ',')"
}

func (s *Store) scopeArg(scopes []string) any {
	if s.dialect == dialectSQLite {
		return strings.Join(scopes, ",")
	}
	return scopes
}

// parseScopes 同时接受 Postgres 数组字面量 {read:self,write:self}
// 和 SQLite 的逗号串。空串返回 nil。
func parseScopes(raw string) []string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "{")
	raw = strings.TrimSuffix(raw, "}")
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(strings.TrimSpace(p), `"`)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// CreateTenant 新建一个租户（家庭成员 / 同事），返回其 handle 与首枚设备令牌。
//
// M2 的共享是"租户之间"的，所以必须有第二个租户可用；
// 这一步做成命令行的显式动作，而不是自动注册。
func (s *Store) CreateTenant(ctx context.Context, handle, deviceName string) (tenantID, token string, err error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tenantID, err = createTenantTx(ctx, tx, s.kek, handle, "")
	if err != nil {
		return "", "", err
	}

	token, err = envelope.NewToken()
	if err != nil {
		return "", "", err
	}
	if _, err := tx.Exec(ctx,
		`insert into devices (id, tenant_id, name, platform, token_hash)
		 values ($1, $2, $3, 'cli', $4)`,
		id.New(), tenantID, deviceName, envelope.HashToken(token)); err != nil {
		return "", "", fmt.Errorf("store: create tenant device: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	return tenantID, token, nil
}

// createTenantTx 在给定事务里建租户（可带初始密码）。
// 邀请接受和命令行建号共用，避免两套逻辑漂移。
func createTenantTx(ctx context.Context, tx tx, kek []byte, handle, passwordHash string) (string, error) {
	if handle == "" {
		return "", errors.New("store: handle is required")
	}
	tenantID := id.New()
	dek, err := envelope.NewKey()
	if err != nil {
		return "", err
	}
	wrapped, err := envelope.Seal(kek, dek, []byte("tenant|"+tenantID))
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx,
		`insert into tenants (id, handle, dek_wrapped, password_hash) values ($1, $2, $3, $4)`,
		tenantID, handle, wrapped, passwordHash); err != nil {
		return "", fmt.Errorf("store: create tenant: %w", err)
	}
	return tenantID, nil
}

// ---------------- 邀请 token ----------------

// newInviteToken 生成 32 字节随机 token，返回明文。
func newInviteToken() (string, error) {
	return envelope.NewToken()
}

// hashInviteToken 只存哈希：库泄漏也拿不到能用的邀请链接。
func hashInviteToken(token string) string {
	return envelope.SHA256Hex([]byte(token))
}

// EnsureOwner 保证实例至少有一个 owner。
//
// 为什么需要它：schema 里的那句中 UPDATE 跑在"建表之后、第一个租户创建之前"，
// 全新部署时表是空的，UPDATE 命中 0 行，随后 Bootstrap 插入的租户 is_owner=false，
// 结果是"没人能邀请成员、也看不到存储配置"。这里在启动时补一次，幂等。
func (s *Store) EnsureOwner(ctx context.Context) (handle string, promoted bool, err error) {
	err = s.db.QueryRow(ctx, `
		update tenants set is_owner = true
		 where id = (select id from tenants order by created_at limit 1)
		   and not exists (select 1 from tenants where is_owner)
		 returning handle`).Scan(&handle)
	if errors.Is(err, errNoRows) {
		// 已经有 owner，或者一个租户都没有。
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: ensure owner: %w", err)
	}
	return handle, true, nil
}

// SetOwner 显式指定唯一 owner（用于移交或修复）。
func (s *Store) SetOwner(ctx context.Context, handle string) error {
	var exists int
	if err := s.db.QueryRow(ctx,
		`select count(*) from tenants where handle = $1`, handle).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `update tenants set is_owner = (handle = $1)`, handle); err != nil {
		return fmt.Errorf("store: set owner: %w", err)
	}
	return tx.Commit(ctx)
}
