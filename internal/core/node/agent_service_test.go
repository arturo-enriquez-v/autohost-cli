// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (c) 2026 Arturo (AutoHost)

package node

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchLatestAgentTag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/agent/releases/latest":
			http.Redirect(w, r, "/owner/agent/releases/tag/v1.16.0", http.StatusFound)
		case "/old/agent/releases/latest": // renamed repository
			http.Redirect(w, r, "/owner/agent/releases/latest", http.StatusMovedPermanently)
		case "/owner/empty/releases/latest": // no releases yet
			http.Redirect(w, r, "/owner/empty/releases", http.StatusFound)
		case "/owner/empty/releases":
			w.WriteHeader(http.StatusOK)
		case "/owner/agent/releases/tag/v1.16.0":
			t.Errorf("the tag page should not be requested")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	orig := githubBaseURL
	githubBaseURL = srv.URL
	defer func() { githubBaseURL = orig }()

	tests := []struct {
		repo    string
		want    string
		wantErr bool
	}{
		{repo: "owner/agent", want: "v1.16.0"},
		{repo: "old/agent", want: "v1.16.0"},
		{repo: "owner/empty", wantErr: true},
		{repo: "owner/missing", wantErr: true},
	}
	for _, tt := range tests {
		got, err := fetchLatestAgentTag(tt.repo)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("fetchLatestAgentTag(%q) = %q, %v; want %q, error %v", tt.repo, got, err, tt.want, tt.wantErr)
		}
	}
}
