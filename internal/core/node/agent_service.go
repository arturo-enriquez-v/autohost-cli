// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (c) 2026 Arturo (AutoHost)

package node

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"time"

	"autohost-cli/internal/platform/providers"
)

// AgentService manages installation and updates of the AutoHost agent binary.
type AgentService struct{}

func (s *AgentService) Install() error {
	agentCfg := providers.Get().Agent
	if _, err := exec.LookPath("curl"); err != nil {
		return fmt.Errorf("curl is not available. Install it with: apt install curl")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		return fmt.Errorf("bash is not available on this system")
	}

	fmt.Println("📦 Installing AutoHost Agent...")
	fmt.Println()

	cmd := exec.Command("bash", "-c", fmt.Sprintf("curl -fsSL %s | bash", agentCfg.InstallScriptURL))
	cmd.Stdin = nil
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("agent installation failed: %w", err)
	}
	return nil
}

func (s *AgentService) Update() error {
	agentCfg := providers.Get().Agent
	version := os.Getenv("VERSION")

	fmt.Println("🔄 Updating AutoHost Agent...")

	if version == "" {
		fmt.Print("   Fetching latest version... ")
		var err error
		version, err = fetchLatestAgentTag(agentCfg.Repo)
		if err != nil {
			return fmt.Errorf("could not fetch the latest version: %w", err)
		}
		fmt.Println(version)
	} else {
		fmt.Printf("   Requested version: %s\n", version)
	}

	assetName := fmt.Sprintf("%s-linux-%s", agentCfg.BinName, runtime.GOARCH)
	releaseURL := fmt.Sprintf("%s/%s/releases/download/%s", githubBaseURL, agentCfg.Repo, version)

	fmt.Printf("   Downloading %s/%s...\n", releaseURL, assetName)
	tmpPath, err := downloadVerifiedAsset(releaseURL, version, assetName)
	if err != nil {
		return err
	}
	defer os.Remove(tmpPath)
	fmt.Println("   🔐 Checksum verified.")

	destPath := agentCfg.BinDir + "/" + agentCfg.BinName

	moveCmd := buildMoveCmd(tmpPath, destPath)
	moveCmd.Stdout = os.Stdout
	moveCmd.Stderr = os.Stderr
	if err := moveCmd.Run(); err != nil {
		return fmt.Errorf("installing binary to %s: %w", destPath, err)
	}

	fmt.Printf("✅ Binary installed to %s\n", destPath)

	if _, err := exec.LookPath("systemctl"); err == nil {
		fmt.Print("🔁 Restarting autohost-agent service... ")

		var restartCmd *exec.Cmd
		if os.Geteuid() == 0 {
			restartCmd = exec.Command("systemctl", "restart", agentCfg.BinName)
		} else {
			restartCmd = exec.Command("sudo", "systemctl", "restart", agentCfg.BinName)
		}
		restartCmd.Stdout = os.Stdout
		restartCmd.Stderr = os.Stderr

		if err := restartCmd.Run(); err != nil {
			fmt.Printf("\n⚠️  Could not restart the service: %v\n", err)
			fmt.Println("   Restart it manually: sudo systemctl restart autohost-agent")
			return nil
		}

		fmt.Println("✅")
		fmt.Println("✅ Agent updated and restarted successfully.")
	} else {
		fmt.Println("✅ Agent updated. Restart the service to apply the changes.")
	}

	return nil
}

// downloadVerifiedAsset downloads assetName from releaseURL to a temporary executable file and checks it
// against the release's checksums file. GoReleaser names that file checksums_<version>.txt, without the
// "v" of the tag. The caller removes the returned file.
func downloadVerifiedAsset(releaseURL, tag, assetName string) (string, error) {
	client := &http.Client{Timeout: 5 * time.Minute}

	sumsURL := fmt.Sprintf("%s/checksums_%s.txt", releaseURL, strings.TrimPrefix(tag, "v"))
	sums, err := httpGet(client, sumsURL, 1<<20)
	if err != nil {
		return "", fmt.Errorf("downloading checksums: %w", err)
	}
	expected, err := checksumFor(sums, assetName)
	if err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp("", assetName+"-*")
	if err != nil {
		return "", fmt.Errorf("creating temp file: %w", err)
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmpPath)
		}
	}()

	resp, err := client.Get(releaseURL + "/" + assetName)
	if err != nil {
		tmp.Close()
		return "", fmt.Errorf("downloading binary: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		tmp.Close()
		return "", fmt.Errorf("downloading binary: HTTP %d", resp.StatusCode)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		tmp.Close()
		return "", fmt.Errorf("saving binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("saving binary: %w", err)
	}
	if actual := hex.EncodeToString(h.Sum(nil)); actual != expected {
		return "", fmt.Errorf("checksum mismatch for %s: expected %s, got %s", assetName, expected, actual)
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", fmt.Errorf("chmod binary: %w", err)
	}
	ok = true
	return tmpPath, nil
}

// checksumFor returns the SHA-256 listed for assetName in a sha256sum-style file ("<hash>  <name>").
func checksumFor(sums []byte, assetName string) (string, error) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == assetName {
			sum := strings.ToLower(fields[0])
			if b, err := hex.DecodeString(sum); err != nil || len(b) != sha256.Size {
				return "", fmt.Errorf("invalid checksum for %s", assetName)
			}
			return sum, nil
		}
	}
	return "", fmt.Errorf("no checksum for %s in the release", assetName)
}

// httpGet returns the body of a 200 response, failing if it is larger than limit bytes.
func httpGet(client *http.Client, url string, limit int64) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("response larger than %d bytes", limit)
	}
	return body, nil
}

// githubBaseURL is overridden in tests.
var githubBaseURL = "https://github.com"

// fetchLatestAgentTag reads the latest release tag from the redirect of
// github.com/<repo>/releases/latest (to /releases/tag/<tag>). Unlike
// api.github.com, it is not limited to 60 anonymous requests per hour per IP.
func fetchLatestAgentTag(repo string) (string, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if strings.Contains(req.URL.Path, "/releases/tag/") {
				return http.ErrUseLastResponse
			}
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			return nil // e.g. a renamed repository
		},
	}
	resp, err := client.Head(fmt.Sprintf("%s/%s/releases/latest", githubBaseURL, repo))
	if err != nil {
		return "", err
	}
	resp.Body.Close()

	loc, err := resp.Location()
	if err != nil || !strings.Contains(loc.Path, "/releases/tag/") {
		if resp.StatusCode == http.StatusNotFound {
			return "", fmt.Errorf("repository %s not found", repo)
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 || resp.StatusCode == http.StatusOK {
			return "", fmt.Errorf("no published release found")
		}
		return "", fmt.Errorf("GitHub returned HTTP %d", resp.StatusCode)
	}
	tag, err := url.PathUnescape(path.Base(loc.Path))
	if err != nil || tag == "" || tag == "." || tag == "/" {
		return "", fmt.Errorf("unexpected release URL %q", loc.String())
	}
	return tag, nil
}

func buildMoveCmd(src, dst string) *exec.Cmd {
	if os.Geteuid() == 0 {
		return exec.Command("mv", src, dst)
	}
	return exec.Command("sudo", "mv", src, dst)
}
