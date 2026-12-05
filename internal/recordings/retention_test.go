package recordings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/api"
	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// A response can be lost after CMS commits. Resume must read the authoritative
// policy before any package request, without applying a second metadata change.
func TestPermanentUploadResume(t *testing.T) {
	for _, scenario := range []string{"lost-reply", "old-server", "old-handler", "revoked", "finite-ready", "permanent-publish"} {
		t.Run(scenario, func(t *testing.T) {
			const id = "00000000-0000-4000-8000-000000000041"
			const pkg = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			ctx := context.Background()
			intent := journalIntent(t)
			intent.Input = t.TempDir()
			intent.Prepare = false
			intent.PermanentRetention = true
			intent.Publish = scenario == "permanent-publish" || scenario == "finite-ready"
			inv, _ := writeTestPackage(t, intent.Input)
			now := time.Now().UTC()
			version := int64(1)
			permanent := false
			patchCalls, createCalls, packages, publishes := 0, 0, 0, 0
			scopes := []string{"cms:recordings:read", "cms:recordings:write", "cms:recordings:publish"}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				recording := api.Recording{ID: id, Status: "draft", Version: version, PermanentRetention: permanent}
				if packages > 0 {
					recording.PackageID = pkg
					recording.ReadyAt = &now
				}
				var data any
				switch {
				case r.URL.Path == "/api/account/v1/oauth/token":
					w.Header().Set("Cache-Control", "no-store")
					fmt.Fprintf(w, `{"access_token":"fixture","token_type":"Bearer","expires_in":600,"scope":%q,"principal":{"type":"service","id":%q,"client_id":"client","credential_id":"00000000-0000-4000-8000-000000000012","credential_expires_at":%q}}`, strings.Join(scopes, " "), intent.PrincipalID, now.Add(time.Hour).Format(time.RFC3339))
					return
				case r.URL.Path == "/api/admin/recordings" && r.Method == "POST":
					createCalls++
					w.WriteHeader(201)
					data = recording
				case r.URL.Path == "/api/admin/recordings/"+id && r.Method == "GET":
					data = recording
				case r.URL.Path == "/api/admin/recordings/"+id && r.Method == "PATCH":
					patchCalls++
					body, _ := io.ReadAll(r.Body)
					if string(body) != `{"permanentRetention":true}` || r.Header.Get("If-Match") != `"1"` {
						t.Error("invalid retention precondition or body")
					}
					if scenario == "old-handler" {
						w.WriteHeader(400)
						return
					}
					version++
					permanent = scenario != "old-server"
					recording.Version, recording.PermanentRetention = version, permanent
					if scenario == "lost-reply" || scenario == "revoked" {
						// Simulate interruption after the write with an unreadable response.
						fmt.Fprint(w, "{")
						return
					}
					data = recording
				case r.URL.Path == "/api/admin/recordings/"+id+"/packages" && r.Method == "POST":
					if !permanent {
						t.Error("package created before retention confirmation")
					}
					packages++
					w.WriteHeader(201)
					data = api.Package{RecordingID: id, SessionID: pkg, PackageID: pkg, State: "uploading", ExpiresAt: now.Add(time.Hour), Inventory: inv}
				case r.URL.Path == "/api/admin/recordings/"+id+"/packages/"+pkg && r.Method == "GET":
					v := api.Package{RecordingID: id, SessionID: pkg, PackageID: pkg, State: "ready", ExpiresAt: now.Add(time.Hour), UploadedAt: &now, ReadyAt: &now, RetentionVersion: 1, RetentionRevision: 1, PermanentRetention: permanent}
					if scenario == "finite-ready" {
						v.PermanentRetention = false
						expiry := now.Add(24 * time.Hour)
						v.MediaExpiresAt = &expiry
					}
					data = v
				case r.URL.Path == "/api/admin/recordings/"+id+"/publish" && r.Method == "POST":
					publishes++
					if !permanent || r.Header.Get("If-Match") != `"2"` {
						t.Error("publication before permanent confirmation")
					}
					recording.Status = "published"
					recording.Version++
					data = api.PublishResult{Receipt: api.PublishReceipt{OperationKey: journalFixtureID + ":publish", ActorType: intent.PrincipalType, ActorID: intent.PrincipalID, RecordingID: id, PackageID: pkg, ExpectedVersion: version, PublishedVersion: recording.Version, PublishedAt: now}, Current: recording, Outcome: "published"}
				default:
					t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"data": data})
			}))
			defer server.Close()
			origin, _ := url.Parse(server.URL)
			previous := http.DefaultTransport
			http.DefaultTransport = fixtureTransport{origin, server.Client().Transport}
			defer func() { http.DefaultTransport = previous }()
			token, err := auth.NewServiceClient().Exchange(ctx, "client", "fixture", scopes)
			if err != nil {
				t.Fatal(err)
			}
			c := api.NewClient(token, nil)
			base := t.TempDir()
			j, err := OpenJournal(base, journalFixtureID, &intent)
			if err != nil {
				t.Fatal(err)
			}
			value, err := UploadPrepared(ctx, c, NewUploader(), j)
			pinned := j.State()
			j.Close()
			if pinned.SchemaVersion != 3 || !pinned.Intent.PermanentRetention || pinned.RetentionExpectedVersion != 1 || createCalls != 1 || patchCalls != 1 {
				t.Fatalf("lost journal precondition: %+v", pinned)
			}
			switch scenario {
			case "old-server", "old-handler":
				if !errors.Is(err, api.ErrRetentionUnconfirmed) || packages != 0 || value.RequestedActionSatisfied {
					t.Fatalf("unsupported response accepted: %v", err)
				}
			case "finite-ready":
				if !errors.Is(err, api.ErrRetentionUnconfirmed) || value.RequestedActionSatisfied || publishes != 0 {
					t.Fatalf("finite ready accepted: %v", err)
				}
			case "permanent-publish":
				if err != nil || !value.RequestedActionSatisfied || !value.PermanentRetention || publishes != 1 {
					t.Fatalf("permanent publish: %+v %v", value, err)
				}
			default:
				if err == nil || packages != 0 || value.RequestedActionSatisfied {
					t.Fatalf("interruption proceeded: %v", err)
				}
				if scenario == "revoked" {
					permanent = false
					version++
				}
				j, err = OpenJournal(base, journalFixtureID, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer j.Close()
				value, err = UploadPrepared(ctx, c, NewUploader(), j)
				if patchCalls != 1 || createCalls != 1 {
					t.Fatal("replayed mutation after interrupted response")
				}
				if scenario == "revoked" {
					if !errors.Is(err, ErrOperationConflict) || value.RequestedActionSatisfied || packages != 0 {
						t.Fatalf("policy reversal not respected: %v", err)
					}
				} else if err != nil || !value.PermanentRetention || !value.RequestedActionSatisfied || packages != 1 {
					t.Fatalf("lost reply not reconciled: %+v %v", value, err)
				}
			}
		})
	}
}
