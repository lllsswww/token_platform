package main

import (
	"os"
	"strings"
	"testing"
)

func TestQuotaNoticeHasNoFeishuCall(t *testing.T) {
	raw, err := os.ReadFile("quota_notice.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "feishu") {
		t.Fatal("gateway quota path must not call feishu")
	}
	mainRaw, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(mainRaw)
	if strings.Contains(body, "http.Post") || strings.Contains(strings.ToLower(body), "feishu") {
		t.Fatal("gateway main must not post to a chat channel")
	}
}
