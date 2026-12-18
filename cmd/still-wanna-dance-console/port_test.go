package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"still-wanna-dance/internal/apppaths"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/console"
	"still-wanna-dance/internal/desktop"
)

func TestRestartPortFallsBackWhenOccupied(t *testing.T) {
	blocker, err := net.Listen("tcp4", desktop.WebUIIP+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	preferred := preferredConsoleAddress(desktop.Address, blocker.Addr().(*net.TCPAddr).Port)
	if preferred != blocker.Addr().String() {
		t.Fatal("wrong restart address", preferred)
	}
	listener, err := listenConsole(preferred, true)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if listener.Addr().String() == preferred || listener.Addr().(*net.TCPAddr).IP.String() != desktop.WebUIIP {
		t.Fatal("unexpected fallback", listener.Addr())
	}
}

// Isolated configurations without accepted terms never start the gateway.
func TestApplicationDefaultPortAndFallback(t *testing.T) {
	config := preparePortTestConfig(t)
	blocker, err := net.Listen("tcp4", desktop.Address)
	if err == nil {
		defer blocker.Close()
	}
	app := startPortTestApp(t, config)
	if !strings.HasPrefix(app.address, "127.83.87.68:") {
		t.Fatal("expected a temporary port on the WebUI address", app.address)
	}
	app.stop(t)
	if _, err := os.Stat(apppaths.ForConfig(config).State("webui-port")); !os.IsNotExist(err) {
		t.Fatal("unexpected port hint", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-config", config, "-no-tray", "-no-open", "-listen", desktop.Address)
	cmd.Env = append(os.Environ(), "SWD_RESTART_TEST_APP=1")
	configureRestartCommand(cmd)
	output, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !strings.Contains(string(output), desktop.Address) {
		t.Fatalf("explicit occupied port did not fail: %v\n%s", err, output)
	}
	if blocker == nil {
		t.Log("default port unavailable, verified automatic fallback and explicit conflict only")
		return
	}
	blocker.Close()
	next := startPortTestApp(t, config)
	if next.address != "127.83.87.68" {
		t.Fatal("fresh launch did not return to the default URL", next.address)
	}
	next.stop(t)
}

func preparePortTestConfig(t *testing.T) string {
	t.Helper()
	config := filepath.Join(t.TempDir(), "config.json")
	work, err := cacheproxy.OpenWorkDirectory(startupWorkForTest(t, config), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := console.New(config, "127.0.0.1:0", work)
	if err != nil {
		work.Close()
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		work.Close()
		t.Fatal(err)
	}
	if err := work.Close(); err != nil {
		t.Fatal(err)
	}
	return config
}

type portTestApp struct {
	cmd     *exec.Cmd
	done    chan struct{}
	err     error
	output  *os.File
	address string
	token   string
	client  *http.Client
}

func startPortTestApp(t *testing.T, config string, options ...string) *portTestApp {
	t.Helper()
	output, err := os.Create(filepath.Join(t.TempDir(), "output.log"))
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-config", config, "-no-tray", "-no-open"}, options...)
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "SWD_RESTART_TEST_APP=1")
	cmd.Stdout, cmd.Stderr = output, output
	configureRestartCommand(cmd)
	if err := cmd.Start(); err != nil {
		output.Close()
		t.Fatal(err)
	}
	app := &portTestApp{cmd: cmd, done: make(chan struct{}), output: output, client: &http.Client{Timeout: time.Second}}
	go func() { app.err = cmd.Wait(); close(app.done) }()
	t.Cleanup(func() {
		select {
		case <-app.done:
		default:
			_ = cmd.Process.Kill()
			<-app.done
		}
		app.client.CloseIdleConnections()
		output.Close()
	})

	tokenPattern := regexp.MustCompile(`name="swd-token"\s+content="([a-f0-9]+)"`)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-app.done:
			data, _ := os.ReadFile(output.Name())
			t.Fatalf("application exited during startup: %v\n%s", app.err, data)
		default:
		}
		data, _ := os.ReadFile(output.Name())
		if url := consoleURLPattern.Find(data); len(url) > 0 {
			app.address = strings.TrimPrefix(string(url), "http://")
			response, err := app.client.Get(string(url) + "/")
			if err == nil {
				body, _ := io.ReadAll(response.Body)
				response.Body.Close()
				if match := tokenPattern.FindSubmatch(body); len(match) == 2 {
					app.token = string(match[1])
					return app
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	data, _ := os.ReadFile(output.Name())
	t.Fatalf("application startup timed out:\n%s", data)
	return nil
}

func (app *portTestApp) stop(t *testing.T) {
	t.Helper()
	request, err := http.NewRequest("POST", "http://"+app.address+"/api/exit", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-SWD-Token", app.token)
	request.Header.Set("Origin", "http://"+app.address)
	response, err := app.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("exit failed", response.Status)
	}
	select {
	case <-app.done:
		if app.err != nil {
			t.Fatal("application exit failed", app.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("application did not exit")
	}
}
