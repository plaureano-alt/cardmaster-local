package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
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
	cmd := exec.Command(bin, "-addr", "127.0.0.1:0", "-cache-dir", t.TempDir(),
		"-upstream-origin", "http://127.0.0.1:1", "-upstream-ws", "ws://127.0.0.1:1/ws")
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
		Ready      bool     `json:"ready"`
		Port       int      `json:"port"`
		URL        string   `json:"url"`
		LANURLs    []string `json:"lan_urls"`
		InstanceID string   `json:"instance_id"`
	}
	if err := json.Unmarshal([]byte(raw), &ready); err != nil {
		t.Fatalf("invalid readiness %q: %v", raw, err)
	}
	if !ready.Ready || ready.Port <= 0 || ready.URL != fmt.Sprintf("http://127.0.0.1:%d", ready.Port) || ready.LANURLs == nil || len(ready.InstanceID) != 32 {
		t.Fatalf("invalid readiness: %+v", ready)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(ready.URL + "/api/local/status")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status endpoint returned %s", resp.Status)
	}
	var status struct {
		InstanceID string `json:"instance_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status.InstanceID != ready.InstanceID {
		t.Fatalf("status identity %q: %v", status.InstanceID, err)
	}
	_ = resp.Body.Close()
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

func TestExplicitCacheWithoutHome(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "locald")
	build := exec.Command("go", "build", "-o", bin, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build locald: %v\n%s", err, output)
	}
	cmd := exec.Command(bin, "-addr", "127.0.0.1:0", "-cache-dir", t.TempDir(),
		"-upstream-origin", "http://127.0.0.1:1", "-upstream-ws", "ws://127.0.0.1:1/ws")
	cmd.Env = append(os.Environ(), "HOME=", "XDG_CACHE_HOME=")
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
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var ready struct {
		Ready bool `json:"ready"`
	}
	if err := json.NewDecoder(stdout).Decode(&ready); err != nil || !ready.Ready {
		t.Fatalf("explicit cache failed without home: ready=%v err=%v", ready.Ready, err)
	}
	_ = stdin.Close()
}

func TestIPv6ReadinessURL(t *testing.T) {
	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 unavailable: %v", err)
	}
	_ = probe.Close()
	bin := filepath.Join(t.TempDir(), "locald")
	build := exec.Command("go", "build", "-o", bin, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build locald: %v\n%s", err, output)
	}
	cmd := exec.Command(bin, "-addr", "[::1]:0", "-cache-dir", t.TempDir(),
		"-upstream-origin", "http://127.0.0.1:1", "-upstream-ws", "ws://127.0.0.1:1/ws")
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
	defer func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var ready struct {
		Port int    `json:"port"`
		URL  string `json:"url"`
		ID   string `json:"instance_id"`
	}
	if err := json.NewDecoder(stdout).Decode(&ready); err != nil {
		t.Fatal(err)
	}
	if ready.URL != fmt.Sprintf("http://[::1]:%d", ready.Port) || len(ready.ID) != 32 {
		t.Fatalf("invalid IPv6 readiness: %+v", ready)
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(ready.URL + "/api/local/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status struct {
		ID string `json:"instance_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status.ID != ready.ID {
		t.Fatalf("IPv6 status identity %q: %v", status.ID, err)
	}
}
