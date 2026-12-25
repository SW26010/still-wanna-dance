# 核对下载文件与构建来源

从 [项目发布页](https://github.com/SW26010/still-wanna-dance/releases) 选择版本，在 **Assets** 按文件名选一个 Windows x64 便携包。默认版以 `windows-amd64-portable.zip` 结尾，内置 Mihomo 版以 `windows-amd64-portable-with-mihomo.zip` 结尾。带 **Immutable** 标记的版本在发布后锁定附件和标签，发布说明仍可编辑。

SWD 暂无 Windows 代码签名，首次启动或升级时，SmartScreen 可能提示“发布者未知”。请先核对文件。来源不明、校验值不符或安全软件报告具体威胁时，请停止运行。

## 核对 SHA256

1. 解压前优先核对整个 ZIP。若已解压或遇到启动提示，直接核对准备运行的 `SWD.exe`。
2. 在 PowerShell 中运行下面的命令，按提示粘贴文件路径。

   ```powershell
   $file = (Read-Host 'ZIP 或 SWD.exe 的路径').Trim('"')
   (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
   ```

3. 在对应版本的「查看发布验证」中找到 **发布验证** 摘要，核对版本号和文件名。64 位十六进制字符应全部一致，大小写不限。

也可查看同一版本 **Assets** 中的 `*.zip.sha256`，或打开 `*-release.json`。在 `assets` 中按 ZIP 文件名找到对应条目，默认版的 `kind` 为 `portable`，内置版为 `portable-with-mihomo`。同一条目中的 `sha256` 对应 ZIP，`executableSHA256` 对应包内的 `SWD.exe`。v4 起，`panelSHA256` 对应两版共用的 `runtime/steamvr/SWD-VR.exe`。较早的单包清单（`schemaVersion: 1`）将 EXE 的值放在顶层。`sourceRebuild`（历史版本为 `independentRebuild`）中的值属于重建程序，校验下载时请使用发行程序的 `executableSHA256`。

## 验证构建来源

SHA256 能核对文件内容。要进一步确认文件来自本仓库的发布工作流，请在已安装并登录 GitHub CLI 的环境中，对上一步选中的文件执行以下命令。

```powershell
$repoId = '1402107630'
$project = Invoke-RestMethod "https://api.github.com/repositories/$repoId" -ErrorAction Stop
if ([string]$project.id -ne $repoId -or !$project.full_name) { throw '仓库身份不符' }
$repo = $project.full_name
gh attestation verify "$file" --repo "$repo" --signer-workflow "$repo/.github/workflows/check.yml"
```

这条[验证命令](https://cli.github.com/manual/gh_attestation_verify)按仓库 ID 获取当前名称。若查询返回 404 或 410，可将查询地址换成 `https://api.github.com/repos/OWNER/REPO`，用发布页的所有者和仓库名替换 `OWNER/REPO`，保留后面的 ID 检查。遇到 GitHub 限流时请稍后再试。

迁移前签发的证明可能记录了当时的工作流路径。如果验证失败，请核对该版本的发布记录，保留仓库和工作流校验。

验证通过后，可在摘要的「构建来源证明」中核对源码提交和构建记录。部分历史版本没有来源证明或验证摘要。证明只说明构建来源，不代表程序一定安全，也不会消除 SmartScreen 提示。

## Verify a download

Download the portable ZIP from the [official release assets](https://github.com/SW26010/still-wanna-dance/releases). In PowerShell, run `Get-FileHash -LiteralPath '.\SWD.exe' -Algorithm SHA256` with the path to the ZIP or extracted executable. Compare the full hash with the matching file in the Actions summary or the release manifest. Choose the `portable` or `portable-with-mihomo` entry by ZIP filename. Its `sha256` covers the archive and its `executableSHA256` covers the enclosed `SWD.exe`. New manifests (v4) also record the shipped SteamVR executable in `panelSHA256`. Older single-edition manifests list `executableSHA256` at the top level.

SWD has no Windows code signature, so SmartScreen may show an unknown publisher. Stop if the source is unclear, the hashes differ, or a security tool reports a threat. To verify build provenance for supported releases, set `$file` to the local path and run the PowerShell block above. It resolves the current repository by ID. Older attestations may refer to the workflow path at the time of publication. If verification fails, check the original release record before trusting the file.
