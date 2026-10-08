package forward

import (
	"bytes"
	"testing"
)

func TestJoinUpstreamUsesPathRelativeToV1(t *testing.T) {
	got := joinUpstream("http://up.example/v1", "/v1/chat/completions")
	if got != "http://up.example/v1/chat/completions" {
		t.Fatalf("got %s", got)
	}
	got = joinUpstream("http://up.example/v1/", "/v1/chat/completions")
	if got != "http://up.example/v1/chat/completions" {
		t.Fatalf("trailing slash: %s", got)
	}
	if joinUpstream("http://up.example/v1", "/v1/chat/completions") == "http://up.example/v1/v1/chat/completions" {
		t.Fatal("must not append the full /v1 path onto base_url")
	}
	got = joinUpstream("http://up.example/v1", "/v1/embeddings")
	if got != "http://up.example/v1/embeddings" {
		t.Fatalf("suffix should follow client path, got %s", got)
	}
}

func TestJoinUpstreamKeepsFullChatEndpoint(t *testing.T) {
	const want = "https://open.bigmodel.cn/api/paas/v4/chat/completions"
	for _, base := range []string{want, want + "/"} {
		got := joinUpstream(base, "/v1/chat/completions")
		if got != want {
			t.Fatalf("base %s joined to %s", base, got)
		}
	}
	got := joinUpstream("https://dashscope.example/compatible-mode/v1", "/v1/chat/completions")
	if got != "https://dashscope.example/compatible-mode/v1/chat/completions" {
		t.Fatalf("version prefix: %s", got)
	}
	got = joinUpstream("http://up.example/v1/", "/v1/embeddings")
	if got != "http://up.example/v1/embeddings" {
		t.Fatalf("embeddings: %s", got)
	}
}

func TestPrepareUpstreamBodyAsksStreamForUsage(t *testing.T) {
	raw := []byte(`{"model":"demo","stream":true,"messages":[]}`)
	got := prepareUpstreamBody(raw, "/v1/chat/completions", "upstream-demo")
	if !bytes.Contains(got, []byte(`"include_usage":true`)) || !bytes.Contains(got, []byte(`"upstream-demo"`)) {
		t.Fatalf("%s", got)
	}
	again := prepareUpstreamBody(got, "/v1/chat/completions", "upstream-demo")
	if string(again) != string(got) {
		t.Fatalf("second pass changed body: %s", again)
	}
	embed := prepareUpstreamBody([]byte(`{"model":"emb","stream":true}`), "/v1/embeddings", "")
	if bytes.Contains(embed, []byte("include_usage")) {
		t.Fatalf("embeddings must keep the client body, got %s", embed)
	}
}

func TestCaptureKeepsStreamTail(t *testing.T) {
	buf := &limitedBuffer{limit: 128}
	head := bytes.Repeat([]byte("x"), 400)
	_, _ = buf.Write(append([]byte("data: {\"choices\":[{\"delta\":{\"content\":\""), append(head, []byte("\"}}]}\n\n")...)...))
	_, _ = buf.Write([]byte("data: {\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}\n\n"))
	got := buf.bytes()
	if len(got) > 128 || !bytes.Contains(got, []byte(`"prompt_tokens":3`)) {
		t.Fatalf("tail lost usage len=%d body=%s", len(got), got)
	}
}
