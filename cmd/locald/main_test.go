package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestReadinessAndStdinShutdown(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "locald")
	build := exec.Command("go", "build", "-o", bin, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build locald: %v\n%s", err, output)
	}
	cmd := exec.Command(bin, "-addr", "127.0.0.1:0", "-cache-dir", t.TempDir())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	line := make(chan string, 1)
	go func() {
		text, _ := bufio.NewReader(stdout).ReadString('\n')
		line <- text
	}()
	var raw string
	select {
	case raw = <-line:
	case <-time.After(10 * time.Second):
		t.Fatal("readiness timed out")
	}
	var ready struct {
		Ready   bool     `json:"ready"`
		Port    int      `json:"port"`
		URL     string   `json:"url"`
		LANURLs []string `json:"lan_urls"`
	}
	if err := json.Unmarshal([]byte(raw), &ready); err != nil {
		t.Fatalf("invalid readiness %q: %v", raw, err)
	}
	if !ready.Ready || ready.Port <= 0 || ready.URL != fmt.Sprintf("http://127.0.0.1:%d", ready.Port) || ready.LANURLs == nil {
		t.Fatalf("invalid readiness: %+v", ready)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(ready.URL + "/api/local/status")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status endpoint returned %s", resp.Status)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exit after stdin EOF: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("locald did not exit after stdin EOF")
	}
}
