# HEAD 瞬态拒绝回退验证（2026-12-13）

本轮针对[有限近期统计验证](history-bounded-reads-20261115.md#保留的失败与验证边界)保留的 2026-11-15 整包 HEAD 失败：`TestPlaybackAPIStreamsAndReusesVideoCache` 第三个请求（HEAD）得到 `502 / video metadata unavailable`，预期 200。受控复现确认了与之高度吻合的故障机制，本轮据此实施修复与验证；因原始日志未记录当次错误码，归因按机制结论而非日志直接证据表述。基线为主干 `c93cb41b` 的工作区修改。同日[HEAD 元数据与下载解耦](head-metadata-20261115.md)修复的是冷 HEAD 多余回源与容量 503；本轮 502 与其不同因，沿用其建立的独立元数据路径，不改变该轮任何行为。

## 归因

- 原始日志（`artifacts/history-packages-20261115.log`）记录的是：第三个请求（HEAD）得到 502，同资源随后毫秒级进入 index 阶段；日志未记录当次的打开错误码与重命名起止时间，"与发布提交重叠"是日志时间线上的推断，不是直接记录。
- 机制由探针与受控复现确认：`commitPreparedPublication`（`publication_admission.go`）以 `os.Rename` 替换已发布路径名，Windows 上即 `MoveFileEx` 事务窗口；窗口期间对目标路径的并发 `os.Open` 瞬态失败。探针（忽略目录 `artifacts/head-rename-probe/`，含 `surface/` 错误形态与 `listing/` 目录枚举对照）在 create 模式下 177,525 次打开中：`ERROR_SHARING_VIOLATION`(32) 17,643 次、`ERROR_ACCESS_DENIED`(5) 1,333 次、`ERROR_FILE_NOT_FOUND` 91,305 次、成功 67,244 次；rename 侧 18,805 次 "Access is denied"。表面探针确认真实打开错误可经 `errors.Is(err, windows.ERROR_*)` 匹配，且 `PathError`／`LinkError` 包装形态同样可匹配。
- `serveVideoHEAD` 的失败过滤只容忍 `os.ErrNotExist` 与 `errInvalidCache`，上述两类瞬态拒绝落入 `cacheErrorStatus` 默认分支映射为 502。修复前受控复现 10/10 得到相同 502 签名：受控复现确认可导致相同故障，与历史失败高度吻合；因当次错误码未被记录，归因按机制结论而非日志直接证据表述。

## 修复范围

- `internal/cacheproxy/file_refusal_windows.go`（新增）：`transientFileRefusal` 仅按错误码匹配——errno 32／5（含包装形态）在 HEAD 上一律落入 MISS；重命名窗口竞争与同错误码的持久拒绝（如 ACL 永久拒绝）在此不可区分，取舍与依据写在文件注释中。GET 与 worker 路径保留严格的打开错误上报，未新增重试或状态判断。
- `internal/cacheproxy/file_refusal_other.go`（新增，`!windows`）：POSIX 重命名对读者原子替换路径名，不存在瞬态拒绝，恒为 false。
- `internal/cacheproxy/media_headers.go`：`serveVideoHEAD` 对上述集合命中的拒绝改为落入 MISS，用解析得到的大小响应——发布在重命名前已做 MD5 校验，该大小为权威；与 not-exist 路径的响应形态一致。未新增重试、定时或后台策略；GET 与 worker 路径不变，本轮未观察到其失败。

## 验证

Windows amd64、Go 1.27.3。回归测试位于 `internal/cacheproxy/media_headers_windows_test.go`：分类测试固定瞬态／持久集合；`TestHeadDuringPublicationRenameStaysAvailable` 用受控重命名风暴（写临时文件并反复 `os.Rename` 到已发布路径，重命名失败仅容忍瞬态集合）并发 300 次 HEAD，全部要求 200。

| 检查 | 结果与证据 |
| --- | --- |
| 修复前受控复现 | 仅暂存 `media_headers.go` 的修复后重跑 10/10 失败，均为 `got 502 "video metadata unavailable"`，与 2026-11-15 签名一致；日志 `artifacts/prefix-repro-20261213.log`（修复移除后重跑的归档，非 11 月原始输出） |
| 修复后新测试 | 普通模式 5/5、20/20 通过（`artifacts/phase2-diag.log`、`newtests-count20-20261213.log`）；官方入口（`with-test-temp.ps1` + `go-patches.mjs`、`no_easytier`）×10 通过（2.579 秒，`artifacts/entry-newtests-redirect-20261213.log`） |
| 原失败用例 | `TestPlaybackAPIStreamsAndReusesVideoCache` 普通模式 ×50 通过（10.144 秒）；官方入口 ×50 通过（10.201 秒，`artifacts/entry-original-redirect-20261213.log`） |
| 整包（原失败环境） | `go test ./internal/cacheproxy -count=1` 通过（314.849 秒，`artifacts/full-package-20261213.log`） |
| 构建与静态检查 | `go build ./internal/... ./cmd/...` 通过（`artifacts/repo-build-20261213.log`）；`go vet ./internal/cacheproxy` 与变更文件 gofmt 通过 |

入口模式说明：`with-test-temp.ps1` 默认把 `artifacts/_tmp/<随机标识>` 设为子进程 `TEMP`；在 DSH 扩权会话中该工作区临时根使夹具初始化即报 `Access is denied`，原始失败保留在 `artifacts/entry-newtests-20261213.log`、`entry-original-20261213.log`，与仓库已记录的沙箱类文件限制同族（见 [video-import-recovery](video-import-recovery-20261030.md)、[cache-capacity-validation](cache-capacity-validation.md) 等先例）。`no_easytier` 标签、node／`go-patches.mjs` 依赖补丁链路单独运行均通过；经 wrapper 自带的 `SWD_TEST_TEMP_ROOT` 把临时根改到工作区之外后，官方入口两项检查如上通过。此次同时改变了 Go 测试 EXE 与夹具数据的位置，未单独验证普通桌面会话。后来固定数据目录的对照表明，普通桌面启动继承低完整性标签的 EXE 也能复现父目录查询被拒，见[开发命令中的 Windows 临时目录说明](../development.md#开发命令)。

## 验证边界

- `!windows` 桩未经编译验证：本环境 GOOS=linux 交叉构建因 scoop 工具链缺内部包不可用，CI 仅 Windows。桩为恒 false 的三行实现，风险限于未来非 Windows 构建。
- 受限会话（未扩权）中 `filepath.EvalSymlinks` 对工作区父目录组件的 `FindFirstFile` 精确形态被拒，导致所有 `setup()` 夹具在建立数据库处失败；ACL 诊断定位为用户主目录（`%USERPROFILE%`）下的应用包权限项，修复超出授权根，未做 ACL 更改，报告在忽略目录 `artifacts/sandbox-acl-recovery/`。本轮全部验证在扩权命令下完成。
- 新测试修复后首轮曾整批失败，原因是测试自身清理顺序：`defer os.Remove(tmp)` 先于写协程停止执行，使其 `os.Rename` 撞上 `ERROR_FILE_NOT_FOUND`（持久集合，按设计报错）。已改为 `sync.Once` 的 stop（先停写协程再删除临时文件）；属测试实现问题，产品行为未变。
- 本轮未启动 VRChat，未修改 hosts，没有新增必须由实机判断的场景；受控探针与夹具只覆盖 Windows 重命名事务窗口行为。
