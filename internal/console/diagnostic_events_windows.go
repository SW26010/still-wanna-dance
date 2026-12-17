package console

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type diagnosticEvent struct {
	ID      int `json:"id" xml:"EventID"`
	Created struct {
		Time time.Time `xml:"SystemTime,attr"`
	} `json:"-" xml:"TimeCreated"`
}

// Read only existing events. Numeric boundaries are formatted here rather
// than accepting an event expression or command from the export request.
func diagnosticEvents(ctx context.Context, channel string, input diagnosticRange) (any, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	const stamp = "2006-01-02T15:04:05.000Z"
	query := fmt.Sprintf("*[System[TimeCreated[@SystemTime>='%s' and @SystemTime<'%s'] and ((Provider[@Name='Microsoft-Windows-DNS-Client'] and (EventID=1011 or EventID=1012)) or (Provider[@Name='Microsoft-Windows-Resource-Exhaustion-Detector'] and EventID=2004))]]",
		time.UnixMilli(input.From).UTC().Format(stamp), time.UnixMilli(input.To).UTC().Format(stamp))
	data := diagnosticFields{"channel": channel}
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\WINEVT\Channels\`+channel, registry.QUERY_VALUE); err == nil {
		if enabled, _, err := key.GetIntegerValue("Enabled"); err == nil {
			data["enabled"] = enabled != 0
		}
		key.Close()
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, filepath.Join(dir, "wevtutil.exe"), "qe", channel, "/q:"+query, "/rd:true", "/c:65", "/f:xml", "/e:Events")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return data, err
	}
	if err = cmd.Start(); err != nil {
		return data, err
	}
	rows, readErr := readDiagnosticEvents(stdout)
	if readErr != nil {
		cancel()
	}
	if err = cmd.Wait(); err != nil && readErr == nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return data, syscall.Errno(exit.ExitCode())
		}
		return data, err
	}
	if readErr == nil || len(rows) > 0 {
		data["events"] = rows
	}
	return data, readErr
}

func readDiagnosticEvents(src io.Reader) ([]diagnosticFields, error) {
	limited := &io.LimitedReader{R: src, N: 4 << 20}
	decoder := xml.NewDecoder(limited)
	rows := []diagnosticFields{}
	for {
		token, err := decoder.Token()
		if limited.N == 0 {
			return rows, errDiagnosticTruncated
		}
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return rows, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "Event" {
			continue
		}
		if len(rows) == 64 {
			return rows, errDiagnosticTruncated
		}
		var event struct{ System diagnosticEvent }
		if err := decoder.DecodeElement(&event, &start); err != nil {
			return rows, err
		}
		rows = append(rows, diagnosticFields{"id": event.System.ID, "at": event.System.Created.Time})
	}
}
