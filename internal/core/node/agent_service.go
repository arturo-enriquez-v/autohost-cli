// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (c) 2026 Arturo (AutoHost)

package node

import (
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

	arch := runtime.GOARCH
	assetName := fmt.Sprintf("%s-linux-%s", agentCfg.BinName, arch)
	downloadURL := fmt.Sprintf(
		"https://github.com/%s/releases/download/%s/%s",
		agentCfg.Repo, version, assetName,
	)

	fmt.Printf("   Downloading %s...\n", downloadURL)

	tmp, err := os.CreateTemp("", agentCfg.BinName+"-*")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	resp, err := http.Get(downloadURL)
	if err != nil {
		return fmt.Errorf("downloading binary: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading binary: HTTP %d", resp.StatusCode)
	}

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return fmt.Errorf("saving binary: %w", err)
	}
	tmp.Close()

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return fmt.Errorf("chmod binary: %w", err)
	}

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
