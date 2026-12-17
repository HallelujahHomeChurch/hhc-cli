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
)

const hansID = "bb17cbe678f5487782d96286933ff0c1"

type hansMock struct {
	bulletinMock
	sha, scan, extra string
	writes, reads    int
	stale            bool
}

func newHansMock(t *testing.T) (*hansMock, HansOriginal, []byte) {
	pdf := []byte("%PDF-1.7\n%%EOF")
	s := HansOriginal{BulletinSource{1730, "2025-01-05", fmt.Sprintf("%x", sha256.Sum256(pdf))}, recordingID, 4, pdfAssetID, false}
	b := Bulletin{recordingID, s.Number, s.Date, "published", 4, []bulletinEdition{{"", "", "general", "zh-Hant", pdfAssetID, "published", "private.pdf", 2}}}
	return &hansMock{bulletinMock: bulletinMock{t: t, issue: b}, sha: s.SHA, scan: "clean"}, s, pdf
}
func (m *hansMock) draft() {
	m.issue.Version++
	m.issue.Status = "draft"
	m.issue.Versions = append([]bulletinEdition{{"", "", "general", "zh-Hans", hansID, "draft", "1730-zh-Hans.pdf", 1}}, m.issue.Versions...)
}
func (m *hansMock) request(_ context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, status ...int) error {
	base := bulletinPath + "/" + recordingID
	var raw string
	var input map[string]any
	if method == "POST" {
		m.writes++
		if json.Unmarshal(body, &input) != nil || input["locale"] != "zh-Hans" || input["series"] != "general" || input["historySource"] != nil || input["onlinePublication"] != nil || input["onlineVersion"] != nil {
			m.t.Fatal("wrong intent")
		}
	} else if method != "GET" || scope != bulletinRead || len(body) != 0 {
		m.t.Fatal("unexpected read")
	}
	switch stage {
	case "bulletin_reading":
		m.reads++
		locale, pdf := "zh-Hant", "published"
		if strings.HasSuffix(path, "zh-Hans") {
			locale, pdf = "zh-Hans", "draft"
		}
		if path != base+"/online/general/"+locale {
			m.t.Fatal("reading scope")
		}
		raw = fmt.Sprintf(`{"issueId":%q,"series":"general","contentLocale":%q,"canonicalVersion":%d,"pdfStatus":%q,"metadataSyncPending":false,"confirmed":false%s}`, recordingID, locale, m.issue.Version, pdf, m.extra)
	case "bulletin_session":
		if path != base+"/upload-sessions" || input["fileName"] != "1730-zh-Hans.pdf" || scope != bulletinWrite || h.Get("Idempotency-Key") == "" || status[0] != 201 {
			m.t.Fatal("session")
		}
		raw = fmt.Sprintf(`{"asset":{"id":%q,"uploadStatus":"created"},"uploadTarget":{"url":"https://example.blob.core.windows.net/container/file?sig=fixture","method":"PUT","headers":{"Content-Type":"application/octet-stream","x-ms-blob-type":"BlockBlob"},"expiresAt":"2099-01-01T00:00:00Z"}}`, hansID)
		if m.stale {
			m.issue.Version++
		}
	case "bulletin_complete":
		if path != base+"/assets/"+hansID+"/complete" || scope != bulletinWrite || h.Get("If-Match") != `"4"` || h.Get("Idempotency-Key") == "" || input["autoPublish"] != false || input["notifySubscribers"] != false || input["checksumSha256"] != m.sha || input["title"] != "Title" {
			m.t.Fatal("completion")
		}
		m.draft()
		*out.(*Bulletin) = m.issue
		return nil
	case "bulletin_scan":
		if path != base+"/assets/"+hansID {
			m.t.Fatal("unexpected scan")
		}
		raw = fmt.Sprintf(`{"id":%q,"uploadStatus":"completed","scanStatus":%q,"processingStatus":"ready","checksumSha256":%q}`, hansID, m.scan, m.sha)
	case "bulletin_publish":
		if path != base+"/publish" || scope != bulletinPublish || status[0] != 202 || h.Get("If-Match") != `"5"` || input["notifySubscribers"] != false || len(input) != 3 {
			m.t.Fatal("publish")
		}
		m.issue.Version++
		m.issue.Status = "published"
		m.issue.Versions[0].Status = "published"
		m.issue.Versions[0].Revision++
		if m.stale {
			m.issue.Versions[1].Revision++
		}
		raw = `{"id":"workflow"}`
	default:
		m.t.Fatal("unexpected action", stage)
	}
	return json.Unmarshal([]byte(raw), out)
}
func TestHansOriginalFlow(t *testing.T) {
	m, in, pdf := newHansMock(t)
	ctx := context.Background()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.Method != "PUT" || r.Header.Get("Authorization") != "" || string(data) != string(pdf) {
			t.Error("transfer")
		}
		w.WriteHeader(201)
	}))
	defer server.Close()
	old := http.DefaultTransport
	u, _ := url.Parse(server.URL)
	http.DefaultTransport = reroute{server.Client().Transport, u}
	defer func() { http.DefaultTransport = old }()
	upload := func(dry bool) (hansResult, error) { return uploadHans(ctx, m, in, pdf, "Title", "Sub", dry) }
	if r, e := upload(true); e != nil || !r.DryRun || m.writes != 0 || m.reads != 1 {
		t.Fatal("upload preview", e)
	}
	r, e := upload(false)
	if e != nil || r.Asset != hansID || m.writes != 2 || m.reads != 3 || r.Issue.Version != 5 {
		t.Fatal("upload", e)
	}
	in.Version = 5
	if _, e = upload(false); e == nil || m.writes != 2 {
		t.Fatal("replacement allowed")
	}
	if r, e = publishHans(ctx, m, in, hansID, true); e != nil || !r.DryRun || m.writes != 2 || m.reads != 5 {
		t.Fatal("publish preview", e)
	}
	if r, e = publishHans(ctx, m, in, hansID, false); e != nil || r.Notify || m.writes != 3 || !r.Issue.publishedSource(in.IssueID, in.Traditional, in.BulletinSource, 6) {
		t.Fatal("publish", e)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private.pdf") {
		t.Fatal("filename leak")
	}
	m, in, pdf = newHansMock(t)
	m.stale = true
	if _, e = upload(false); e == nil || m.writes != 1 {
		t.Fatal("changed while uploading")
	}
}
func TestHansGuards(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*hansMock, *HansOriginal){
		"file":      func(m *hansMock, in *HansOriginal) { in.SHA = strings.Repeat("f", 64); m.sha = "" },
		"date":      func(m *hansMock, in *HansOriginal) { in.Date = "2025-02-02" },
		"number":    func(m *hansMock, in *HansOriginal) { in.Number++ },
		"version":   func(m *hansMock, in *HansOriginal) { in.Version++ },
		"existing":  func(m *hansMock, in *HansOriginal) { m.issue.Versions = append(m.issue.Versions, m.issue.Versions[0]) },
		"hant":      func(m *hansMock, in *HansOriginal) { m.issue.Versions[0].Asset = hansID },
		"published": func(m *hansMock, in *HansOriginal) { m.extra = `,"publishedRevision":1` },
		"confirmed": func(m *hansMock, in *HansOriginal) { m.extra = `,"confirmed":true` },
		"busy":      func(m *hansMock, in *HansOriginal) { m.extra = `,"extraction":{"status":"parsing"}` },
		"layout":    func(m *hansMock, in *HansOriginal) { m.extra = `,"layout":{"status":"queued"}` },
		"auto":      func(m *hansMock, in *HansOriginal) { m.extra = `,"automation":{"autoPublish":true}` },
	} {
		t.Run(name, func(t *testing.T) {
			m, in, pdf := newHansMock(t)
			change(m, &in)
			if _, e := uploadHans(ctx, m, in, pdf, "Title", "", false); e == nil || m.writes != 0 {
				t.Fatal("upload should stop")
			}
			m.draft()
			in.Version++
			if _, e := publishHans(ctx, m, in, hansID, false); e == nil || m.writes != 0 {
				t.Fatal("publish should stop")
			}
		})
	}
	for _, change := range []func(*hansMock){
		func(m *hansMock) { m.scan = "pending" },
		func(m *hansMock) { m.sha = strings.Repeat("a", 64) },
		func(m *hansMock) { m.issue.Versions[0].Revision++ },
		func(m *hansMock) { m.issue.Versions[0].FileName = "other.pdf" },
	} {
		m, in, _ := newHansMock(t)
		m.draft()
		in.Version++
		change(m)
		if _, e := publishHans(ctx, m, in, hansID, false); e == nil || m.writes != 0 {
			t.Fatal("unverified draft")
		}
	}
	m, in, _ := newHansMock(t)
	m.draft()
	in.Version++
	m.stale = true
	if _, e := publishHans(ctx, m, in, hansID, false); e == nil || m.writes != 1 {
		t.Fatal("post-publish mismatch")
	}
}
