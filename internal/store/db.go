package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "modernc.org/sqlite"
)

// 存储层同时支持 Postgres 与 SQLite。
//
// 两者共用同一套 SQL 和高层方法，只在少数方言差异处分支：
//   - 占位符：Postgres 用 $1，SQLite 用 ?（sqliteDB 在绑定前重写）
//   - 时间函数：SQLite 没有 now()，重写成 strftime(...)，并用 UTC 绑定参数
//   - 检索：Postgres 用 GIN + to_tsvector；SQLite 小规模直接在 Go 里过滤
//   - scopes：Postgres 是 text[]，SQLite 是逗号串
//
// 这样做的代价是 SQLite 的检索是 O(n)，但个人使用规模下足够；
// 换来的是两个后端共用一套业务逻辑，不会出现两套行为漂移。

type dialect int

const (
	dialectPostgres dialect = iota
	dialectSQLite
)

type result interface {
	RowsAffected() int64
}

type row interface {
	Scan(dest ...any) error
}

type rows interface {
	Next() bool
	Scan(dest ...any) error
	Close() error
	Err() error
}

type tx interface {
	Exec(ctx context.Context, query string, args ...any) (result, error)
	Query(ctx context.Context, query string, args ...any) (rows, error)
	QueryRow(ctx context.Context, query string, args ...any) row
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

type db interface {
	Exec(ctx context.Context, query string, args ...any) (result, error)
	Query(ctx context.Context, query string, args ...any) (rows, error)
	QueryRow(ctx context.Context, query string, args ...any) row
	Begin(ctx context.Context) (tx, error)
	Ping(ctx context.Context) error
	Close()
}

// errNoRows 是 database/sql 的哨兵；pgx 与 modernc/sqlite 都实现了它。
var errNoRows = sql.ErrNoRows

// ---------------- Postgres ----------------

type pgDB struct{ pool *pgxpool.Pool }

type pgResult struct{ tag pgconn.CommandTag }

func (r pgResult) RowsAffected() int64 { return r.tag.RowsAffected() }

type pgRow struct{ pgx.Row }

func (r pgRow) Scan(dest ...any) error { return r.Row.Scan(dest...) }

type pgRows struct{ pgx.Rows }

func (r pgRows) Close() error {
	r.Rows.Close()
	return nil
}

type pgTx struct{ pgx.Tx }

func (t pgTx) Exec(ctx context.Context, query string, args ...any) (result, error) {
	tag, err := t.Tx.Exec(ctx, query, args...)
	return pgResult{tag}, err
}

func (t pgTx) Query(ctx context.Context, query string, args ...any) (rows, error) {
	r, err := t.Tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgRows{r}, nil
}

func (t pgTx) QueryRow(ctx context.Context, query string, args ...any) row {
	return pgRow{t.Tx.QueryRow(ctx, query, args...)}
}

func (t pgTx) Commit(ctx context.Context) error   { return t.Tx.Commit(ctx) }
func (t pgTx) Rollback(ctx context.Context) error { return t.Tx.Rollback(ctx) }

func (p *pgDB) Exec(ctx context.Context, query string, args ...any) (result, error) {
	tag, err := p.pool.Exec(ctx, query, args...)
	return pgResult{tag}, err
}

func (p *pgDB) Query(ctx context.Context, query string, args ...any) (rows, error) {
	r, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgRows{r}, nil
}

func (p *pgDB) QueryRow(ctx context.Context, query string, args ...any) row {
	return pgRow{p.pool.QueryRow(ctx, query, args...)}
}

func (p *pgDB) Begin(ctx context.Context) (tx, error) {
	t, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return pgTx{t}, nil
}

func (p *pgDB) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }
func (p *pgDB) Close()                         { p.pool.Close() }

// ---------------- SQLite ----------------

type sqliteDB struct{ db *sql.DB }

type sqliteResult struct{ res sql.Result }

func (r sqliteResult) RowsAffected() int64 {
	n, _ := r.res.RowsAffected()
	return n
}

type sqliteRow struct{ *sql.Row }

type sqliteRows struct{ *sql.Rows }

func (r sqliteRows) Close() error { return r.Rows.Close() }

type sqliteTx struct{ tx *sql.Tx }

func (t *sqliteTx) Exec(ctx context.Context, query string, args ...any) (result, error) {
	q, a, err := rebindSQLite(query, args)
	if err != nil {
		return nil, err
	}
	res, err := t.tx.ExecContext(ctx, q, a...)
	return sqliteResult{res}, err
}

func (t *sqliteTx) Query(ctx context.Context, query string, args ...any) (rows, error) {
	q, a, err := rebindSQLite(query, args)
	if err != nil {
		return nil, err
	}
	r, err := t.tx.QueryContext(ctx, q, a...)
	if err != nil {
		return nil, err
	}
	return sqliteRows{r}, nil
}

