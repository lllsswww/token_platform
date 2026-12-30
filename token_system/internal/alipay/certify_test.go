package alipay

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestNewFaceClientOffWhenEmpty(t *testing.T) {
	c, err := NewFaceClient("", "", "", "")
	if err != nil || c != nil {
		t.Fatalf("empty credentials should leave the channel off, got %#v %v", c, err)
	}
	if _, err := NewFaceClient("app", "", "", ""); err == nil {
		t.Fatal("a partial credential set must fail")
	}
}

func TestStartAndQueryFace(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := exportPrivate(t, key)
	pubPEM := exportPublic(t, &key.PublicKey)

	var sawCertNo bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		if form.Get("sign") == "" || form.Get("app_id") != "app-1" {
			t.Errorf("request missing sign or app id: %s", body)
		}
		method := form.Get("method")
		biz := form.Get("biz_content")
		if method == "alipay.user.certify.open.initialize" {
			if !strings.Contains(biz, `"cert_no":"110101199003077775"`) || !strings.Contains(biz, `"cert_name":"张三"`) {
				t.Errorf("biz_content = %s", biz)
			}
			sawCertNo = true
			writeSigned(w, key, "alipay_user_certify_open_initialize_response", `{"code":"10000","msg":"Success","certify_id":"CID1"}`)
			return
		}
		if method == "alipay.user.certify.open.query" {
			if !strings.Contains(biz, `"certify_id":"CID1"`) {
				t.Errorf("query biz = %s", biz)
			}
			writeSigned(w, key, "alipay_user_certify_open_query_response", `{"code":"10000","msg":"Success","passed":"T"}`)
			return
		}
		t.Errorf("unexpected method %s", method)
	}))
	defer srv.Close()

	c, err := NewFaceClient("app-1", privPEM, pubPEM, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	id, link, err := c.StartFace(context.Background(), "kyc1", "张三", "110101199003077775", "https://portal.example/kyc")
	if err != nil {
		t.Fatal(err)
	}
	if id != "CID1" || !strings.Contains(link, "certify_id") || !strings.Contains(link, "alipay.user.certify.open.certify") {
		t.Fatalf("id=%s link=%s", id, link)
	}
	if !sawCertNo {
		t.Fatal("initialize was not called")
	}
	ok, err := c.QueryFace(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("query ok=%v err=%v", ok, err)
	}
}

func TestQueryNotPassed(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSigned(w, key, "alipay_user_certify_open_query_response", `{"code":"10000","msg":"Success","passed":"F"}`)
	}))
	defer srv.Close()
	c, err := NewFaceClient("app-1", exportPrivate(t, key), exportPublic(t, &key.PublicKey), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := c.QueryFace(context.Background(), "CID1")
	if err != nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestRejectsTamperedResponse(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		node := `{"code":"10000","msg":"Success","certify_id":"CID1"}`
		sum := sha256.Sum256([]byte(node))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		// The signature covers CID1, the body says CID2.
		body := `{"alipay_user_certify_open_initialize_response":{"code":"10000","msg":"Success","certify_id":"CID2"},"sign":"` + base64.StdEncoding.EncodeToString(sig) + `"}`
		w.Write([]byte(body))
	}))
	defer srv.Close()
	c, err := NewFaceClient("app-1", exportPrivate(t, key), exportPublic(t, &key.PublicKey), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.StartFace(context.Background(), "kyc1", "张三", "110101199003077775", ""); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("got %v", err)
	}
}

func writeSigned(w http.ResponseWriter, key *rsa.PrivateKey, node, payload string) {
	sum := sha256.Sum256([]byte(payload))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Write([]byte(`{"` + node + `":` + payload + `,"sign":"` + base64.StdEncoding.EncodeToString(sig) + `"}`))
}

func exportPrivate(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func exportPublic(t *testing.T, key *rsa.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}
