// Package summarize 生成"沉降摘要"。
//
// 现阶段是本地抽取式：不调模型、确定性、毫秒级。它做两件事——
//   - 一句话（≤80 字）：列表/卡片上给人看；
//   - 概览（≤200 字）：条目详情与 agent 读取时先看这个，避免直接读全文。
//
// 接口留好了，换成百炼/方舟的小模型只要替换 Summarize 的实现。
package summarize

import (
	"strings"
	"unicode"
)

// Result 是两档摘要。
type Result struct {
	OneLine  string // ≤80 字
	Overview string // ≤200 字
}

// Summarize 从标题与正文里抽摘要。
func Summarize(title, body string) Result {
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)

	one := title
	if one == "" {
		one = firstSentence(body, 80)
	}
	one = clip(one, 80)

	// 概览 = 标题 + 正文前几句 + 关键词，控制在 200 字内。
	var parts []string
	if title != "" {
		parts = append(parts, title)
	}
	if s := firstSentences(body, 2, 140); s != "" {
		parts = append(parts, s)
	}
	if k := keywords(title+" "+body, 5); len(k) > 0 {
		parts = append(parts, "关键词："+strings.Join(k, "、"))
	}
	overview := clip(strings.Join(parts, "\n"), 200)

	return Result{OneLine: one, Overview: overview}
}

// firstSentence 取正文第一句（按中英文句读切）。
func firstSentence(s string, max int) string {
	return firstSentences(s, 1, max)
}

func firstSentences(s string, n, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var out []rune
	sentences := 0
	for _, r := range runes {
		out = append(out, r)
		if r == '。' || r == '！' || r == '？' || r == '!' || r == '?' || r == '.' && len(out) > 1 {
			sentences++
			if sentences >= n || len(out) >= max {
				break
			}
		}
		if len(out) >= max {
			break
		}
	}
	return clip(string(out), max)
}

// keywords 用字符 bigram 频次做一个很轻的关键词提取。
// 不追求准确率，追求"可读且稳定"，够用来给 agent 一个入口。
func keywords(text string, n int) []string {
	stop := map[string]bool{
		"我们": true, "这个": true, "那个": true, "可以": true, "就是": true,
		"不是": true, "一个": true, "什么": true, "因为": true, "所以": true,
		"the": true, "and": true, "for": true, "with": true, "that": true,
	}

	runes := []rune(strings.ToLower(text))
	counts := map[string]int{}
	for i := 0; i+1 < len(runes); i++ {
		a, b := runes[i], runes[i+1]
		if unicode.IsSpace(a) || unicode.IsPunct(a) || unicode.IsSpace(b) || unicode.IsPunct(b) {
			continue
		}
		gram := string([]rune{a, b})
		if stop[gram] {
			continue
		}
		counts[gram]++
	}

	type kv struct {
		k string
		n int
	}
	var list []kv
	for k, v := range counts {
		if v >= 2 {
			list = append(list, kv{k, v})
		}
	}
	// 频次降序；相同频次按字典序，保证结果稳定。
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].n > list[i].n || (list[j].n == list[i].n && list[j].k < list[i].k) {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	out := make([]string, 0, n)
	for _, item := range list {
		out = append(out, item.k)
		if len(out) >= n {
			break
		}
	}
	return out
}

func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
