param(
    [ValidateSet('all', 'tools', 'repository', 'product', 'race', 'delivery')][string]$Scope = 'all',
    [string]$ReleaseTag,
    [string]$PreviousZip,
    [string]$PreviousTag,
    [switch]$Representative,
    [ValidateRange(-1, 5)][int]$RaceShard = -1,
    [string]$EvidenceDir = 'artifacts/release-preflight'
)
$ErrorActionPreference = 'Stop'
function Invoke-Checked([string]$Command, [string[]]$CommandArgs) {
    & $Command @CommandArgs
    if ($LASTEXITCODE -ne 0) { throw "$Command failed ($LASTEXITCODE): $($CommandArgs -join ' ')" }
}
function Invoke-Isolated([string[]]$CommandArgs) {
    Invoke-Checked "$PSScriptRoot/with-test-temp.ps1" $CommandArgs
}
function Invoke-Go([string[]]$CommandArgs) {
    Invoke-Isolated (@('node', "$PSScriptRoot/go-patches.mjs") + $CommandArgs)
}
function Invoke-PreflightCheck([string]$Name, [scriptblock]$Check) {
    Write-Host "Checking $Name"
    try { & $Check }
    catch {
        $record.failed[$Name] = $_.ToString()
        Write-Host "Failed ${Name}: $_"
    }
}
Push-Location (Split-Path -Parent $PSScriptRoot)
$savedEnv = @{}
foreach ($name in @('CI', 'CGO_ENABLED', 'GOTOOLCHAIN', 'SWD_VERIFIED_WEBUI_REVISION', 'SWD_SETTINGS_BROWSER_EVIDENCE', 'SWD_HOSTS_BROWSER_EVIDENCE')) { $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name) }
$transcript = $false
$record = [ordered]@{ revision = ''; dirty = $false; scope = $Scope; representative = [bool]$Representative; raceShard = $RaceShard; environment = [ordered]@{ powershell = $PSVersionTable.PSVersion.ToString() }; passed = @(); failed = [ordered]@{}; error = ''; status = 'failed' }
try {
    if (($Scope -eq 'all' -or $Scope -eq 'delivery') -and (!$ReleaseTag -or $Representative)) { throw 'Full local preflight/delivery requires ReleaseTag and full checks.' }
    if ($RaceShard -ne -1 -and $Scope -ne 'race') { throw 'RaceShard applies only to the race scope.' }
    $record.revision = (& git rev-parse HEAD)
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read source revision.' }
    $record.dirty = [bool](& git status --porcelain)
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read source status.' }
    $env:CI = 'true'
    $env:GOTOOLCHAIN = 'local'
    $env:CGO_ENABLED = '0'
    foreach ($name in @('SWD_SETTINGS_BROWSER_EVIDENCE', 'SWD_HOSTS_BROWSER_EVIDENCE')) { [Environment]::SetEnvironmentVariable($name, $null) }
    if ($Scope -eq 'all' -or $Scope -eq 'delivery') {
        Invoke-Checked node @('scripts/build-info.mjs', '--check-tag', $ReleaseTag)
        $tagRevision = & git rev-parse "refs/tags/$ReleaseTag^{commit}"
        if ($LASTEXITCODE -ne 0 -or $tagRevision -cne $record.revision -or $record.dirty) { throw 'Delivery requires a clean checkout with ReleaseTag at HEAD.' }
    }
    if ($PreviousTag -and $PreviousZip) { throw 'Use PreviousTag or PreviousZip, not both.' }
    $evidence = Join-Path ($ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($EvidenceDir)) ((Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $evidence -Force | Out-Null
    Start-Transcript -LiteralPath (Join-Path $evidence 'checks.log') | Out-Null
    $transcript = $true
    Write-Host "Source: $($record.revision); dirty=$($record.dirty); scope=$Scope"
    $record.environment.node = (& node --version)
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read Node version.' }
    $expectedNode = 'v' + (Get-Content -Raw -LiteralPath .node-version).Trim()
    if ($record.environment.node -cne $expectedNode) { throw "Use Node $expectedNode from .node-version; found $($record.environment.node)." }
    Write-Host "Node: $($record.environment.node)"
    if ($Scope -ne 'repository') {
        $record.environment.go = (& go version)
        if ($LASTEXITCODE -ne 0) { throw 'Cannot read Go version.' }
        $goDirective = Select-String -LiteralPath go.mod -CaseSensitive -Pattern '^go\s+(\S+)'
        if (!$goDirective) { throw 'Missing go directive in go.mod.' }
        $expectedGo = $goDirective.Matches.Groups[1].Value
        if (!$record.environment.go.StartsWith("go version go$expectedGo ")) { throw "Use Go $expectedGo from go.mod; found $($record.environment.go)." }
        Write-Host $record.environment.go
    }
    if ($Scope -in @('all', 'repository')) {
        $record.environment.uv = (& uv --version)
        if ($LASTEXITCODE -ne 0) { throw 'uv is required to select the managed Python toolchain.' }
        $pythonVersion = (Get-Content -Raw -LiteralPath .python-version).Trim()
        $pythonArgs = @('run', '--no-project', '--managed-python', '--python', $pythonVersion, 'python')
        $record.environment.python = (& uv @pythonArgs --version)
        $expectedPython = 'Python ' + $pythonVersion
        if ($LASTEXITCODE -ne 0 -or $record.environment.python -cne $expectedPython) { throw "Use $expectedPython from .python-version; found $($record.environment.python)." }
        Write-Host $record.environment.python
    }
    if ($Scope -in @('all', 'tools')) {
        $nodeTests = @(Get-ChildItem -LiteralPath scripts -Filter '*.test.mjs' | Where-Object { $_.Name -ne 'check-repository-artifacts.test.mjs' } | ForEach-Object { 'scripts/' + $_.Name })
        Invoke-Isolated (@('node', '--test') + $nodeTests)
        $record.passed += 'tools'
    }
    if ($Scope -in @('all', 'repository')) {
        Invoke-Isolated @('node', '--test', 'scripts/check-repository-artifacts.test.mjs')
        Invoke-Checked node @('scripts/check-repository-artifacts.mjs')
        Invoke-Isolated (@('uv') + $pythonArgs + @('-m', 'unittest', 'discover', '-s', 'scripts', '-p', 'test_*.py'))
        $record.passed += 'repository'
    }
    if ($Scope -in @('all', 'product')) {
        Invoke-PreflightCheck 'webui-dependencies' {
            $record.environment.pnpm = (& pnpm --version)
            if ($LASTEXITCODE -ne 0) { throw 'Cannot read pnpm version.' }
            $expectedPnpm = (Get-Content -Raw -LiteralPath webui/package.json | ConvertFrom-Json).packageManager
            if ('pnpm@' + $record.environment.pnpm -cne $expectedPnpm) { throw "Use $expectedPnpm from webui/package.json; found pnpm@$($record.environment.pnpm)." }
            Write-Host "pnpm: $($record.environment.pnpm)"
            Invoke-Checked pnpm @('--dir', 'webui', 'install', '--frozen-lockfile', '--ignore-scripts', '--trust-policy', 'no-downgrade')
        }
        if (!$record.failed.Contains('webui-dependencies')) {
            Invoke-PreflightCheck 'webui-check' { Invoke-Checked pnpm @('--dir', 'webui', 'check') }
            Invoke-PreflightCheck 'webui-unit' { Invoke-Isolated @('pnpm', '--dir', 'webui', 'test:unit') }
            Invoke-PreflightCheck 'webui-browser' {
                Invoke-Checked pnpm @('--dir', 'webui', 'exec', 'playwright', 'install', '--no-shell', 'chromium')
                if ($Representative) { Invoke-Isolated @('pnpm', '--dir', 'webui', 'exec', 'playwright', 'test', 'e2e/api-fixture.spec.ts', 'e2e/terms-consent.spec.ts', 'e2e/regressions.spec.ts', 'e2e/import-recovery.spec.ts', 'e2e/library-covers.spec.ts', 'e2e/monitor-details.spec.ts', 'e2e/request-timeline.spec.ts') }
                else { Invoke-Isolated @('pnpm', '--dir', 'webui', 'exec', 'playwright', 'test') }
            }
            Invoke-PreflightCheck 'steamvr-input' {
                Invoke-Isolated @('node', 'cmd/swd-vr/test-drag.cjs')
                Invoke-Isolated @('node', 'cmd/swd-vr/test-keyboard.cjs')
            }
            Invoke-PreflightCheck 'console-browser' {
                try {
                    $env:SWD_SETTINGS_BROWSER_EVIDENCE = Join-Path $evidence 'settings-browser'
                    $env:SWD_HOSTS_BROWSER_EVIDENCE = Join-Path $evidence 'hosts-browser'
                    Invoke-Go @('test', '-tags=no_easytier', './internal/console', '-run=^(TestSettingsSeparateBrowsers|TestHostsPolicyBrowser)$', '-count=1', '-v')
                } finally {
                    foreach ($name in @('SWD_SETTINGS_BROWSER_EVIDENCE', 'SWD_HOSTS_BROWSER_EVIDENCE')) { [Environment]::SetEnvironmentVariable($name, $null) }
                }
            }
        }
        Invoke-PreflightCheck 'go-test' { Invoke-Go @('test', '-tags=no_easytier', './...', '-count=1', '-timeout=15m') }
        Invoke-PreflightCheck 'go-vet' { Invoke-Go @('vet', '-tags=no_easytier', './...') }
        Invoke-PreflightCheck 'go-build' { Invoke-Go @('build', '-tags=no_easytier', './...') }
        # Only the desktop entry and its build-dependent packages need a second pass.
        $desktop = @('-tags=no_easytier,with_mihomo', './cmd/still-wanna-dance-console', './internal/buildinfo', './internal/console')
        Invoke-PreflightCheck 'mihomo-test' { Invoke-Go (@('test') + $desktop + @('-count=1', '-timeout=15m')) }
        Invoke-PreflightCheck 'mihomo-vet' { Invoke-Go (@('vet') + $desktop) }
        Invoke-PreflightCheck 'mihomo-build' { Invoke-Go (@('build') + $desktop) }
        Invoke-PreflightCheck 'go-format' {
            $unformatted = @(& gofmt -l cmd internal)
            if ($LASTEXITCODE -ne 0 -or $unformatted.Count -ne 0) { $unformatted; throw 'Go files require formatting.' }
        }
        if (!$record.failed.Count) { $record.passed += 'product' }
    }
    if ($Scope -in @('all', 'race')) {
        $earlierFailures = $record.failed.Count
        $env:CGO_ENABLED = '1'
        Invoke-PreflightCheck 'race-compiler' {
            if (!$env:CC) { throw 'Set CC to the pinned Windows GCC used by check.yml before race checks.' }
            Invoke-Checked $env:CC @('--version')
        }
        if (!$record.failed.Contains('race-compiler')) {
            if ($Representative) {
                Invoke-PreflightCheck 'race-representative' {
                    $tests = '^(TestAnyTLSStreamConcurrentClose|TestVRChatExitWaitsWithoutPolling|TestVRChatExitWaitsForOtherInstancesAndRestart|TestVRChatExitObservationErrorsRecover|TestHTTPSeekDuringRangeInitialization|TestBlockDemandFollowsActualWaitAndIndependentReaders|TestNetworkConnectivityFullRunsThreeRequestsTogether|TestMixedDemandKeepsDeadlineAndOpportunisticAdmission)$'
                    Invoke-Go @('test', '-tags=no_easytier,with_mihomo', '-race', './internal/blocksched', './internal/cacheproxy', './internal/console', './internal/desktop', './internal/proxyengine/mihomo', "-run=$tests", '-count=1')
                }
            } else {
                Invoke-PreflightCheck 'race-shards' {
                    if ($RaceShard -eq -1) { & "$PSScriptRoot/test-race-all.ps1" -EvidenceDirectory $evidence }
                    else { & "$PSScriptRoot/test-race-shard.ps1" -Shard $RaceShard -Shards 6 }
                }
                if ($RaceShard -in @(-1, 0)) {
                    Invoke-PreflightCheck 'race-other-packages' {
                        $packages = @(Invoke-Go @('list', '-tags=no_easytier', './...') | Where-Object { $_ -notin @('still-wanna-dance/internal/cacheproxy', 'still-wanna-dance/internal/console') })
                        if ($packages.Count -eq 0) { throw 'Could not enumerate remaining Go packages.' }
                        Invoke-Go (@('test', '-tags=no_easytier', '-race') + $packages + @('-count=1', '-timeout=45m'))
                    }
                }
            }
            if ($RaceShard -in @(-1, 0)) {
                Invoke-PreflightCheck 'race-standard' {
                    Invoke-Go @('test', '-tags=no_easytier', '-race', './internal/console', '-run=^(TestStandard|TestAutoUpstreamMigratesOnlyDiskMode|TestInvalidAutoConfigurationIsNotRewritten)', '-count=1')
                }
            }
        }
        if ($record.failed.Count -eq $earlierFailures) { $record.passed += 'race' }
    }
    if ($record.failed.Count) {
        throw ('Preflight failures: ' + ($record.failed.Keys -join ', '))
    }
    if ($Scope -in @('all', 'delivery')) {
        $env:CGO_ENABLED = '0'
        if ($PreviousTag) {
            $PreviousZip = Invoke-Checked node @('scripts/release.mjs', 'download-previous', '--tag', $PreviousTag, '--output', 'artifacts/upgrade-baseline') | Select-Object -Last 1
            if (!$PreviousZip) { throw 'Missing previous portable path.' }
        }
        if ($record.passed -contains 'product') { $env:SWD_VERIFIED_WEBUI_REVISION = $record.revision }
        $packageArgs = @{ ReleaseTag = $ReleaseTag }
        if ($PreviousZip) { $packageArgs.PreviousZip = $PreviousZip }
        & "$PSScriptRoot/package-portable.ps1" @packageArgs
        $record.passed += 'delivery'
    }
    $record.status = 'passed'
} catch {
    $record.error = $_.ToString()
    throw
} finally {
    if ($transcript) {
        $record | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $evidence 'result.json') -Encoding utf8
        Stop-Transcript | Out-Null
        Write-Host "Preflight evidence: $evidence"
    }
    foreach ($name in $savedEnv.Keys) { [Environment]::SetEnvironmentVariable($name, $savedEnv[$name]) }
    Pop-Location
}