func (t *sqliteTx) QueryRow(ctx context.Context, query string, args ...any) row {
	q, a, err := rebindSQLite(query, args)
	if err != nil {
		return errRow{err}
	}
	return sqliteRow{t.tx.QueryRowContext(ctx, q, a...)}
}

func (t *sqliteTx) Commit(_ context.Context) error   { return t.tx.Commit() }
func (t *sqliteTx) Rollback(_ context.Context) error { return t.tx.Rollback() }

type errRow struct{ err error }

func (e errRow) Scan(...any) error { return e.err }

func (s *sqliteDB) Exec(ctx context.Context, query string, args ...any) (result, error) {
	q, a, err := rebindSQLite(query, args)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, q, a...)
	return sqliteResult{res}, err
}

func (s *sqliteDB) Query(ctx context.Context, query string, args ...any) (rows, error) {
	q, a, err := rebindSQLite(query, args)
	if err != nil {
		return nil, err
	}
	r, err := s.db.QueryContext(ctx, q, a...)
	if err != nil {
		return nil, err
	}
	return sqliteRows{r}, nil
}

func (s *sqliteDB) QueryRow(ctx context.Context, query string, args ...any) row {
	q, a, err := rebindSQLite(query, args)
	if err != nil {
		return errRow{err}
	}
	return sqliteRow{s.db.QueryRowContext(ctx, q, a...)}
}

func (s *sqliteDB) Begin(ctx context.Context) (tx, error) {
	t, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &sqliteTx{t}, nil
}

func (s *sqliteDB) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *sqliteDB) Close()                         { _ = s.db.Close() }

// sqliteNow 与 Go 写入 time.Time 的格式保持一致（UTC、带小数秒和 +00:00），
// 这样 now() 的比较不会因为时区/格式差异出错。
const sqliteNow = "(strftime('%Y-%m-%d %H:%M:%f+00:00','now'))"

func rebindSQLite(query string, args []any) (string, []any, error) {
	query = strings.ReplaceAll(query, "now()", sqliteNow)

	var b strings.Builder
	out := make([]any, 0, len(args))
	for i := 0; i < len(query); {
		if query[i] == '$' && i+1 < len(query) && query[i+1] >= '0' && query[i+1] <= '9' {
			j := i + 1
			for j < len(query) && query[j] >= '0' && query[j] <= '9' {
				j++
			}
			n, _ := strconv.Atoi(query[i+1 : j])
			if n < 1 || n > len(args) {
				return "", nil, fmt.Errorf("store: sqlite placeholder $%d out of range (args=%d)", n, len(args))
			}
			b.WriteByte('?')
			out = append(out, normalizeArg(args[n-1]))
			i = j
			continue
		}
		b.WriteByte(query[i])
		i++
	}
	return b.String(), out, nil
}

func normalizeArg(a any) any {
	switch v := a.(type) {
	case time.Time:
		return v.UTC()
	case *time.Time:
		if v == nil {
			return nil
		}
		return v.UTC()
	case []string:
		// 只有 devices.scopes 用切片；SQLite 存成逗号串。
		return strings.Join(v, ",")
	}
	return a
}

// ---------------- 时间扫描 ----------------

// nullTime 兼容：
//   - Postgres 的 timestamptz（time.Time）
//   - SQLite 的 TIMESTAMP 列（time.Time）
//   - SQLite 的 max(timestamp) 聚合（string）
type nullTime struct {
	Time  time.Time
	Valid bool
}

func (n *nullTime) Scan(v any) error {
	if v == nil {
		n.Time, n.Valid = time.Time{}, false
		return nil
	}
	switch x := v.(type) {
	case time.Time:
		n.Time, n.Valid = x, true
		return nil
	case string:
		return n.parse(x)
	case []byte:
		return n.parse(string(x))
	default:
		return fmt.Errorf("store: cannot scan %T into time", v)
	}
}

func (n *nullTime) parse(s string) error {
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999-07",
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05.999999999 -07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			n.Time, n.Valid = t, true
			return nil
		}
	}
	return fmt.Errorf("store: cannot parse time %q", s)
}

// ---------------- 打开 SQLite ----------------

func openSQLite(path string) (*sql.DB, error) {
	path = strings.TrimPrefix(path, "sqlite://")
	if path == "" {
		return nil, fmt.Errorf("store: empty sqlite path")
	}

	var dsn string
	switch {
	case path == ":memory:":
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(1)"
	case strings.HasPrefix(path, "file:"):
		dsn = path
		if !strings.Contains(dsn, "?") {
			dsn += "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
		}
	default:
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("store: mkdir sqlite dir: %w", err)
			}
		}
		dsn = "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	// SQLite 只有一个写者；单连接可以避免 "database is locked"。
	// 个人使用规模下这点并发损失可以接受。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: sqlite pragma: %w", err)
	}
	return db, nil
}
