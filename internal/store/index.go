package store

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/model"
	"github.com/sky/cloud-clipdaboard/internal/summarize"
	"github.com/sky/cloud-clipdaboard/internal/tokenize"
)

// 检索方案：BM25（Okapi），在 Postgres 上落地。
//
// 分工：
//   - 分词在 Go 里做（中文 bigram + 英文整词），因为 Postgres 默认不切中文，
//     而 zhparser/pg_jieba 会让"一条 compose 起服务"的承诺破产；
//   - 倒排与候选召回交给 Postgres 的 GIN 索引（`to_tsvector('simple', ...)`）；
//   - 打分在 Go 里算，保留真正的 BM25 而不是 PG 的 cover-density 启发式。

const (
	// 超过这个大小的文件不索引正文，只索引标题与元数据。
	maxIndexBytes = 1 << 20
	bm25K1        = 1.2
	bm25B         = 0.75
	maxQueryTerms = 12
	maxScanDocs   = 500
)

// EnqueueIndex 异步补索引（分词 + 摘要）。
//
// 不放在请求里同步做：大文本解密、分词、摘要都不该拖慢"复制后立刻入库"。
func (s *Store) EnqueueIndex(tenantID, itemID string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = s.IndexItem(ctx, tenantID, itemID)
	}()
}

// IndexItem 生成检索用 token 与摘要并写回。
func (s *Store) IndexItem(ctx context.Context, tenantID, itemID string) error {
	it, err := s.GetItem(ctx, tenantID, itemID)
	if err != nil {
		return err
	}
	// 标记为"不给 agent 看"的内容不建索引：
	// 分词结果本身就是内容的部分复现，索引它等于绕过标记。
	if it.Sensitivity == string(model.SensitivityNoAgent) {
		return nil
	}

	plain := s.indexableText(ctx, it)
	text := it.Title
	if len(plain) > 0 {
		text += "\n" + string(plain)
	}
	text = clipRunes(text, 200_000)
	if strings.TrimSpace(text) == "" {
		return nil
	}

	tokens := tokenize.Tokens(text)
	if len(tokens) == 0 {
		return nil
	}
	sum := summarize.Summarize(it.Title, string(plain))

	_, err = s.db.Exec(ctx, `
		update items set search_tokens = $1, token_count = $2, summary = $3, summary_at = now()
		 where id = $4 and tenant_id = $5`,
		tokenize.Join(tokens), len(tokens), sum.Overview, itemID, tenantID)
	if err != nil {
		return fmt.Errorf("store: save index: %w", err)
	}
	return nil
}

func (s *Store) indexableText(ctx context.Context, it model.Item) []byte {
	if len(it.ContentCT) == 0 && it.BlobKey == "" {
		return nil
	}
	if it.Bytes > maxIndexBytes {
		return nil
	}
	plain, err := s.decryptItem(ctx, it)
	if err != nil {
		return nil
	}
	return plain
}

// ---------------- BM25 检索 ----------------

// SearchHit 是一条检索结果。
type SearchHit struct {
	Item    model.Item `json:"item"`
	Score   float64    `json:"score"`
	Match   string     `json:"match"` // keyword（保留字段，向量方案已下掉）
	Snippet string     `json:"snippet,omitempty"`
}

