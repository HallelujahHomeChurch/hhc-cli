package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const bulletinPath = "/api/admin/bulletins"
const bulletinRead = "cms:bulletins:read"
const bulletinWrite = "cms:bulletins:write"
const bulletinPublish = "cms:bulletins:publish"

var bulletinAssetID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// ValidBulletinAssetID accepts the Asset service's compact hex identifiers
// and preserves the UUID form previously accepted by the command.
func ValidBulletinAssetID(id string) bool {
	return (bulletinAssetID.MatchString(id) && id != "00000000000000000000000000000000") || ValidRecordingID(id)
}

type BulletinSource struct {
	Number int    `json:"issueNumber"`
	Date   string `json:"issueDate"`
	SHA    string `json:"checksumSha256"`
}

type Bulletin struct {
	ID       string            `json:"id"`
	Number   int               `json:"issueNumber"`
	Date     string            `json:"issueDate"`
	Status   string            `json:"status"`
	Version  int64             `json:"version"`
	Versions []bulletinEdition `json:"versions"`
}

type bulletinEdition struct {
	Title    string `json:"title,omitempty"`
	Subtitle string `json:"subtitle,omitempty"`
	Series   string `json:"series"`
	Locale   string `json:"locale"`
	Asset    string `json:"pdfAssetId"`
	Status   string `json:"status"`
	FileName string `json:"pdfFileName,omitempty"`
	Revision int64  `json:"version,omitempty"`
}

// Keep the public CLI projection free of private source file names.
func (v bulletinEdition) MarshalJSON() ([]byte, error) {
	type wire bulletinEdition
	v.Title, v.Subtitle, v.FileName = "", "", ""
	v.Revision = 0
	return json.Marshal(wire(v))
}

func (s BulletinSource) Valid() bool {
	_, err := time.Parse(time.DateOnly, s.Date)
	digest, e := hex.DecodeString(s.SHA)
	return s.Number > 0 && err == nil && e == nil && len(digest) == 32 && hex.EncodeToString(digest) == s.SHA
}
func (s BulletinSource) ValidatePDF(data []byte, title, subtitle string) error {
	if !s.Valid() || strings.TrimSpace(title) == "" || len([]rune(strings.TrimSpace(title))) > 200 || len([]rune(strings.TrimSpace(subtitle))) > 300 || len(data) > 20<<20 || !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) || fmt.Sprintf("%x", sha256.Sum256(data)) != s.SHA {
		return auth.ErrInvalidAuthInput
	}
	return nil
}

func (c *Client) Bulletin(ctx context.Context, id string) (Bulletin, error) {
	var b Bulletin
	if !ValidRecordingID(id) {
		return b, auth.ErrInvalidAuthInput
	}
	err := c.request(ctx, "bulletin_get", "GET", bulletinPath+"/"+id, bulletinRead, nil, nil, &b)
	if err == nil && (b.ID != id || b.Version < 1 || b.Number < 1) {
		return Bulletin{}, ErrInvalidResponse
	}
	return b, err
}

type blobTarget struct {
	URL, Method string
	Headers     map[string]string
	ExpiresAt   time.Time
}

var blobHost = regexp.MustCompile(`^[a-z0-9]{3,24}\.blob\.core\.windows\.net$`)

