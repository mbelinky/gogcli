package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"

	"github.com/openclaw/gogcli/internal/outfmt"
)

func newAccessProposalsTestService(t *testing.T, handler http.HandlerFunc) *drive.Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	svc, err := drive.NewService(context.Background(),
		option.WithoutAuthentication(),
		option.WithHTTPClient(srv.Client()),
		option.WithEndpoint(srv.URL+"/"),
	)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func TestDriveAccessProposalsListJSON(t *testing.T) {
	svc := newAccessProposalsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/files/folder1/accessproposals" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("pageSize") != "1" || r.URL.Query().Get("pageToken") != "p1" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accessProposals": []map[string]any{{
				"fileId": "folder1", "proposalId": "proposal1",
				"requesterEmailAddress": "requester@example.com",
				"recipientEmailAddress": "recipient@example.com",
				"rolesAndViews":         []map[string]string{{"role": "reader"}},
				"requestMessage":        "Please let me in", "createTime": "2026-08-18T10:00:00Z",
			}},
			"nextPageToken": "next",
		})
	})

	var out bytes.Buffer
	ctx := withDriveTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc)
	cmd := &DriveAccessProposalsListCmd{}
	if err := runKong(t, cmd, []string{"folder1", "--max", "1", "--page", "p1"}, ctx, &RootFlags{Account: "owner@example.com"}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	var got struct {
		FileID        string                  `json:"fileId"`
		ProposalCount int                     `json:"proposalCount"`
		Proposals     []*drive.AccessProposal `json:"accessProposals"`
		Next          string                  `json:"nextPageToken"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("parse json: %v: %q", err, out.String())
	}
	if got.FileID != "folder1" || got.ProposalCount != 1 || got.Next != "next" || got.Proposals[0].ProposalId != "proposal1" {
		t.Fatalf("unexpected response: %#v", got)
	}
}

func TestDriveAccessProposalsResolveAccept(t *testing.T) {
	var body map[string]any
	svc := newAccessProposalsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/files/folder1/accessproposals/proposal1:resolve" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	})

	var out bytes.Buffer
	ctx := outfmt.WithMode(withDriveTestService(newCmdRuntimeOutputContext(t, &out, io.Discard), svc), outfmt.Mode{JSON: true})
	cmd := &DriveAccessProposalsResolveCmd{}
	err := runKong(t, cmd, []string{"folder1", "proposal1", "--action", "accept", "--role", "commenter", "--notify"}, ctx, &RootFlags{Account: "owner@example.com", Force: true})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if body["action"] != "ACCEPT" || body["sendNotification"] != true {
		t.Fatalf("unexpected body: %#v", body)
	}
	roles, ok := body["role"].([]any)
	if !ok || len(roles) != 1 || roles[0] != "commenter" {
		t.Fatalf("unexpected roles: %#v", body["role"])
	}
	if !strings.Contains(out.String(), `"resolved": true`) || !strings.Contains(out.String(), `"action": "accept"`) {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestDriveAccessProposalsResolveDenyOmitsRole(t *testing.T) {
	var body map[string]any
	svc := newAccessProposalsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	ctx := withDriveTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	cmd := &DriveAccessProposalsResolveCmd{}
	if err := runKong(t, cmd, []string{"folder1", "proposal1", "--action", "deny"}, ctx, &RootFlags{Account: "owner@example.com", Force: true}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if body["action"] != "DENY" {
		t.Fatalf("unexpected action: %#v", body)
	}
	if _, ok := body["role"]; ok {
		t.Fatalf("deny must omit role: %#v", body)
	}
}

func TestDriveAccessProposalsValidation(t *testing.T) {
	tests := []struct {
		name string
		cmd  *DriveAccessProposalsResolveCmd
	}{
		{"empty file", &DriveAccessProposalsResolveCmd{ProposalID: "p", Action: "accept"}},
		{"empty proposal", &DriveAccessProposalsResolveCmd{FileID: "f", Action: "accept"}},
		{"bad action", &DriveAccessProposalsResolveCmd{FileID: "f", ProposalID: "p", Action: "maybe"}},
		{"bad role", &DriveAccessProposalsResolveCmd{FileID: "f", ProposalID: "p", Action: "accept", Role: "owner"}},
		{"bad view", &DriveAccessProposalsResolveCmd{FileID: "f", ProposalID: "p", Action: "accept", View: "private"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cmd.Run(context.Background(), &RootFlags{NoInput: true}); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
