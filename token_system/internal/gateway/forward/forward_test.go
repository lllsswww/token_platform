package forward

import "testing"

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
