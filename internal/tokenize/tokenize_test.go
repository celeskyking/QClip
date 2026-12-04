package tokenize

import (
	"strings"
	"testing"
)

func TestChineseBigrams(t *testing.T) {
	toks := Tokens("上下文数据库")
	joined := strings.Join(toks, " ")
	for _, want := range []string{"上", "上下", "下文", "文数", "数据", "据库"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing token %q in %q", want, joined)
		}
	}
}

func TestLatinWord(t *testing.T) {
	joined := strings.Join(Tokens("OpenViking 是 Agent 的 DB"), " ")
	for _, want := range []string{"openviking", "agent", "db"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %q", want, joined)
		}
	}
}

func TestTokensStableAndKeepFrequency(t *testing.T) {
	a := Tokens("测试 测试 测试")
	b := Tokens("测试 测试 测试")
	if strings.Join(a, " ") != strings.Join(b, " ") {
		t.Fatal("tokenization must be deterministic")
	}
	count := 0
	for _, tok := range a {
		if tok == "测试" {
			count++
		}
	}
	// 保留词频：3 次出现应得到 3 份 token（BM25 需要 tf）。
	if count != 3 {
		t.Fatalf("expected frequency kept, got %d (%v)", count, a)
	}
}

func TestSnippetPrefersHit(t *testing.T) {
	body := strings.Repeat("无关内容。", 40) + "这里出现了文件系统这个词。" + strings.Repeat("尾巴。", 40)
	s := Snippet(body, []string{"文件系统"}, 30)
	if !strings.Contains(s, "文件系统") {
		t.Fatalf("snippet should include the hit: %q", s)
	}
}

func TestSnippetEmpty(t *testing.T) {
	if Snippet("", []string{"x"}, 80) != "" {
		t.Fatal("empty body should yield empty snippet")
	}
}
