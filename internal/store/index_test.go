package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

func putTextItem(t *testing.T, st *Store, tenantID, title, body string, opts ...func(*CreateItemInput)) string {
	t.Helper()
	itemID := id.New()
	cek, err := envelope.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := envelope.Seal(cek, []byte(body), []byte(itemID))
	if err != nil {
		t.Fatal(err)
	}
	in := CreateItemInput{
		ID: itemID, Kind: "text", Title: title, Mime: "text/plain",
		Bytes: int64(len(ct)), Sha256: envelope.SHA256Hex(ct),
		ContentCT: ct, CEK: cek, TTL: 7 * 24 * time.Hour,
	}
	for _, opt := range opts {
		opt(&in)
	}
	if _, err := st.CreateItem(context.Background(), tenantID, in); err != nil {
		t.Fatal(err)
	}
	return itemID
}

// 中文正文里的词，标题里没有，也要能搜到（靠 bigram 分词，不是靠 LIKE）。
func TestBM25FindsChineseBodyMatch(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	target := putTextItem(t, st, tenantID, "项目笔记", "OpenViking 用文件系统组织上下文，写入时生成分层摘要。")
	other := putTextItem(t, st, tenantID, "周末计划", "去爬山，顺便拍几张照片。")
	for _, id := range []string{target, other} {
		if err := st.IndexItem(ctx, tenantID, id); err != nil {
			t.Fatal(err)
		}
	}

	hits, err := st.Search(ctx, tenantID, "文件系统", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].Item.ID != target {
		t.Fatalf("expected target first, got %+v", hits)
	}
	if hits[0].Snippet == "" {
		t.Fatal("hit should carry a snippet")
	}
	if !strings.Contains(hits[0].Snippet, "文件系统") {
		t.Fatalf("snippet should contain the term: %q", hits[0].Snippet)
	}
}

// BM25 的核心：词频与稀有度要影响排序。
func TestBM25RanksByFrequency(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	hot := putTextItem(t, st, tenantID, "高频文档",
		"上下文数据库 上下文数据库 上下文数据库 上下文数据库")
	cold := putTextItem(t, st, tenantID, "低频文档", "这里只提了一次上下文数据库。")
	for _, id := range []string{hot, cold} {
		if err := st.IndexItem(ctx, tenantID, id); err != nil {
			t.Fatal(err)
		}
	}

	hits, err := st.Search(ctx, tenantID, "上下文数据库", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) < 2 {
		t.Fatalf("expected two hits, got %d", len(hits))
	}
	if hits[0].Item.ID != hot {
		t.Fatalf("higher term-frequency doc should rank first, got %q", hits[0].Item.Title)
	}
	if hits[0].Score <= hits[1].Score {
		t.Fatalf("scores should differ: %.4f vs %.4f", hits[0].Score, hits[1].Score)
	}
}

// 不给 agent 看的内容、已过期的内容都不能被搜到。
func TestSearchExcludesNoAgentAndExpired(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	hidden := putTextItem(t, st, tenantID, "验证码", "敏感内容 123456", func(in *CreateItemInput) {
		in.Sensitivity = string(model.SensitivityNoAgent)
	})
	expired := putTextItem(t, st, tenantID, "过期内容", "过期的话题也要被排除")
	_, _ = st.db.Exec(ctx, `update items set expires_at = $1 where id = $2`, time.Now().Add(-time.Hour), expired)

	for _, id := range []string{hidden, expired} {
		if err := st.IndexItem(ctx, tenantID, id); err != nil {
			t.Fatal(err)
		}
	}

	for _, q := range []string{"敏感内容", "过期"} {
		hits, err := st.Search(ctx, tenantID, q, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.Item.ID == hidden || h.Item.ID == expired {
				t.Fatalf("hidden/expired item leaked into results for %q", q)
			}
		}
	}
}

// 空查询与无匹配不应报错。
func TestSearchEdgeCases(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	if hits, err := st.Search(ctx, tenantID, "   ", 10); err != nil || hits != nil {
		t.Fatalf("blank query should return empty, got %v %v", hits, err)
	}
	if hits, err := st.Search(ctx, tenantID, "不存在的词", 10); err != nil || len(hits) != 0 {
		t.Fatalf("no-match should be empty, got %v %v", hits, err)
	}
}
