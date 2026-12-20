param([string]$Output, [string]$Version, [string]$Suffix, [switch]$WithMihomo)
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    node scripts/check-webui.mjs
    if ($LASTEXITCODE -ne 0) { throw 'Embedded Web UI is stale. Run pnpm --dir webui build.' }
    if (!$Output) { $Output = if ($WithMihomo) { 'bin/SWD-with-mihomo.exe' } else { 'bin/SWD.exe' } }
    $options = @()
    if ($WithMihomo) { $options += '--with-mihomo' }
    node scripts/build-desktop.mjs $Output "$Version" "$Suffix" @options
    if ($LASTEXITCODE -ne 0) { throw 'Desktop build failed.' }
    Write-Host "Built $Output (Windows tray, no console window)."
} finally { Pop-Location }
