// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (c) 2026 Arturo (AutoHost)

package node

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

func TestDownloadVerifiedAsset(t *testing.T) {
	binary := []byte("agent binary v1.16.0")
	sum := sha256.Sum256(binary)
	good := hex.EncodeToString(sum[:]) + "  autohost-agent-linux-amd64\n" +
		strings.Repeat("0", 64) + "  autohost-agent-linux-arm64\n"

	files := map[string]string{
		// GoReleaser names the checksums file after the version, without the "v".
		"/ok/checksums_1.16.0.txt":       good,
		"/ok/autohost-agent-linux-amd64": string(binary),

		"/tampered/checksums_1.16.0.txt":       good,
		"/tampered/autohost-agent-linux-amd64": "malicious binary",

		"/nosums/autohost-agent-linux-amd64": string(binary),

		"/noentry/checksums_1.16.0.txt":       strings.Repeat("0", 64) + "  autohost-agent-linux-arm64\n",
		"/noentry/autohost-agent-linux-amd64": string(binary),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	tests := []struct {
		release string
		wantErr string
	}{
		{release: "ok"},
		{release: "tampered", wantErr: "checksum mismatch"},
		{release: "nosums", wantErr: "downloading checksums"},
		{release: "noentry", wantErr: "no checksum"},
	}
	for _, tt := range tests {
		path, err := downloadVerifiedAsset(srv.URL+"/"+tt.release, "v1.16.0", "autohost-agent-linux-amd64")
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: error = %v, want %q", tt.release, err, tt.wantErr)
			}
			if path != "" {
				t.Errorf("%s: returned a file despite the error", tt.release)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tt.release, err)
		}
		got, err := os.ReadFile(path)
		os.Remove(path)
		if err != nil || string(got) != string(binary) {
			t.Errorf("%s: saved %q, %v", tt.release, got, err)
		}
	}
}