// Search 用 BM25 对标题 + 正文分词做检索。
func (s *Store) Search(ctx context.Context, tenantID, query string, limit int) ([]SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}

	terms := dedupeTerms(tokenize.Terms(query))
	if len(terms) == 0 {
		return nil, nil
	}
	if len(terms) > maxQueryTerms {
		terms = terms[:maxQueryTerms]
	}

	// SQLite 没有 to_tsvector/GIN；个人使用规模下直接在 Go 里过滤所有已索引条目。
	// 这是有意的取舍：不引入 FTS5 的表/触发器/重建逻辑，换取实现简单。
	if s.dialect == dialectSQLite {
		return s.searchSQLite(ctx, tenantID, terms, limit)
	}

	filter := `tenant_id = $1 and deleted_at is null
	           and sensitivity <> 'no_agent'
	           and (expires_at is null or expires_at > now())
	           and search_tokens <> ''`

	// 语料统计：N 与平均文档长度。
	var (
		totalDocs int
		avgdl     float64
	)
	if err := s.db.QueryRow(ctx, `
		select count(*), coalesce(avg(nullif(token_count, 0)), 1)
		  from items where `+filter, tenantID).Scan(&totalDocs, &avgdl); err != nil {
		return nil, fmt.Errorf("store: bm25 stats: %w", err)
	}
	if totalDocs == 0 {
		return nil, nil
	}

	// 候选集：任一 token 命中即可（OR），打分交给 BM25。
	tsquery := strings.Join(quoteTSAll(terms), " | ")
	rows, err := s.db.Query(ctx, `
		select `+itemCols+`, search_tokens, token_count
		  from items
		 where `+filter+`
		   and to_tsvector('simple', search_tokens) @@ to_tsquery('simple', $2)
		 order by captured_at desc
		 limit $3`, tenantID, tsquery, maxScanDocs)
	if err != nil {
		return nil, fmt.Errorf("store: bm25 candidates: %w", err)
	}

	type doc struct {
		item   model.Item
		tokens []string
		dl     int
	}
	var docs []doc
	for rows.Next() {
		var (
			it  model.Item
			raw string
			dl  int
		)
		it, err := scanItem(rows, &raw, &dl)
		if err != nil {
			rows.Close()
			return nil, err
		}
		docs = append(docs, doc{item: it, tokens: strings.Fields(raw), dl: dl})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 每个查询词的文档频率（df）：单独计数，走同一个 GIN 索引。
	df := make(map[string]int, len(terms))
	for _, term := range terms {
		var c int
		if err := s.db.QueryRow(ctx, `
			select count(*) from items
			 where `+filter+` and to_tsvector('simple', search_tokens) @@ to_tsquery('simple', $2)`,
			tenantID, quoteTS(term)).Scan(&c); err != nil {
			return nil, fmt.Errorf("store: bm25 df: %w", err)
		}
		df[term] = c
	}

	hits := make([]SearchHit, 0, len(docs))
	for _, d := range docs {
		tf := make(map[string]int, len(terms))
		for _, tok := range d.tokens {
			tf[tok]++
		}
		score := 0.0
		for _, term := range terms {
			f := float64(tf[term])
			if f == 0 {
				continue
			}
			n := float64(df[term])
			idf := math.Log(1 + (float64(totalDocs)-n+0.5)/(n+0.5))
			denom := f + bm25K1*(1-bm25B+bm25B*float64(d.dl)/avgdl)
			score += idf * f * (bm25K1 + 1) / denom
		}
		if score <= 0 {
			continue
		}

		snippet := tokenize.Snippet(d.item.Summary, terms, 120)
		if snippet == "" {
			snippet = d.item.Title
		}
		hits = append(hits, SearchHit{Item: d.item, Score: score, Match: "keyword", Snippet: snippet})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].Item.CapturedAt.After(hits[j].Item.CapturedAt)
		}
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// searchSQLite 是小规模后端的检索实现。
//
// 把该租户所有已索引条目读出来，在内存里算 df / BM25。
// 个人使用（几千到几万条）足够；如果以后 SQLite 上到十万级，
// 再换成 FTS5 或物化倒排表。
func (s *Store) searchSQLite(ctx context.Context, tenantID string, terms []string, limit int) ([]SearchHit, error) {
	rows, err := s.db.Query(ctx, `
		select `+itemCols+`, search_tokens, token_count
		  from items
		 where tenant_id = $1 and deleted_at is null
		   and sensitivity <> 'no_agent'
		   and (expires_at is null or expires_at > now())
		   and search_tokens <> ''
		 order by captured_at desc`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: sqlite search: %w", err)
	}
	defer rows.Close()

	type doc struct {
		item   model.Item
		tokens map[string]int
		dl     int
	}
	var (
		docs      []doc
		totalDocs int
		sumDL     int
		df        = make(map[string]int, len(terms))
	)
	for rows.Next() {
		var (
			it  model.Item
			raw string
			dl  int
		)
		it, err := scanItem(rows, &raw, &dl)
		if err != nil {
			return nil, err
		}
		tf := make(map[string]int)
		for _, tok := range strings.Fields(raw) {
			tf[tok]++
		}
		docs = append(docs, doc{item: it, tokens: tf, dl: dl})
		totalDocs++
		sumDL += dl
		for _, term := range terms {
			if tf[term] > 0 {
				df[term]++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if totalDocs == 0 {
		return nil, nil
	}
	avgdl := float64(sumDL) / float64(totalDocs)
	if avgdl <= 0 {
		avgdl = 1
	}

	hits := make([]SearchHit, 0, len(docs))
	for _, d := range docs {
		score := 0.0
		for _, term := range terms {
			f := float64(d.tokens[term])
			if f == 0 {
				continue
			}
			n := float64(df[term])
			idf := math.Log(1 + (float64(totalDocs)-n+0.5)/(n+0.5))
			denom := f + bm25K1*(1-bm25B+bm25B*float64(d.dl)/avgdl)
			score += idf * f * (bm25K1 + 1) / denom
		}
		if score <= 0 {
			continue
		}
		snippet := tokenize.Snippet(d.item.Summary, terms, 120)
		if snippet == "" {
			snippet = d.item.Title
		}
		hits = append(hits, SearchHit{Item: d.item, Score: score, Match: "keyword", Snippet: snippet})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].Item.CapturedAt.After(hits[j].Item.CapturedAt)
		}
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// ReindexPending 给存量数据补索引（换了分词方案、或功能上线前的数据）。
func (s *Store) ReindexPending(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
		select tenant_id, id from items
		 where search_tokens = '' and deleted_at is null
		 order by captured_at desc
		 limit $1`, limit)
	if err != nil {
		return 0, fmt.Errorf("store: pending index: %w", err)
	}
	type pair struct{ tenantID, itemID string }
	var pending []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.tenantID, &p.itemID); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, p)
	}
	rows.Close()

	done := 0
	for _, p := range pending {
		if err := s.IndexItem(ctx, p.tenantID, p.itemID); err != nil {
			continue
		}
		done++
	}
	return done, nil
}

// ---------------- 工具 ----------------

func dedupeTerms(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, t := range in {
		if len([]rune(t)) < 1 {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

// quoteTS 把 token 变成 tsquery 里的字面量，避免 - / _ 被当成运算符。
func quoteTS(term string) string {
	if term == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(term, "'", "''") + "'"
}

func quoteTSAll(terms []string) []string {
	out := make([]string, len(terms))
	for i, t := range terms {
		out[i] = quoteTS(t)
	}
	return out
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
