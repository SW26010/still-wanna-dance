# 核对下载文件与构建来源

从 [SW26010/still-wanna-dance 的 Releases](https://github.com/SW26010/still-wanna-dance/releases) 选择版本，在 **Assets** 按文件名选一个 Windows x64 便携包。默认版以 `windows-amd64-portable.zip` 结尾，内置 Mihomo 版以 `windows-amd64-portable-with-mihomo.zip` 结尾。带 **Immutable** 标记的版本在发布后锁定附件和标签，发布说明仍可编辑。

SWD 暂无 Windows 代码签名，首次启动或升级时，SmartScreen 可能提示“发布者未知”。请先核对文件。来源不明、校验值不符或安全软件报告具体威胁时，请停止运行。

## 核对 SHA256

1. 解压前优先核对整个 ZIP。若已解压或遇到启动提示，直接核对准备运行的 `SWD.exe`。
2. 在 PowerShell 中运行下面的命令，按提示粘贴文件路径。

   ```powershell
   $file = (Read-Host 'ZIP 或 SWD.exe 的路径').Trim('"')
   (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
   ```

3. 在对应版本的「查看发布验证」中找到 **发布验证** 摘要，核对版本号和文件名。64 位十六进制字符应全部一致，大小写不限。

也可查看同一版本 **Assets** 中的 `*.zip.sha256`，或打开 `*-release.json`。在 `assets` 中按 ZIP 文件名找到对应条目，默认版的 `kind` 为 `portable`，内置版为 `portable-with-mihomo`。同一条目中的 `sha256` 对应 ZIP，`executableSHA256` 对应包内的 `SWD.exe`。较早的单包清单（`schemaVersion: 1`）将 EXE 的值放在顶层。`sourceRebuild`（历史版本为 `independentRebuild`）中的值属于重建程序，校验下载时请使用发行程序的 `executableSHA256`。

## 验证构建来源

SHA256 能核对文件内容。要进一步确认文件来自本仓库的发布工作流，请在已安装并登录 GitHub CLI 的环境中，对上一步选中的文件执行以下命令。

```powershell
gh attestation verify "$file" --repo SW26010/still-wanna-dance --signer-workflow SW26010/still-wanna-dance/.github/workflows/check.yml
```

验证通过后，可在摘要的「构建来源证明」中核对源码提交和构建记录。部分历史版本没有来源证明或验证摘要。证明只说明构建来源，不代表程序一定安全，也不会消除 SmartScreen 提示。

## Verify a download

Download the portable ZIP from the [official release assets](https://github.com/SW26010/still-wanna-dance/releases). In PowerShell, run `Get-FileHash -LiteralPath '.\SWD.exe' -Algorithm SHA256` with the path to the ZIP or extracted executable. Compare the full hash with the matching file in the Actions summary or the release manifest. Choose the `portable` or `portable-with-mihomo` entry by ZIP filename. Its `sha256` covers the archive and its `executableSHA256` covers the enclosed `SWD.exe`. Older single-edition manifests list `executableSHA256` at the top level.

SWD has no Windows code signature, so SmartScreen may show an unknown publisher. Stop if the source is unclear, the hashes differ, or a security tool reports a threat. To verify build provenance for supported releases, set `$file` to the local path and run the GitHub CLI command above.
