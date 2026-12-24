param(
    [ValidatePattern('^[a-zA-Z0-9][a-zA-Z0-9._-]*$')]
    [string]$Version,
    [string]$OutputDir = 'artifacts',
    [string]$ReleaseTag,
    [string]$PreviousZip,
    [switch]$AllPackages,
    [switch]$WithMihomo,
    [switch]$SteamVR,
    [string]$Suffix
)
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    if ($SteamVR -and ($ReleaseTag -or $PreviousZip)) {
        throw 'SteamVR is a development variant. Release and upgrade checks use the standard portable layout.'
    }
    if ($ReleaseTag) {
        if ($AllPackages) { throw 'AllPackages applies only to development candidates.' }
        if ($Version -or $Suffix -or $WithMihomo) { throw 'Use ReleaseTag alone to package both variants.' }
        $releaseArgs = @('scripts/release.mjs', 'create', '--tag', $ReleaseTag, '--output', $OutputDir)
        if ($PreviousZip) { $releaseArgs += @('--previous-portable', (Resolve-Path -LiteralPath $PreviousZip).Path) }
        & "$PSScriptRoot/with-test-temp.ps1" node @releaseArgs
        if ($LASTEXITCODE -ne 0) { throw 'Formal release checks failed.' }
        return
    }
    $Version = & node scripts/build-info.mjs "$Version" "$Suffix"
    if ($LASTEXITCODE -ne 0) { throw 'Cannot resolve local package version.' }
    $destination = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDir)
    $name = "still-wanna-dance-$Version-windows-amd64-portable"
    $tags = 'no_easytier'
    if ($WithMihomo) { $name += '-with-mihomo'; $tags += ',with_mihomo' }
    $staging = Join-Path $destination $name
    $zip = Join-Path $destination "$name.zip"
    foreach ($path in @($staging, $zip, "$zip.sha256")) {
        if (Test-Path -LiteralPath $path) { throw "Output already exists: $path. Choose another -Suffix or -OutputDir." }
    }
    # Capture source state before tests/builds can create unignored output directories.
    $revision = & git rev-parse HEAD
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read Git revision.' }
    $changes = & git status --porcelain
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read Git status.' }
    node scripts/check-webui.mjs
    if ($LASTEXITCODE -ne 0) { throw 'Embedded Web UI is stale. Rebuild webui before packaging.' }
    $packages = @('./cmd/...', './internal/...')
    if ($AllPackages) { $packages = @('./...') }
    & "$PSScriptRoot/with-test-temp.ps1" node "$PSScriptRoot/go-patches.mjs" test "-tags=$tags" @packages
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed.' }
    & "$PSScriptRoot/with-test-temp.ps1" node "$PSScriptRoot/go-patches.mjs" vet "-tags=$tags" @packages
    if ($LASTEXITCODE -ne 0) { throw 'Go vet failed.' }
    New-Item -ItemType Directory -Path $staging | Out-Null
    $folder = Join-Path $staging 'SWD'
    $licenses = Join-Path $folder 'licenses'
    New-Item -ItemType Directory -Path $licenses -Force | Out-Null
    & "$PSScriptRoot/build-desktop.ps1" -Output (Join-Path $folder 'SWD.exe') -Version $Version -WithMihomo:$WithMihomo
    Copy-Item -LiteralPath 'LICENSE' -Destination (Join-Path $licenses 'LICENSE')
    Copy-Item -LiteralPath 'LICENSE-MIT' -Destination (Join-Path $licenses 'LICENSE-MIT')
    Copy-Item -LiteralPath 'LICENSING.md' -Destination (Join-Path $licenses 'LICENSING.md')
    & "$PSScriptRoot/package-notices.ps1" -Executable (Join-Path $folder 'SWD.exe') -Output (Join-Path $licenses 'THIRD-PARTY-NOTICES.txt')
    $metadata = (& (Join-Path $folder 'SWD.exe') -build-info | ConvertFrom-Json)
    if ($LASTEXITCODE -ne 0 -or $metadata.kind -cne 'development' -or $metadata.version -cne $Version -or $metadata.revision -cne "$revision" -or $metadata.dirty -ne [bool]$changes) { throw 'Executable build identity differs from packaging inputs.' }
    if ($metadata.withMihomo -ne [bool]$WithMihomo) { throw 'Executable does not match requested variant.' }
    [ordered]@{ kind = 'development'; version = $Version; revision = "$revision"; dirty = [bool]$changes; withMihomo = [bool]$WithMihomo } |
        ConvertTo-Json | Set-Content -LiteralPath (Join-Path $licenses 'SOURCE.json') -Encoding UTF8
    "Development build: $Version`nCommit: $revision`nThis is not a formal distribution. No official corresponding-source asset is claimed.`nPrepare formal releases using scripts/package-portable.ps1 -ReleaseTag and deliver the generated complete source archive. See docs/corresponding-source.md and LICENSING.md." |
        Set-Content -LiteralPath (Join-Path $licenses 'SOURCE.txt') -Encoding UTF8
    if ($SteamVR) {
        & ./experiments/steamvr/build.cmd $folder
        if ($LASTEXITCODE -ne 0) { throw 'SteamVR panel build failed.' }
    }
    Compress-Archive -LiteralPath $folder -DestinationPath $zip
    $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $name.zip" | Out-File -LiteralPath "$zip.sha256" -Encoding ASCII -NoClobber
    if ($PreviousZip) { & "$PSScriptRoot/test-portable-upgrade.ps1" -PreviousZip $PreviousZip -Zip $zip }
    Write-Host "Portable folder: $folder"
    Write-Host "Distribution ZIP: $zip"
    Write-Host "SHA256: $hash"
} finally { Pop-Location }
