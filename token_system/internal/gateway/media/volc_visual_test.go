package media

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRatioSize(t *testing.T) {
	w, h, ok := RatioSize("3:2")
	if !ok || w != 2496 || h != 1664 {
		t.Fatalf("%d %d %v", w, h, ok)
	}
	if _, _, ok := RatioSize("2:1"); ok {
		t.Fatal("unknown ratio")
	}
}

func TestGenerateImageSuccess(t *testing.T) {
	var actions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actions = append(actions, r.URL.Query().Get("Action"))
		if !strings.HasPrefix(r.Header.Get("Authorization"), "HMAC-SHA256 Credential=AKLTtest/") {
			t.Errorf("auth %s", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		var obj map[string]any
		_ = json.Unmarshal(body, &obj)
		if r.URL.Query().Get("Action") == volcSubmit {
			if obj["req_key"] != jimengKey || obj["force_single"] != true || obj["width"] != float64(2496) {
				t.Fatalf("submit %#v", obj)
			}
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"t1"},"message":"Success"}`))
			return
		}
		raw, _ := obj["req_json"].(string)
		if !strings.Contains(raw, `"return_url":true`) {
			t.Fatalf("req_json %s", raw)
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["https://cdn.example/a"],"binary_data_base64":null},"message":"Success"}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()
	got, err := GenerateImage(context.Background(), srv.Client(), srv.URL, "AKLTtest\nsecret", ImageInput{
		Prompt: "雨后", N: 1, Width: 2496, Height: 1664,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "https://cdn.example/a" {
		t.Fatalf("%v", got)
	}
	if len(actions) != 2 || actions[0] != volcSubmit || actions[1] != volcQuery {
		t.Fatalf("%v", actions)
	}
}

func TestGenerateImageAuditDoesNotParseData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":50413,"data":null,"message":"Post Text Risk Not Pass"}`))
	}))
	defer srv.Close()
	_, err := GenerateImage(context.Background(), srv.Client(), srv.URL, "AKLTtest\nsecret", ImageInput{Prompt: "x", N: 1})
	ve, ok := err.(*VolcError)
	if !ok || ve.Code != 50413 || ve.Retryable || ve.HTTP != http.StatusForbidden {
		t.Fatalf("%v", err)
	}
}

func TestGenerateImageRateLimitRetries(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n < 3 {
			_, _ = w.Write([]byte(`{"code":50429,"data":null,"message":"Request Has Reached API Limit, Please Try Later"}`))
			return
		}
		if r.URL.Query().Get("Action") == volcSubmit {
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"t2"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["https://cdn.example/b"]}}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()
	got, err := GenerateImage(context.Background(), srv.Client(), srv.URL, "AKLTtest\nsecret", ImageInput{Prompt: "x", N: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("%v", got)
	}
}

func TestSingleKeyDoesNotCallUpstream(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()
	_, err := GenerateImage(context.Background(), srv.Client(), srv.URL, "only-one-secret", ImageInput{Prompt: "x", N: 1})
	ve, ok := err.(*VolcError)
	if !ok || ve.HTTP != http.StatusBadRequest || called {
		t.Fatalf("called=%v err=%v", called, err)
	}
}

func TestVolcMetaAuthorization(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ResponseMetadata":{"Error":{"Code":"InvalidAuthorization","Message":"Invalid authorization header"}}}`))
	}))
	defer srv.Close()
	_, err := GenerateImage(context.Background(), srv.Client(), srv.URL, "AKLTtest\nsecret", ImageInput{Prompt: "x", N: 1})
	ve, ok := err.(*VolcError)
	if !ok || ve.HTTP != http.StatusBadRequest || !strings.Contains(ve.Message, "InvalidAuthorization") {
		t.Fatalf("%v", err)
	}
}

func TestGenerateImageReferenceFields(t *testing.T) {
	var submit map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Query().Get("Action") == volcSubmit {
			submit = map[string]any{}
			_ = json.Unmarshal(body, &submit)
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"t-ref"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["https://cdn.example/a"]}}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()

	run := func(in ImageInput) {
		t.Helper()
		submit = nil
		if _, err := GenerateImage(context.Background(), srv.Client(), srv.URL, "AKLTtest\nsecret", in); err != nil {
			t.Fatal(err)
		}
	}
	run(ImageInput{Prompt: "x", N: 1})
	if _, ok := submit["image_urls"]; ok {
		t.Fatal("image_urls without references")
	}
	if _, ok := submit["binary_data_base64"]; ok {
		t.Fatal("binary_data_base64 without references")
	}
	run(ImageInput{Prompt: "x", N: 1, ImageURLs: []string{"https://example.com/a.jpg"}})
	if _, ok := submit["image_urls"]; !ok {
		t.Fatal("missing image_urls")
	}
	if _, ok := submit["binary_data_base64"]; ok {
		t.Fatal("unexpected binary")
	}
	run(ImageInput{Prompt: "x", N: 2, Binary: []string{"aaaa"}})
	if _, ok := submit["binary_data_base64"]; !ok {
		t.Fatal("missing binary_data_base64")
	}
	if _, ok := submit["image_urls"]; ok {
		t.Fatal("unexpected image_urls")
	}
	if submit["force_single"] != false {
		t.Fatalf("force_single %#v", submit["force_single"])
	}
	run(ImageInput{Prompt: "x", N: 1, ImageURLs: []string{"https://example.com/a.jpg"}, Binary: []string{"bbbb"}})
	if _, ok := submit["image_urls"]; !ok {
		t.Fatal("missing image_urls")
	}
	if _, ok := submit["binary_data_base64"]; !ok {
		t.Fatal("missing binary_data_base64")
	}
}

func TestSignVolcStable(t *testing.T) {
	body := []byte(`{"req_key":"jimeng_t2i_v40"}`)
	when := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	mk := func() *http.Request {
		req, err := http.NewRequest(http.MethodPost, "https://visual.volcengineapi.com/?Action=CVSync2AsyncSubmitTask&Version=2022-08-31", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		signVolc(req, body, "AKLTexample", "secret", when)
		return req
	}
	a := mk()
	b := mk()
	if a.Header.Get("Authorization") != b.Header.Get("Authorization") {
		t.Fatal("signature changed")
	}
	if a.Header.Get("X-Date") != "20240102T030405Z" {
		t.Fatal(a.Header.Get("X-Date"))
	}
	if !strings.Contains(a.Header.Get("Authorization"), "Credential=AKLTexample/20240102/cn-north-1/cv/request") {
		t.Fatal(a.Header.Get("Authorization"))
	}
}
