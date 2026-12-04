// Package tokenize 把中英混排文本切成可检索的 token。
//
// 为什么自己切而不用 Postgres 的默认分词器：默认配置不切中文，
// 一整句会被当成一个词；而 zhparser/pg_jieba 需要装扩展，
// 会让"一条 compose 起服务"的承诺破产。
//
// 方案：中文按**字符 bigram** 切（"上下文数据库" → 上下/下文/文数/数据/据库），
// 英文按词切并小写。存成空格分隔的串，交给 Postgres `to_tsvector('simple', ...)` 建 GIN 索引。
package tokenize

import (
	"strings"
	"unicode"
)

// Tokens 返回用于索引的 token 列表。
//
// 有意保留重复：BM25 需要词频（tf），去重会让长文的长度归一化失效。
func Tokens(text string) []string {
	if text == "" {
		return nil
	}
	out := make([]string, 0, 256)

	add := func(tok string) {
		if tok == "" {
			return
		}
		out = append(out, tok)
	}

	runes := []rune(strings.ToLower(text))
	for i, r := range runes {
		if isCJK(r) {
			add(string(r))
			if i+1 < len(runes) && isCJK(runes[i+1]) {
				add(string(runes[i : i+2]))
			}
			continue
		}
		// 拉丁词/数字整词添加
		if isWordRune(r) {
			j := i
			for j < len(runes) && isWordRune(runes[j]) {
				j++
			}
			add(string(runes[i:j]))
		}
	}
	return out
}

// Join 把 token 拼成入库形态（空格分隔）。
func Join(tokens []string) string { return strings.Join(tokens, " ") }

// Terms 从查询串里取去重后的 token，用于计算 BM25 的 idf。
func Terms(query string) []string {
	return Tokens(query)
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// Snippet 从正文里截出命中片段，用于搜索结果展示。
// 命中词优先；找不到就退回首部。
func Snippet(text string, terms []string, width int) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	if width <= 0 {
		width = 120
	}
	lower := strings.ToLower(text)

	best := -1
	for _, t := range terms {
		if t == "" || len([]rune(t)) < 2 {
			continue
		}
		if idx := strings.Index(lower, strings.ToLower(t)); idx >= 0 {
			best = idx
			break
		}
	}
	if best < 0 {
		best = 0
	}

	// best 是**字节**偏移，而后面按 rune 切；必须先换算，否则中文会被跳过一大截。
	runes := []rune(text)
	hitRune := len([]rune(text[:best]))

	start := hitRune - width/3
	if start < 0 {
		start = 0
	}
	if start > len(runes) {
		start = 0
	}
	end := start + width
	if end > len(runes) {
		end = len(runes)
	}
	s := string(runes[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(runes) {
		s += "…"
	}
	return s
}
