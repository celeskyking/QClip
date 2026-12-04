package summarize

import (
	"strings"
	"testing"
)

func TestSummarizeOneLineAndOverview(t *testing.T) {
	body := "OpenViking 是一个面向 Agent 的上下文数据库。它用文件系统组织资源、记忆和技能。OpenViking 支持分层摘要与按需读取。"
	r := Summarize("上下文数据库调研", body)

	if r.OneLine == "" || len([]rune(r.OneLine)) > 80 {
		t.Fatalf("one line invalid: %q", r.OneLine)
	}
	if !strings.HasPrefix(r.OneLine, "上下文数据库调研") {
		t.Fatalf("one line should start with title: %q", r.OneLine)
	}
	if len([]rune(r.Overview)) > 200 {
		t.Fatalf("overview too long: %d", len([]rune(r.Overview)))
	}
	if !strings.Contains(r.Overview, "关键词：") {
		t.Fatalf("overview should carry keywords: %q", r.Overview)
	}
}

func TestSummarizeFallsBackToBody(t *testing.T) {
	r := Summarize("", "第一句内容是重点。第二句补充说明。")
	if !strings.HasPrefix(r.OneLine, "第一句内容是重点") {
		t.Fatalf("expected first sentence, got %q", r.OneLine)
	}
}

func TestSummarizeEmpty(t *testing.T) {
	r := Summarize("", "")
	if r.OneLine != "" || r.Overview != "" {
		t.Fatalf("empty input should produce empty summary: %+v", r)
	}
}

func TestClip(t *testing.T) {
	long := strings.Repeat("字", 300)
	if got := clip(long, 10); len([]rune(got)) != 11 {
		t.Fatalf("clip length = %d, want 11 (10 + ellipsis)", len([]rune(got)))
	}
}
