package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/masapico/minihub/internal/config"
)

// Run the actual startup path in a subprocess with its own flags and signals.
func TestTransportServerProcess(t *testing.T) {
	path := os.Getenv("MINIHUB_TRANSPORT_TEST_CONFIG")
	if path == "" {
		return
	}
	os.Args = []string{"minihub", "-config", path}
	flag.CommandLine = flag.NewFlagSet("minihub", flag.ContinueOnError)
	if err := run(); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func transportCommand(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestTransportServerProcess$")
	cmd.Env = append(os.Environ(), "MINIHUB_TRANSPORT_TEST_CONFIG="+path)
	return cmd
}

func writeTransportConfig(t *testing.T, dir string, cfg config.Config) string {
	t.Helper()
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "minihub.json")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHTTPStartupAndSecureCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		name := "http"
		if secure {
			name = "http-secure-cookie"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			reservation, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := reservation.Addr().String()
			if err := reservation.Close(); err != nil {
				t.Fatal(err)
			}
			cfg := config.Defaults()
			cfg.Server.ListenAddress, cfg.Server.DataDir = addr, filepath.Join(dir, "data")
			cfg.Server.SecureCookie = secure
			cfg.InitialAdmin = &config.InitialAdmin{ID: "admin", Name: "Admin", Password: "transport-test-password"}
			cfg.Notifications.OSNotificationsEnabled = false
			path := writeTransportConfig(t, dir, cfg)
			cmd := transportCommand(t, path)
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			finished := false
			t.Cleanup(func() {
				if !finished {
					_ = cmd.Process.Kill()
					<-done
				}
			})
			client := &http.Client{Timeout: time.Second}
			base := "http://" + addr
			ready := false
			for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
				select {
				case err := <-done:
					finished = true
					t.Fatalf("server exited: %v %s", err, output.String())
				default:
				}
				response, err := client.Get(base + "/login")
				if err == nil {
					response.Body.Close()
					if response.StatusCode == 200 {
						ready = true
						break
					}
				}
				time.Sleep(25 * time.Millisecond)
			}
			if !ready {
				t.Fatal("server did not become ready")
			}
			response, err := client.Post(base+"/api/auth/login", "application/json", strings.NewReader(`{"userId":"admin","password":"transport-test-password"}`))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil || response.StatusCode != 200 {
				t.Fatalf("login: %v %d %s", err, response.StatusCode, body)
			}
			cookies := response.Cookies()
			if len(cookies) != 1 || cookies[0].Secure != secure {
				t.Fatalf("wrong cookies: %+v", cookies)
			}
			request, _ := http.NewRequest(http.MethodGet, base+"/", nil)
			request.AddCookie(cookies[0])
			page, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			pageBody, err := io.ReadAll(page.Body)
			page.Body.Close()
			if err != nil || !bytes.Contains(pageBody, []byte(`data-os-notifications-enabled="false"`)) {
				t.Fatalf("setting not propagated: %v", err)
			}
			if got := page.Header.Get("Strict-Transport-Security"); secure && got == "" || !secure && got != "" {
				t.Fatalf("unexpected HSTS header for secure=%v: %q", secure, got)
			}
			dialer := websocket.Dialer{HandshakeTimeout: time.Second}
			conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/realtime", http.Header{"Cookie": {cookies[0].String()}, "Origin": {base}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if runtime.GOOS == "windows" {
				if err := stopServer([]string{"-config", path, "-wait", "15s"}); err != nil {
					t.Fatal(err)
				}
			} else if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				finished = true
				if err != nil {
					t.Fatalf("shutdown: %v %s", err, output.String())
				}
			case <-time.After(15 * time.Second):
				t.Fatal("shutdown timed out")
			}
			conn.SetReadDeadline(time.Now().Add(time.Second))
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
						t.Fatal("shutdown did not close WebSocket")
					}
					break
				}
			}
			log, err := os.ReadFile(filepath.Join(cfg.Server.DataDir, "server.log"))
			if err != nil || !bytes.Contains(log, []byte(`"scheme":"http"`)) {
				t.Fatalf("scheme missing from log: %v", err)
			}
		})
	}
}

func TestEnabledLegacyTLSStopsBeforeStorageInitialization(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.DataDir = filepath.Join(t.TempDir(), "unused-data")
	cfg.Server.LegacyTLS = json.RawMessage(`{"enabled":true,"certFile":"missing.crt","keyFile":"missing.key"}`)
	path := writeTransportConfig(t, dir, cfg)
	output, err := transportCommand(t, path).CombinedOutput()
	if err == nil || !bytes.Contains(output, []byte("server.tls has been removed")) {
		t.Fatalf("unexpected startup: %v %s", err, output)
	}
	if _, err := os.Stat(cfg.Server.DataDir); !os.IsNotExist(err) {
		t.Fatal("invalid TLS config touched storage")
	}
}
