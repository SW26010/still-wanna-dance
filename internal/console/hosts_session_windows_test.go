package console

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestHostsElevationPreservesNativeShellErrors(t *testing.T) {
	// A missing executable produces ERROR_FILE_NOT_FOUND before any UAC prompt.
	// Classify that native code as cancellation in this probe so the production
	// shell-launch path must retain the code, not merely its localized message.
	// The normal cancellation code and real UAC remain covered separately.
	script := hostsElevationScript(filepath.Join(t.TempDir(), "missing 'helper.exe"), hostsPipePrefix+"01234567890123456789012345678901", os.Getpid())
	const predicate = "$e.NativeErrorCode -eq 1223"
	if strings.Count(script, predicate) != 1 {
		t.Fatal("native error classifier not found")
	}
	script = strings.Replace(script, predicate, "$e.NativeErrorCode -eq 2", 1)
	cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, processErr := cmd.CombinedOutput()
	if _, err := hostsElevationResult(out, processErr); !errors.Is(err, errHostsAuthorizationCanceled) {
		t.Fatalf("native shell error code was lost: %v output=%q", err, out)
	}
}

func TestHostsElevationClassifiesOnlyNativeCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, launch     string
		canceled, failed bool
	}{
		{"success", "[pscustomobject]@{Id=42}", false, false},
		{"canceled", "throw [System.ComponentModel.Win32Exception]::new(1223, 'fixture canceled')", true, true},
		{"wrapped cancellation", "throw [System.InvalidOperationException]::new('fixture wrapper', [System.ComponentModel.Win32Exception]::new(1223, 'fixture canceled'))", true, true},
		{"access denied", "throw [System.ComponentModel.Win32Exception]::new(5, 'fixture denied')", false, true},
		{"ambiguous message", "throw '可能取消了 UAC'", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Replace only the native launch expression, retaining setup and the
			// real classifier without launching a process or a UAC prompt.
			script := hostsElevationScript("fixture.exe", hostsPipePrefix+"01234567890123456789012345678901", os.Getpid())
			const launch = "[System.Diagnostics.Process]::Start($startInfo)"
			if strings.Count(script, launch) != 1 {
				t.Fatal("native launch expression not found")
			}
			script = strings.Replace(script, launch, "(& { "+tc.launch+" })", 1)
			cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			out, processErr := cmd.CombinedOutput()
			pid, err := hostsElevationResult(out, processErr)
			if (err != nil) != tc.failed || errors.Is(err, errHostsAuthorizationCanceled) != tc.canceled || !tc.failed && pid != 42 {
				t.Fatalf("pid=%d err=%v output=%q", pid, err, out)
			}
			if tc.name == "access denied" || tc.canceled {
				want := windows.ERROR_ACCESS_DENIED
				if tc.canceled {
					want = windows.ERROR_CANCELLED
				}
				if detail, ok := errors.AsType[*hostsFailure](err); !ok || detail.code == nil || *detail.code != want {
					t.Fatalf("native authorization code %d lost: %v", want, err)
				}
			}
		})
	}
	if _, err := hostsElevationResult(nil, context.Canceled); errors.Is(err, errHostsAuthorizationCanceled) {
		t.Fatal("application shutdown mistaken for UAC cancellation")
	}
}

func TestHostsSessionChildProcess(t *testing.T) {
	pipe := os.Getenv("SWD_TEST_HOSTS_PIPE")
	if pipe == "" {
		return
	}
	parent, _ := strconv.ParseUint(os.Getenv("SWD_TEST_HOSTS_PARENT"), 10, 32)
	conn, err := dialHostsParent(pipe, uint32(parent))
	if err == nil {
		err = serveHostsSession(conn, os.Getenv("SWD_TEST_HOSTS_FILE"), func() {})
	}
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestWindowsHostsAuthorizationEndsOnLaunchFailure(t *testing.T) {
	lifecycle := newApplicationLifecycle()
	for _, failure := range []error{errHostsAuthorizationCanceled, errors.New("launch failed"), context.Canceled} {
		_, err := connectHostsSession(t.Context(), lifecycle.setAuthorizing, func(context.Context, string) (uint32, error) {
			if pending, _ := lifecycle.authorizationSnapshot(); pending == "" {
				t.Fatal("missing wait during elevation")
			}
			return 0, failure
		})
		if pending, _ := lifecycle.authorizationSnapshot(); pending != "" || !errors.Is(err, failure) {
			t.Fatalf("pending=%q, err=%v, want cleared wait and %v", pending, err, failure)
		}
	}
}

func TestWindowsHostsSessionRealProcessAndPipe(t *testing.T) {
	for _, restore := range []bool{false, true} {
		for _, disconnect := range []bool{false, true} {
			path, launches := hostsFixture(t, hostsBaseline), 0
			var child *exec.Cmd
			done := make(chan error, 1)
			var waits []bool
			h := newHostsController(path, func(ctx context.Context) (hostsConnection, error) {
				return connectHostsSession(ctx, func(waiting bool) { waits = append(waits, waiting) }, func(ctx context.Context, pipe string) (uint32, error) {
					launches++
					child = exec.Command(os.Args[0], "-test.run=^TestHostsSessionChildProcess$")
					child.Env = append(os.Environ(), "SWD_TEST_HOSTS_PIPE="+pipe, "SWD_TEST_HOSTS_FILE="+path, "SWD_TEST_HOSTS_PARENT="+strconv.Itoa(os.Getpid()))
					if err := child.Start(); err != nil {
						return 0, err
					}
					go func() { done <- child.Wait() }()
					return uint32(child.Process.Pid), nil
				})
			})
			if err := h.change("enable", restore); err != nil {
				t.Fatal(err)
			}
			if err := h.change("enable", restore); err != nil {
				t.Fatal(err)
			}
			if len(waits) != 2 || !waits[0] || waits[1] {
				t.Fatalf("expected one authorization across both changes, got %v", waits)
			}
			if disconnect {
				if err := h.session.close(); err != nil {
					t.Fatal(err)
				}
			} else if err := h.close(restore); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(15 * time.Second):
				child.Process.Kill()
				t.Fatal("helper did not exit")
			}
			if (readHostsFixture(t, path) == hostsBaseline) != restore || launches != 1 {
				t.Fatalf("restore=%v disconnect=%v launches=%d", restore, disconnect, launches)
			}
			h.cancel()
		}
	}
}

func TestWindowsHostsPipeRejectsWrongParentAndInvalidNames(t *testing.T) {
	for _, pipe := range []string{`\\remote\pipe\SWD-hosts-01234567890123456789012345678901`, hostsPipePrefix + "bad"} {
		if conn, err := dialHostsParent(pipe, uint32(os.Getpid())); err == nil {
			conn.Close()
			t.Fatal("invalid pipe accepted")
		}
	}
	pipe := hostsPipePrefix + "01234567890123456789012345678901"
	name, err := windows.UTF16PtrFromString(pipe)
	if err != nil {
		t.Fatal(err)
	}
	// This native pipe is connectable immediately. The rejected client only
	// checks the kernel-reported PID; no data transfer or asynchronous Accept is
	// needed, and cleanup cannot race Accept with the immediate disconnect.
	l, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX, windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, 1, 0, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := windows.CloseHandle(l); err != nil {
			t.Error(err)
		}
	}()
	if conn, err := dialHostsParent(pipe, uint32(os.Getpid()+1)); err == nil {
		conn.Close()
		t.Fatal("wrong server process accepted")
	} else if err.Error() != "hosts 助手连接的进程身份不匹配" {
		t.Fatalf("peer identity was not checked: %v", err)
	}
}
