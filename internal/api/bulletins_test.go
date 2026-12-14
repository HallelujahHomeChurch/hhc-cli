package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const pdfAssetID = "ad17cbe678f5487782d96286933ff0c1"

func TestValidBulletinAssetID(t *testing.T) {
	for _, id := range []string{pdfAssetID, recordingID} {
		if !ValidBulletinAssetID(id) {
			t.Fatal("valid asset rejected")
		}
	}
	for _, id := range []string{"", strings.Repeat("0", 32), pdfAssetID[:31], strings.ToUpper(pdfAssetID), pdfAssetID + "/other", pdfAssetID + "?a"} {
		if ValidBulletinAssetID(id) {
			t.Fatal("invalid asset accepted")
		}
	}
}

type bulletinMock struct {
	processing string
	t          *testing.T
	issue      Bulletin
	scan       string
	published  bool
	calls      int
}

func (m *bulletinMock) RequireScopes(...string) error { return nil }
func (m *bulletinMock) Bulletin(context.Context, string) (Bulletin, error) {
	b := m.issue
	if m.published {
		b.Versions[0].Status = "published"
		b.Version++
	}
	return b, nil
}
func (m *bulletinMock) request(_ context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, status ...int) error {
	m.calls++
	if !strings.HasPrefix(path, bulletinPath) {
		m.t.Fatal("route")
	}
	var raw string
	switch stage {
	case "bulletin_create":
		raw = fmt.Sprintf(`{"id":%q,"issueNumber":1730,"issueDate":"2025-01-05","status":"draft","version":1}`, recordingID)
	case "bulletin_session":
		raw = fmt.Sprintf(`{"asset":{"id":%q,"uploadStatus":"created"},"uploadTarget":{"url":"https://example.blob.core.windows.net/container/file?sig=fixture","method":"PUT","headers":{"Content-Type":"application/octet-stream","x-ms-blob-type":"BlockBlob"},"expiresAt":"2099-01-01T00:00:00Z"}}`, pdfAssetID)
	case "bulletin_complete", "bulletin_publish":
		var v map[string]any
		if json.Unmarshal(body, &v) != nil || v["notifySubscribers"] != false || v["historySource"] == nil || v["locale"] != "zh-Hant" || v["series"] != "general" {
			m.t.Fatal("unsafe publication intent")
		}
		if stage == "bulletin_publish" {
			if h.Get("If-Match") != `"2"` || scope != bulletinPublish || status[0] != 202 {
				m.t.Fatal("publication")
			}
			m.published = true
			raw = `{"id":"workflow"}`
		} else {
			if h.Get("If-Match") != `"1"` || v["autoPublish"] != false || h.Get("Idempotency-Key") == "" {
				m.t.Fatal("completion")
			}
			raw = fmt.Sprintf(`{"id":%q,"issueNumber":1730,"issueDate":"2025-01-05","status":"draft","version":2,"versions":[{"series":"general","locale":"zh-Hant","pdfAssetId":%q,"status":"draft"}]}`, recordingID, pdfAssetID)
		}
	case "bulletin_scan":
		raw = fmt.Sprintf(`{"id":%q,"uploadStatus":"completed","scanStatus":%q,"processingStatus":%q}`, pdfAssetID, m.scan, m.processing)
	default:
		m.t.Fatal(stage)
	}
	return json.Unmarshal([]byte(raw), out)
}
func TestBulletinHistoryFlow(t *testing.T) {
	pdf := []byte("%PDF-1.7\n%%EOF")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.Method != "PUT" || r.Header.Get("Authorization") != "" || string(data) != string(pdf) {
			t.Error("blob transfer")
		}
		w.WriteHeader(201)
	}))
	defer server.Close()
	old := http.DefaultTransport
	u, _ := url.Parse(server.URL)
	http.DefaultTransport = reroute{server.Client().Transport, u}
	defer func() { http.DefaultTransport = old }()
	s := BulletinSource{1730, "2025-01-05", fmt.Sprintf("%x", sha256.Sum256(pdf))}
	m := &bulletinMock{t: t, scan: "pending", processing: "not_required"}
	ctx := context.Background()
	if _, err := uploadBulletin(ctx, m, s, append(pdf, 'x'), "title", ""); err == nil || m.calls != 0 {
		t.Fatal("invalid PDF")
	}
	if _, err := uploadBulletin(ctx, m, s, pdf, strings.Repeat("週", 201), ""); err == nil || m.calls != 0 {
		t.Fatal("oversized title")
	}
	b, err := uploadBulletin(ctx, m, s, pdf, "title", "")
	if err != nil {
		t.Fatal(err)
	}
	m.issue = b
	if _, err = publishBulletin(ctx, m, b.ID, pdfAssetID, s, 2); err == nil || m.published {
		t.Fatal("pending scan")
	}
	m.scan = "clean"
	for _, state := range []string{"pending", "failed", "", "unknown"} {
		m.processing = state
		if _, err = publishBulletin(ctx, m, b.ID, pdfAssetID, s, 2); err == nil || m.published {
			t.Fatal("unsafe processing status", state)
		}
	}
	m.processing = "not_required"
	b, err = publishBulletin(ctx, m, b.ID, pdfAssetID, s, 2)
	if err != nil || !m.published || b.Versions[0].Status != "published" {
		t.Fatal("publication", err)
	}
	if err = putBulletin(ctx, blobTarget{URL: "https://untrusted.invalid/?sig=fixture", Method: "PUT", ExpiresAt: time.Now().Add(time.Hour)}, pdf); err == nil {
		t.Fatal("unexpected host")
	}
}
