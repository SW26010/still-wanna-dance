package console

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/buildinfo"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/desktop"
	"still-wanna-dance/internal/upstreamcheck"
)

type diagnosticRange struct {
	From int64  `json:"from"`
	To   int64  `json:"to"`
	Note string `json:"note"`
}
type diagnosticSnapshots struct {
	calibration    []byte
	gameResolution *gameResolution
	environment    *diagnosticEnvironment
}
type diagnosticSource struct {
	Name      string   `json:"name"`
	Records   int64    `json:"records"`
	Files     int      `json:"files"`
	FirstAt   int64    `json:"firstAt,omitempty"`
	LastAt    int64    `json:"lastAt,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
	Issues    []string `json:"issues,omitempty"`
}

func (c *Console) serveDiagnosticExport(w http.ResponseWriter, r *http.Request) {
	var input diagnosticRange
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decodeRequest(decoder, &input); err != nil || input.From <= 0 || input.To <= input.From || input.To > time.Now().Add(time.Minute).UnixMilli() || len(input.Note) > 6000 {
		http.Error(w, "请选择有效的起止时间；问题说明最多 2000 字。", http.StatusBadRequest)
		return
	}
	// Only the native dialog may supply a destination or authorize replacement.
	path, err := c.editor.pickPath(r.Context(), desktop.PathDialog{
		Mode: "save-zip", Title: "导出诊断包",
		Initial: time.Now().Format("swd-diagnostics-20060102-150405.zip"),
	}, true)
	if err != nil {
		preserveResponseFault(w, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if path == "" {
		preserveResponseFault(w, context.Canceled)
		writeJSON(w, map[string]bool{"canceled": true})
		return
	}
	if !strings.EqualFold(filepath.Ext(path), ".zip") {
		http.Error(w, "请使用 .zip 扩展名保存诊断包。", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	// Stage beside the destination, including when it is on a different volume.
	file, err := os.CreateTemp(filepath.Dir(path), ".swd-diagnostics-*.tmp")
	if err != nil {
		preserveResponseFault(w, err)
		http.Error(w, "无法在所选位置创建诊断包，请检查写入权限或更换位置。", http.StatusInternalServerError)
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	c.mu.Lock()
	database, vrcDir := c.settings.DatabasePath, c.settings.effectiveVRChatLogDir()
	logDir := c.files().LogDir
	diagnostics := c.networkDiagnostics
	resolution := c.gameResolution
	store := c.store
	environment, targets := c.diagnosticEnvironmentLocked()
	c.mu.Unlock()
	snapshots := diagnosticSnapshots{calibration: diagnosticCalibration(diagnostics), gameResolution: resolution, environment: environment}
	if c.fileLogStatus != nil {
		environment.Policy["logWriteError"] = c.fileLogStatus() != ""
	}
	environment.collect(ctx, input, targets, diagnostics)
	var requests *cacheproxy.RequestHistory
	if store != nil {
		requests = store.History()
	} else {
		requests = cacheproxy.NewRequestHistory(database)
		defer requests.Close()
	}
	sources, err := writeDiagnosticArchive(ctx, file, input, requests, logDir, vrcDir, snapshots)
	if err != nil {
		preserveResponseFault(w, err)
		http.Error(w, "诊断包生成失败，请重试或缩短时间范围", 500)
		return
	}
	if err = file.Sync(); err == nil {
		err = file.Close()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		preserveResponseFault(w, err)
		http.Error(w, "诊断包未保存，请检查可用空间和文件占用情况，或更换保存位置。", http.StatusInternalServerError)
		return
	}
	partial := false
	for _, s := range sources {
		partial = partial || len(s.Issues) > 0
	}
	writeJSON(w, map[string]any{"path": path, "partial": partial})
}

// Only borrow an existing snapshot. Never initialize diagnostics, start a run,
// subscribe to its changes, or wait for an in-progress measurement.
func diagnosticCalibration(n *networkDiagnostics) []byte {
	if n == nil {
		return nil
	}
	status, _ := n.calibrationSnapshot()
	if status.Run == 0 {
		return nil
	}
	data, err := json.MarshalIndent(struct {
		CollectedAt time.Time                       `json:"collectedAt"`
		Scope       string                          `json:"scope"`
		Status      upstreamcheck.CalibrationStatus `json:"status"`
	}{time.Now(), "Existing in-process snapshot; not filtered by the selected time range or a complete measurement history.", status}, "", "  ")
	if err != nil {
		return nil
	}
	return data
}

func writeDiagnosticArchive(ctx context.Context, w io.Writer, input diagnosticRange, history *cacheproxy.RequestHistory, logDir, vrcDir string, snapshots diagnosticSnapshots) ([]diagnosticSource, error) {
	z := zip.NewWriter(w)
	write := func(name string, data []byte) error {
		entry, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	}
	source := diagnosticSource{Name: "requests"}
	entry, err := z.Create("requests.jsonl")
	if err != nil {
		return nil, err
	}
	bounds, err := history.ExportWithBounds(ctx, input.From, input.To, entry)
	source.Records, source.FirstAt, source.LastAt = bounds.Records, bounds.FirstAt, bounds.LastAt
	if err != nil {
		source.Issues = append(source.Issues, err.Error())
	}
	source.Files = 1
	sources := []diagnosticSource{source}
	for _, kind := range []struct{ name, dir string }{{"swd", logDir}, {"vrc", vrcDir}} {
		result, err := collectDiagnosticLogs(ctx, z, kind.name, kind.dir, input)
		if err != nil {
			return nil, err
		}
		sources = append(sources, result)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Note) != "" {
		if err := write("用户说明.txt", []byte(input.Note)); err != nil {
			return nil, err
		}
	}
	if len(snapshots.calibration) > 0 {
		if err := write("network-calibration.json", snapshots.calibration); err != nil {
			return nil, err
		}
		sources = append(sources, diagnosticSource{Name: "network-calibration", Records: 1, Files: 1})
	}
	if env := snapshots.environment; env != nil {
		source := diagnosticSource{Name: "environment", Issues: env.issues()}
		data, err := json.MarshalIndent(env, "", "  ")
		if err != nil {
			source.Issues = append(source.Issues, "环境摘要生成失败")
		} else {
			if err := write("environment.json", data); err != nil {
				return nil, err
			}
			source.Records, source.Files = 1, 1
		}
		sources = append(sources, source)
	}
	manifest := struct {
		Build          buildinfo.Info     `json:"build"`
		Range          diagnosticRange    `json:"range"`
		CollectedAt    time.Time          `json:"collectedAt"`
		VRCTimeZone    string             `json:"vrcTimeZone"`
		Sources        []diagnosticSource `json:"sources"`
		GameResolution *gameResolution    `json:"gameResolution,omitempty"`
	}{buildinfo.Current(), diagnosticRange{From: input.From, To: input.To}, time.Now(), time.Local.String(), sources, snapshots.gameResolution}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err = write("manifest.json", data); err != nil {
		return nil, err
	}
	explanation := fmt.Sprintf("时间范围：[ %s, %s )，包含开始、不包含结束。\n数据库按请求到达时间筛选，保留读取快照时的字段，null 完成时间表示尚无结束记录；时间戳为 Unix 毫秒。\nSWD 按记录内的时区解析；VRC 无时区时间按本机时区 %s 解释，无法还原历史时区变更。\n各来源分别读取，不构成跨来源的原子快照；文件只读取打开时的大小，不等待后续日志。\n无匹配记录不证明期间没有活动，日志级别、保留清理和读取失败都可能影响结果；详见 manifest.json。\n资料未自动脱敏，可能包含本机路径、玩家、房间和链接信息，分享前请检查。\n", time.UnixMilli(input.From).Format(time.RFC3339), time.UnixMilli(input.To).Format(time.RFC3339), time.Local)
	explanation += "manifest.json 各来源的 firstAt、lastAt 为本次实际导出记录的最早、最晚时间（Unix 毫秒）。二者之间可能有缺口；truncated 表示读取中途截断。\n"
	if snapshots.environment != nil {
		explanation += "environment.json 记录导出时的系统、网络、游戏接入、日志与保留策略，以及本次运行已有的请求和连通性观测。只有系统事件按所选时段筛选。请按各自的时间解读，不能据此还原故障当时的环境。\n检查项标有采集时间和状态；不可用、超时或部分读取不表示没有问题。网络接口编号仅在此文件内有效，当前选路不代表实际连接路径，相关进程存在不表示正在加速。\n"
	}
	if snapshots.gameResolution != nil {
		explanation += "manifest.json 中的 gameResolution 为导出时最近一次系统解析快照，不受所选时间范围限制。result 是单次结果，issue 是复查确认后仍未恢复的异常。\n"
	}
	if err = write("说明.txt", []byte(explanation)); err != nil {
		return nil, err
	}
	return sources, z.Close()
}

func diagnosticTimestamp(line string, vrc bool) (time.Time, bool) {
	if vrc {
		if len(line) < 19 {
			return time.Time{}, false
		}
		t, err := time.ParseInLocation("2006.01.02 15:04:05", line[:19], time.Local)
		return t, err == nil
	}
	// Retained releases used JSON lines before the structured text format.
	if strings.HasPrefix(line, "{") {
		var record struct {
			Time time.Time `json:"time"`
		}
		err := json.Unmarshal([]byte(line), &record)
		return record.Time, err == nil && !record.Time.IsZero()
	}
	stamp, _, _ := strings.Cut(line, " ")
	t, err := time.Parse(time.RFC3339Nano, stamp)
	return t, err == nil
}

func collectDiagnosticLogs(ctx context.Context, z *zip.Writer, kind, dir string, input diagnosticRange) (diagnosticSource, error) {
	result := diagnosticSource{Name: kind}
	root, err := os.OpenRoot(dir)
	if err != nil {
		result.Issues = append(result.Issues, err.Error())
		return result, nil
	}
	defer root.Close()
	folder, err := root.Open(".")
	if err != nil {
		result.Issues = append(result.Issues, err.Error())
		return result, nil
	}
	defer folder.Close()
	entries, err := folder.ReadDir(-1)
	if err != nil {
		result.Issues = append(result.Issues, err.Error())
		return result, nil
	}
	candidates := 0
	for _, e := range entries {
		name := e.Name()
		vrc := kind == "vrc"
		if (!vrc && !applog.IsLogFile(name)) || (vrc && (!strings.HasPrefix(name, "output_log_") || !strings.HasSuffix(name, ".txt"))) {
			continue
		}
		candidates++
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !e.Type().IsRegular() {
			result.Issues = append(result.Issues, name+": 非普通文件，已跳过")
			continue
		}
		f, err := root.Open(name)
		if err != nil {
			result.Issues = append(result.Issues, err.Error())
			continue
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			result.Issues = append(result.Issues, err.Error())
			continue
		}
		reader := &io.LimitedReader{R: f, N: info.Size()}
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64*1024), 4<<20)
		selected, known := false, false
		var output io.Writer
		unparsed := 0
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				f.Close()
				return result, err
			}
			line := scanner.Text()
			stamp, ok := diagnosticTimestamp(line, vrc)
			if ok {
				known = true
				selected = stamp.UnixMilli() >= input.From && stamp.UnixMilli() < input.To
			} else if !vrc || !known {
				unparsed++
				selected = false
			}
			if !selected {
				continue
			}
			if output == nil {
				output, err = z.Create(kind + "/" + name)
				if err != nil {
					f.Close()
					return result, err
				}
				result.Files++
			}
			if _, err = fmt.Fprintln(output, line); err != nil {
				f.Close()
				return result, err
			}
			if ok {
				result.Records++
				if result.FirstAt == 0 || stamp.UnixMilli() < result.FirstAt {
					result.FirstAt = stamp.UnixMilli()
				}
				result.LastAt = max(result.LastAt, stamp.UnixMilli())
			}
		}
		readErr := scanner.Err()
		f.Close()
		if readErr != nil {
			result.Truncated = true
			result.Issues = append(result.Issues, name+": "+readErr.Error())
		} else if reader.N > 0 {
			result.Truncated = true
			result.Issues = append(result.Issues, name+": 读取期间文件缩短")
		}
		if unparsed > 0 {
			result.Issues = append(result.Issues, fmt.Sprintf("%s: %d 行无法确定时间，已跳过", name, unparsed))
		}
	}
	if candidates == 0 {
		result.Issues = append(result.Issues, "未找到日志文件")
	}
	return result, nil
}