func putBulletin(ctx context.Context, t blobTarget, pdf []byte) error {
	u, err := url.Parse(t.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || !blobHost.MatchString(u.Host) || u.Fragment != "" || u.Query().Get("sig") == "" || t.Method != "PUT" || !t.ExpiresAt.After(time.Now()) {
		return ErrInvalidResponse
	}
	h := http.Header{}
	for k, v := range t.Headers {
		h.Set(k, v)
	}
	if len(t.Headers) != 2 || h.Get("X-Ms-Blob-Type") != "BlockBlob" || h.Get("Content-Type") != "application/octet-stream" {
		return ErrInvalidResponse
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", t.URL, bytes.NewReader(pdf))
	if err != nil {
		return ErrInvalidResponse
	}
	req.GetBody = nil // Never replay an ambiguous PDF transfer.
	req.Header = h
	client := http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return &Error{Code: "api_unavailable", Stage: "bulletin_transfer"}
	}
	defer res.Body.Close()
	if res.StatusCode != 201 {
		return &Error{Code: "bulletin_transfer_failed", Stage: "bulletin_transfer", Status: res.StatusCode}
	}
	return nil
}

type bulletinAPI interface {
	RequireScopes(...string) error
	Bulletin(context.Context, string) (Bulletin, error)
	request(context.Context, string, string, string, string, []byte, http.Header, any, ...int) error
}

func (c *Client) UploadBulletin(ctx context.Context, s BulletinSource, pdf []byte, title, subtitle string) (Bulletin, error) {
	return uploadBulletin(ctx, c, s, pdf, title, subtitle)
}
func uploadBulletin(ctx context.Context, c bulletinAPI, s BulletinSource, pdf []byte, title, subtitle string) (Bulletin, error) {
	var b Bulletin
	if err := s.ValidatePDF(pdf, title, subtitle); err != nil {
		return b, err
	}
	if err := c.RequireScopes(bulletinRead, bulletinWrite); err != nil {
		return b, err
	}
	post := uploadPost(ctx, c, fmt.Sprintf("bulletin-%d-%x", s.Number, sha256.Sum256([]byte(s.Date+s.SHA))))
	if err := post("create", "", map[string]any{"issueNumber": s.Number, "issueDate": s.Date}, &b, 201, 0); err != nil {
		return Bulletin{}, err
	}
	if !ValidRecordingID(b.ID) || b.Number != s.Number || b.Date != s.Date || b.Version != 1 || b.Status != "draft" || len(b.Versions) != 0 {
		return Bulletin{}, &Error{Code: "operation_conflict"}
	}
	result, asset, err := attachBulletin(ctx, post, b, s, pdf, title, subtitle, "zh-Hant")
	if err != nil {
		return b, err
	}
	if result.ID != b.ID || !result.matches(s, asset, 2) {
		return b, ErrInvalidResponse
	}
	return result, nil
}

type uploadRequest func(stage, path string, in map[string]any, out any, status int, version int64) error

func uploadPost(ctx context.Context, c bulletinAPI, key string) uploadRequest {
	return func(stage, path string, in map[string]any, out any, status int, version int64) error {
		h := http.Header{}
		h.Set("Idempotency-Key", key+"-"+stage)
		if version > 0 {
			h.Set("If-Match", fmt.Sprintf(`"%d"`, version))
		}
		raw, _ := json.Marshal(in)
		return c.request(ctx, "bulletin_"+stage, "POST", bulletinPath+path, bulletinWrite, raw, h, out, status)
	}
}

func attachBulletin(ctx context.Context, post uploadRequest, b Bulletin, s BulletinSource, pdf []byte, title, subtitle, locale string) (Bulletin, string, error) {
	filename := fmt.Sprintf("%d.pdf", s.Number)
	if locale == "zh-Hans" {
		filename = fmt.Sprintf("%d-zh-Hans.pdf", s.Number)
	}
	input := map[string]any{"series": "general", "locale": locale, "fileName": filename, "mimeType": "application/pdf", "sizeBytes": len(pdf)}
	var session struct {
		Asset        struct{ ID, UploadStatus string }
		UploadTarget blobTarget
	}
	if err := post("session", "/"+b.ID+"/upload-sessions", input, &session, 201, 0); err != nil {
		return b, "", err
	}
	asset := session.Asset.ID
	if !ValidBulletinAssetID(asset) || session.Asset.UploadStatus != "created" {
		return b, "", ErrInvalidResponse
	}
	for _, v := range b.Versions {
		if v.Asset == asset {
			return b, "", ErrInvalidResponse
		}
	}
	if err := putBulletin(ctx, session.UploadTarget, pdf); err != nil {
		return b, "", err
	}
	input["title"], input["subtitle"], input["checksumSha256"] = title, subtitle, s.SHA
	input["autoPublish"], input["notifySubscribers"] = false, false
	if locale == "zh-Hant" && s.Number < 1739 {
		input["historySource"] = s
	}
	var result Bulletin
	if err := post("complete", "/"+b.ID+"/assets/"+asset+"/complete", input, &result, 200, b.Version); err != nil {
		return b, "", err
	}
	return result, asset, nil
}

func (b Bulletin) matches(s BulletinSource, asset string, version int64) bool {
	if b.Number != s.Number || b.Date != s.Date || b.Version != version || len(b.Versions) != 1 {
		return false
	}
	v := b.Versions[0]
	return v.Series == "general" && v.Locale == "zh-Hant" && v.Asset == asset
}

func (c *Client) PublishBulletin(ctx context.Context, id, asset string, s BulletinSource, version int64) (Bulletin, error) {
	return publishBulletin(ctx, c, id, asset, s, version)
}
func publishBulletin(ctx context.Context, c bulletinAPI, id, asset string, s BulletinSource, version int64) (Bulletin, error) {
	if !s.Valid() || !ValidBulletinAssetID(asset) || version != 2 {
		return Bulletin{}, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinPublish); err != nil {
		return Bulletin{}, err
	}
	b, err := c.Bulletin(ctx, id)
	if err != nil {
		return Bulletin{}, err
	}
	if !b.matches(s, asset, version) || b.Status != "draft" || b.Versions[0].Status != "draft" {
		return b, &Error{Code: "state_changed"}
	}
	if err := checkBulletinScan(ctx, c, id, asset, ""); err != nil {
		return b, err
	}
	if err := submitPublication(ctx, c, id, "zh-Hant", s, version, false); err != nil {
		return b, err
	}
	for {
		select {
		case <-ctx.Done():
			return b, ctx.Err()
		case <-time.After(3 * time.Second):
		}
		b, err = c.Bulletin(ctx, id)
		if err != nil {
			return b, err
		}
		if !b.matches(s, asset, b.Version) {
			return b, &Error{Code: "state_changed"}
		}
		switch b.Versions[0].Status {
		case "published":
			return b, nil
		case "publishing":
			continue
		default:
			return b, &Error{Code: "publication_unconfirmed"}
		}
	}
}

func checkBulletinScan(ctx context.Context, c bulletinAPI, id, asset, sha string) error {
	path := bulletinPath + "/" + id
	var a struct{ ID, UploadStatus, ScanStatus, ProcessingStatus, ChecksumSHA256 string }
	if err := c.request(ctx, "bulletin_scan", "GET", path+"/assets/"+asset, bulletinRead, nil, nil, &a); err != nil {
		return err
	}
	if a.ID != asset || a.UploadStatus != "completed" || a.ScanStatus != "clean" || (a.ProcessingStatus != "ready" && a.ProcessingStatus != "not_required") {
		return &Error{Code: "asset_not_ready"}
	}
	if sha != "" && a.ChecksumSHA256 != sha {
		return &Error{Code: "state_changed"}
	}
	return nil
}

func submitPublication(ctx context.Context, c bulletinAPI, id, locale string, s BulletinSource, version int64, preserve bool) error {
	path := bulletinPath + "/" + id
	in := map[string]any{"series": "general", "locale": locale, "notifySubscribers": false}
	if preserve {
		in["preserveHistoricalReading"] = true
	}
	if locale == "zh-Hant" && s.Number < 1739 {
		in["historySource"] = s
	}
	raw, _ := json.Marshal(in)
	var w struct {
		ID, Status       string
		AggregateVersion int64
	}
	if err := c.request(ctx, "bulletin_publish", "POST", path+"/publish", bulletinPublish, raw, http.Header{"If-Match": {fmt.Sprintf(`"%d"`, version)}}, &w, 202); err != nil {
		return err
	}
	if w.ID == "" || (preserve && (!ValidRecordingID(w.ID) || w.Status != "waiting_asset_scan" || w.AggregateVersion != version+1)) {
		return ErrInvalidResponse
	}
	return nil
}
