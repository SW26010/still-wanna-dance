param(
    [Parameter(Mandatory = $true)][string]$Zip,
    [string]$PreviousZip,
    [string]$EvidenceDir = (Join-Path (Split-Path -Parent $PSScriptRoot) 'artifacts/portable-smoke')
)
$ErrorActionPreference = 'Stop'
$zipPath = (Resolve-Path -LiteralPath $Zip).Path
$previousZipPath = if ($PreviousZip) { (Resolve-Path -LiteralPath $PreviousZip).Path } else { $zipPath }
# Inspection material must outlive TEMP and any disposable release checkout.
$evidencePath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($EvidenceDir)
New-Item -ItemType Directory -Path $evidencePath -Force | Out-Null
$root = Join-Path $evidencePath ('Still Wanna Dance smoke ' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
$process = $null
$duplicate = $null
$customProcesses = @()
$smokePassed = $false

function Get-SmokePathPattern([string]$Path) {
    # Go %q and JSON escape Windows separators. Quote all other path characters.
    [regex]::Escape($Path).Replace('\\', '[\\/]+')
}

$panelFiles = @(Get-Content -LiteralPath "$PSScriptRoot/../cmd/swd-vr/portable-files.json" -Raw | ConvertFrom-Json)
function Expand-Portable($archivePath, $destination, [switch]$AllowPreviousLayout) {
    $checksum = [IO.File]::ReadAllText("$archivePath.sha256").Trim()
    $hash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($checksum -cne "$hash  $([IO.Path]::GetFileName($archivePath))") { throw 'Portable ZIP checksum mismatch.' }
    $expected = @(Get-Content -LiteralPath "$PSScriptRoot/portable-files.json" -Raw | ConvertFrom-Json | ForEach-Object { "SWD/$_" } | Sort-Object)
    $archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
    try {
        $directories = @('SWD/', 'SWD/licenses/')
        if (!$AllowPreviousLayout -or $archive.GetEntry('SWD/runtime/steamvr/SWD-VR.exe')) {
            $requiredPanelFiles = $panelFiles
            # Earlier SteamVR development packages shipped Microsoft's static loader.
            if ($AllowPreviousLayout -and !$archive.GetEntry('SWD/licenses/OpenWebView2Loader-LICENSE.md')) {
                $requiredPanelFiles = @($panelFiles | Where-Object { $_ -cne 'licenses/OpenWebView2Loader-LICENSE.md' })
            }
            $expected = @(($expected + @($requiredPanelFiles | ForEach-Object { "SWD/$_" })) | Sort-Object)
            $directories += @('SWD/runtime/', 'SWD/runtime/steamvr/')
        }
        $files = @()
        foreach ($entry in $archive.Entries) {
            if ($entry.FullName -cin $directories) { continue }
            if ($entry.Length -eq 0) { throw "Empty or unknown ZIP entry: $($entry.FullName)" }
            $files += $entry.FullName
        }
        if ((($files | Sort-Object) -join '|') -cne ($expected -join '|')) { throw 'Unexpected Portable ZIP layout or bundled user data.' }
    } finally { $archive.Dispose() }
    Expand-Archive -LiteralPath $archivePath -DestinationPath $destination -Force
}

function Read-Build($executable) {
    try { $value = & $executable -build-info | ConvertFrom-Json }
    catch { throw "Cannot read executable build identity: $_" }
    if ($LASTEXITCODE -ne 0 -or !$value.version -or $value.revision -cnotmatch '^[a-f0-9]{40}$' -or !$value.builtAtUtc -or $value.target -cne 'windows/amd64' -or $value.toolchain -notmatch '^go\d') { throw 'Incomplete executable build identity.' }
    $source = Get-Content -LiteralPath (Join-Path (Split-Path -Parent $executable) 'licenses/SOURCE.json') -Raw | ConvertFrom-Json
    $sourceVersion = if ($source.kind -cin @('formal', 'prerelease')) { $source.tag } else { $source.version }
    if ($source.withMihomo -ne $value.withMihomo) { throw 'Executable/source variant mismatch.' }
    if ($value.version -cne $sourceVersion -or $value.revision -cne $source.revision -or $value.kind -cne $source.kind -or $value.kind -cnotin @('development', 'formal', 'prerelease')) { throw 'Executable/source identity mismatch.' }
    if (($value.kind -cin @('formal', 'prerelease') -and $value.dirty) -or ($value.kind -ceq 'development' -and $value.dirty -ne $source.dirty)) { throw 'Executable source cleanliness mismatch.' }
    return $value
}

function Read-ApplicationLogs($directory, [switch]$RequireCurrent) {
    $datePattern = '^[0-9]{8}(?:-[1-9][0-9]*)?\.log$'
    $timestampPattern = '^[0-9]{8}T[0-9]{6}Z(?:-[1-9][0-9]*)?\.log$'
    $files = @(Get-ChildItem -LiteralPath $directory -File | Where-Object {
        $_.Name -cmatch $datePattern -or $_.Name -cmatch $timestampPattern -or $_.Name -cmatch '^app\.log(?:\.[1-3])?$'
    } | Sort-Object Name)
    if ($files.Count -eq 0) { throw 'Application logs are missing.' }
    if ($RequireCurrent -and @($files | Where-Object { $_.Name -cmatch $datePattern }).Count -eq 0) {
        throw 'Expected date-named application logs from the current build.'
    }
    $files | ForEach-Object { Get-Content -LiteralPath $_.FullName -Encoding utf8 } | ForEach-Object {
        if ($_.StartsWith('{')) {
            $record = $_ | ConvertFrom-Json
            if (!$record.PSObject.Properties['event_name']) { $record | Add-Member event_name $record.msg }
            $record
        } else {
            # Decode only the stable fields used by this acceptance script.
            # Quoted messages/values stay one token, even with key=value inside.
            $tokens = [regex]::Matches($_, '(?:[^\s"]|"(?:\\.|[^"\\])*")+')
            if ($tokens.Count -lt 3) { throw 'Invalid application log record.' }
            $record = @{}
            foreach ($token in @($tokens | Select-Object -Skip 3)) {
                $pair = $token.Value.Split('=', 2)
                if ($pair.Count -ne 2 -or $pair[0] -cnotin @('event_name','pid','version')) { continue }
                $value = $pair[1]
                if ($value.StartsWith('"')) { $value = $value | ConvertFrom-Json }
                if ($pair[0] -ceq 'pid') { $value = [int]$value }
                $record[$pair[0]] = $value
            }
            [pscustomobject]$record
        }
    }
}

function Free-Port {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $listener.Start()
    $port = $listener.LocalEndpoint.Port
    $listener.Stop()
    return $port
}

# Capture each launch separately, including failures before the application
# creates its own log directory. Keep diagnostics outside the tested installation.
function Start-PortableTestProcess([string]$Executable, [int]$Port, [string]$Stage, [string]$ConfigFile) {
    $arguments = @('-no-tray', '-no-open', '-listen', "127.0.0.1:$Port")
    if ($ConfigFile) { $arguments += @('-config', ('"' + $ConfigFile + '"')) }
    $stderr = Join-Path $root "$Stage.stderr.txt"
    Start-Process -FilePath $Executable -ArgumentList $arguments -WorkingDirectory $root -WindowStyle Hidden -RedirectStandardError $stderr -PassThru
}

function Wait-ConsentGate($child, $port) {
    for ($i = 0; $i -lt 40; $i++) {
        if ($child.HasExited) { throw "Console exited: $($child.ExitCode)" }
        try {
            $response = Invoke-WebRequest "http://127.0.0.1:$port/api/status" -SkipHttpErrorCheck -TimeoutSec 1
            if ([int]$response.StatusCode -eq 428) { return }
        } catch { }
        Start-Sleep -Milliseconds 250
    }
    throw 'Console did not restore its consent gate.'
}

function Data-Hashes($directory) {
    $result = @{}
    foreach ($file in Get-ChildItem -LiteralPath $directory -File -Recurse) {
        $result[[IO.Path]::GetRelativePath($directory, $file.FullName)] = (Get-FileHash -LiteralPath $file.FullName).Hash
    }
    return $result
}

function Assert-Identity($child, $port, $executable, $config) {
    $identity = Invoke-RestMethod "http://127.0.0.1:$port/api/identity" -TimeoutSec 2
    if ($identity.app -cne 'swd-console' -or $identity.protocol -ne 1 -or $identity.pid -ne $child.Id) {
        throw 'Portable identity did not identify the SWD child process.'
    }
    if ($identity.executable -ine $executable -or $identity.config -ine $config) {
        throw 'Portable identity reported the wrong installation or configuration.'
    }
    if ($identity.started -cne $child.StartTime.ToFileTimeUtc().ToString()) {
        throw 'Portable identity did not match the OS process creation time.'
    }
}
try {
    Expand-Portable $previousZipPath $root -AllowPreviousLayout:([bool]$PreviousZip)
    $exe = @(Get-Item -LiteralPath (Join-Path $root 'SWD/SWD.exe'))
    if ($exe.Count -ne 1) { throw 'Expected exactly one desktop executable.' }
    $folder = $exe[0].DirectoryName
    if ((Split-Path -Leaf $folder) -cne 'SWD') { throw 'ZIP installation directory must be stable: SWD.' }
    $shipped = @(Get-ChildItem -LiteralPath $folder | ForEach-Object Name | Sort-Object)
    $initialFiles = @('licenses', 'SWD.exe')
    if (Test-Path -LiteralPath (Join-Path $folder 'runtime/steamvr/SWD-VR.exe')) { $initialFiles += 'runtime' }
    if (($shipped -join '|') -cne (($initialFiles | Sort-Object) -join '|')) { throw 'Unexpected delivered files or bundled user data.' }
    $initialBuild = Read-Build $exe[0].FullName
    $initialExeHash = (Get-FileHash -LiteralPath $exe[0].FullName).Hash
    if (Test-Path -LiteralPath (Join-Path $folder 'data')) { throw 'Build diagnostic created runtime data.' }
    foreach ($name in @('LICENSE', 'LICENSE-MIT', 'LICENSING.md', 'THIRD-PARTY-NOTICES.txt', 'SOURCE.txt', 'SOURCE.json')) {
        $file = Join-Path (Join-Path $folder 'licenses') $name
        if (!(Test-Path -LiteralPath $file -PathType Leaf) -or (Get-Item -LiteralPath $file).Length -eq 0) {
            throw "Missing or empty license file: $name"
        }
    }
    $notices = Get-Content -LiteralPath (Join-Path $folder 'licenses/THIRD-PARTY-NOTICES.txt') -Raw
    $info = @(& go version -m $exe[0].FullName)
    if ($LASTEXITCODE -ne 0) { throw 'Cannot inspect packaged dependencies.' }
    foreach ($line in $info) {
        if ($line -match '^\s+dep\s+(\S+)\s+(\S+)') {
            if (($notices -split '\r?\n') -cnotcontains "Module: $($Matches[1]) $($Matches[2])") {
                throw "Packaged dependency notice missing: $line"
            }
        }
    }
    if ($notices -notmatch 'Go runtime and standard library: go\d') { throw 'Go runtime notice missing.' }
    # Reserve a candidate port, then verify the child stayed alive to avoid accepting another process.
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $listener.Start()
    $port = $listener.LocalEndpoint.Port
    $listener.Stop()
    $process = Start-PortableTestProcess $exe[0].FullName $port 'initial'
    $url = "http://127.0.0.1:$port"
    $status = $null
    for ($i = 0; $i -lt 40; $i++) {
        if ($process.HasExited) { throw "Portable process exited: $($process.ExitCode)" }
        try { $status = Invoke-WebRequest "$url/" -UseBasicParsing -TimeoutSec 1; break } catch { Start-Sleep -Milliseconds 250 }
    }
    if ($null -eq $status) { throw 'Portable startup timed out.' }
    if ($status.Content -notmatch 'id="swd-bootstrap"' -or $status.Content -notmatch '"termsGate":\{' -or $status.Content -notmatch '/assets/webui/app.js') { throw 'Fresh install did not show the consent-gated Fluent page.' }
    foreach ($asset in @('app.js', 'app.css')) {
        $resource = Invoke-WebRequest "$url/assets/webui/$asset" -UseBasicParsing
        if ($resource.StatusCode -ne 200 -or $resource.RawContentLength -lt 1000) { throw "Embedded Fluent resource missing: $asset" }
    }
    $gate = Invoke-WebRequest "$url/api/status" -SkipHttpErrorCheck
    if ([int]$gate.StatusCode -ne 428) { throw 'API was accessible before consent.' }
    $servedTerms = Invoke-WebRequest "$url/terms.txt" -UseBasicParsing
    # Go emits UTF-8. A nested pwsh can default to the system code page instead.
    # The explicit pipeline also waits for this GUI-subsystem EXE to finish.
    $previousEncoding = [Console]::OutputEncoding
    try {
        [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
        $exportedTerms = (& $exe[0].FullName -show-terms | Out-String).TrimEnd().Replace("`r`n", "`n")
    } finally { [Console]::OutputEncoding = $previousEncoding }
    if ($LASTEXITCODE -ne 0 -or $servedTerms.Content.TrimEnd().Replace("`r`n", "`n") -cne $exportedTerms) { throw 'Offline terms export and HTTP terms differ.' }
    foreach ($route in @('help', 'about')) {
        $document = Invoke-WebRequest "$url/$route"
        if ($document.Content -notmatch ('"page":"' + $route + '"')) { throw "Offline document unavailable before consent: $route" }
        if ($route -ceq 'about' -and !$document.Content.Contains('"version":"' + $initialBuild.version + '"')) { throw 'About page did not expose executable identity.' }
    }
    if (!(Test-Path -LiteralPath (Join-Path $folder 'config.lock'))) { throw 'Config lock missing.' }
    $configPath = Join-Path $folder 'config.json'
    Assert-Identity $process $port $exe[0].FullName $configPath
    $configBefore = [IO.File]::ReadAllText($configPath)
    $settings = $configBefore | ConvertFrom-Json
    if ($settings.schemaVersion -ne 8 -or $settings.databasePath -cne (Join-Path 'data/database' 'storage.sqlite') -or $settings.videoDir -cne 'videos') {
        throw 'First launch did not persist a versioned, portable default configuration.'
    }
    if (!(Test-Path -LiteralPath (Join-Path $folder 'data/database/storage.sqlite')) -or !(Test-Path -LiteralPath (Join-Path $folder 'videos'))) { throw 'Startup did not prepare the default library.' }
    $generated = @(Get-ChildItem -LiteralPath (Join-Path $folder 'data') | ForEach-Object Name | Sort-Object)
    $portHint = Join-Path $folder 'data/state/webui-port.json'
    # Only older packages may save a port hint during the initial launch.
    $expectPortHint = $PreviousZip -and (Test-Path -LiteralPath $portHint)
    $expectedData = if ($expectPortHint) { 'database|state' } else { 'database' }
    if (($generated -join '|') -cne $expectedData) { throw 'Unused feature created state or credentials.' }
    if ($expectPortHint) {
        $stateFiles = @(Get-ChildItem -LiteralPath (Join-Path $folder 'data/state') -Force)
        if ($stateFiles.Count -ne 1 -or $stateFiles[0].Name -cne 'webui-port.json' -or $stateFiles[0].PSIsContainer) { throw 'Unused feature created state or credentials.' }
        $hint = Get-Content -LiteralPath $portHint -Raw | ConvertFrom-Json
        if ((@($hint.PSObject.Properties.Name) -join '|') -cne 'port' -or $hint.port -ne $port) { throw 'WebUI port hint differs from the successful listener.' }
    }
    $workScopes = @(Get-ChildItem -LiteralPath (Join-Path $folder 'work'))
    if ($workScopes.Count -ne 1 -or !$workScopes[0].PSIsContainer -or $workScopes[0].Name -cnotmatch '^console-[a-f0-9]{32}$') { throw 'Startup did not create one scoped block workspace beside the executable.' }
    $defaultWorkName = $workScopes[0].Name
    $workContents = @(Get-ChildItem -LiteralPath $workScopes[0].FullName -Force)
    if ($workContents.Count -ne 1 -or $workContents[0].Name -cne '.lock' -or $workContents[0].PSIsContainer) { throw 'Unused workspace contains more than its lock.' }
    if (((Get-ChildItem -LiteralPath $folder | ForEach-Object Name | Sort-Object) -join '|') -cne ((($initialFiles + @('config.json','config.lock','data','logs','videos','work')) | Sort-Object) -join '|')) { throw 'Unexpected default installation layout.' }
    $page = Invoke-WebRequest $url -UseBasicParsing
    if ($page.Content -notmatch 'Still Wanna Dance') { throw 'Embedded UI missing.' }
    $records = @(Read-ApplicationLogs (Join-Path $folder 'logs') -RequireCurrent:(!$PreviousZip))
    $startupEvents = @('application_starting', 'application_build', 'console_ready')
    foreach ($event in $startupEvents) {
        if (@($records | Where-Object { $_.event_name -eq $event }).Count -ne 1) { throw "Expected one startup log record: $event" }
    }
    if ($records.Count -ne $startupEvents.Count) { throw 'Read-only status/UI requests should not generate log records.' }
    if ($process.HasExited) { throw 'Portable process did not remain alive.' }
    # Use a different port so rejection proves config ownership, not a bind conflict.
    $duplicateError = Join-Path $root 'duplicate.stderr.txt'
    $duplicate = Start-PortableTestProcess $exe[0].FullName 0 'duplicate'
    if (!$duplicate.WaitForExit(10000)) { throw 'Duplicate process did not reject the occupied config.' }
    if ($duplicate.ExitCode -eq 0) { throw 'Duplicate process unexpectedly succeeded.' }
    $diagnostic = Get-Content -LiteralPath $duplicateError -Raw
    if ($diagnostic -notmatch '已有实例正在使用配置' -or !$diagnostic.Contains((Join-Path $folder 'config.json'))) {
        throw 'Duplicate process failed without identifying the occupied config.'
    }
    if ($process.HasExited -or (Invoke-WebRequest "$url/" -UseBasicParsing).StatusCode -ne 200) { throw 'Duplicate launch disrupted the owner.' }

    # Simulate abrupt process termination, then reuse the exact directory and port.
    # This checks startup/lock recovery, not interrupted download or power-loss durability.
    $process.Kill()
    $process.WaitForExit()
    $process = Start-PortableTestProcess $exe[0].FullName $port 'restart'
    $restarted = $false
    for ($i = 0; $i -lt 40; $i++) {
        if ($process.HasExited) { throw "Restart exited: $($process.ExitCode)" }
        try {
            $gate = Invoke-WebRequest "$url/api/status" -SkipHttpErrorCheck -TimeoutSec 1
            if ([int]$gate.StatusCode -eq 428) { $restarted = $true; break }
        } catch { }
        Start-Sleep -Milliseconds 250
    }
    if (!$restarted) { throw 'Restart did not restore the consent-gated console.' }
    Assert-Identity $process $port $exe[0].FullName $configPath
    if ([IO.File]::ReadAllText($configPath) -cne $configBefore) { throw 'Restart rewrote persisted defaults.' }
    $records = @(Read-ApplicationLogs (Join-Path $folder 'logs') -RequireCurrent:(!$PreviousZip))
    foreach ($event in $startupEvents) {
        if (@($records | Where-Object { $_.event_name -eq $event }).Count -ne 2) { throw "Expected two startup log records after restart: $event" }
    }
    # Overlay only delivered paths. Unknown user files and configuration must survive byte-for-byte.
    $process.Kill()
    $process.WaitForExit()
    [IO.File]::WriteAllText((Join-Path $folder 'data/user-note.txt'), 'Keep this user-owned file.')
    [IO.File]::WriteAllText((Join-Path $folder 'user-note.txt'), 'Keep unknown files beside the program too.')
    $before = Data-Hashes (Join-Path $folder 'data')
    Expand-Portable $zipPath $root
    $updatedBuild = Read-Build $exe[0].FullName
    if ($PreviousZip -and ($updatedBuild.version -ceq $initialBuild.version -or (Get-FileHash -LiteralPath $exe[0].FullName).Hash -ceq $initialExeHash)) { throw 'Cross-version verification requires different executable versions and bytes.' }
    if ([IO.File]::ReadAllText((Join-Path $folder 'user-note.txt')) -cne 'Keep unknown files beside the program too.') { throw 'Upgrade changed an unknown installation file.' }
    $after = Data-Hashes (Join-Path $folder 'data')
    if ($before.Count -ne $after.Count) { throw 'Upgrade added or removed user data.' }
    foreach ($key in $before.Keys) {
        if ($before[$key] -cne $after[$key]) { throw "Upgrade changed user data: $key" }
    }
    # Start the replacement at the original path before testing a whole-directory move.
    $process = Start-PortableTestProcess $exe[0].FullName $port 'replacement'
    Wait-ConsentGate $process $port
    Assert-Identity $process $port $exe[0].FullName $configPath
    if ([IO.File]::ReadAllText($configPath) -cne $configBefore) { throw 'Replacement startup rewrote configuration.' }
    $about = Invoke-WebRequest "$url/about"
    if (!$about.Content.Contains('"version":"' + $updatedBuild.version + '"')) { throw 'Replacement did not serve its own build identity.' }
    $records = @(Read-ApplicationLogs (Join-Path $folder 'logs') -RequireCurrent)
    if (@($records | Where-Object { $_.event_name -ceq 'application_build' -and $_.version -ceq $updatedBuild.version -and $_.pid -eq $process.Id }).Count -ne 1) {
        throw 'Replacement did not write its own build identity to the application logs.'
    }
    $process.Kill()
    $process.WaitForExit()

    # Both paths are generated descendants of this smoke directory, never a real installation.
    $moved = [IO.Path]::GetFullPath((Join-Path $root 'moved SWD'))
    $boundary = [IO.Path]::GetFullPath($root).TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
    foreach ($path in @([IO.Path]::GetFullPath($folder), $moved)) {
        if (!$path.StartsWith($boundary, [StringComparison]::OrdinalIgnoreCase)) { throw 'Move escaped the smoke directory.' }
    }
    Move-Item -LiteralPath $folder -Destination $moved
    $folder = $moved
    $exePath = Join-Path $folder 'SWD.exe'
    $process = Start-PortableTestProcess $exePath $port 'moved'
    Wait-ConsentGate $process $port
    Assert-Identity $process $port $exePath (Join-Path $folder 'config.json')
    if ([IO.File]::ReadAllText((Join-Path $folder 'config.json')) -cne $configBefore) { throw 'Move rewrote portable configuration.' }
    if (Test-Path -LiteralPath (Join-Path $root 'data')) { throw 'Working directory received portable data.' }
    $movedWorkScopes = @(Get-ChildItem -LiteralPath (Join-Path $folder 'work'))
    if ($movedWorkScopes.Count -ne 1 -or $movedWorkScopes[0].Name -cne $defaultWorkName) { throw 'Portable move changed the default block workspace identity.' }

    # Concurrent custom instances share a parent, but never locks, logs or defaults.
    $profiles = Join-Path $root 'profiles'
    foreach ($name in @('a.json', 'b.json')) {
        $config = Join-Path $profiles $name
        $configArgument = if ($name -eq 'a.json') { Join-Path 'profiles' $name } else { $config }
        $customPort = Free-Port
        $child = Start-PortableTestProcess $exePath $customPort "custom-$name" $configArgument
        $customProcesses += $child
        Wait-ConsentGate $child $customPort
        Assert-Identity $child $customPort $exePath $config
        $saved = Get-Content -LiteralPath $config -Raw | ConvertFrom-Json
        if ($saved.schemaVersion -ne 8 -or $saved.databasePath -cne (Join-Path "$name.d" 'data/database/storage.sqlite') -or $saved.videoDir -cne (Join-Path "$name.d" 'videos')) { throw 'Custom startup did not prepare its independent default library.' }
        $records = @(Read-ApplicationLogs (Join-Path "$config.d" 'logs') -RequireCurrent)
        if (@($records | Where-Object { $_.pid -ne $child.Id }).Count -ne 0) { throw 'Custom instances shared a log.' }
        if (!(Test-Path -LiteralPath (Join-Path "$config.d" 'config.lock'))) { throw 'Custom lock missing.' }
        if (!(Test-Path -LiteralPath (Join-Path "$config.d" 'data/database/storage.sqlite'))) { throw 'Custom startup did not create its default database.' }
    }
    foreach ($child in $customProcesses) { if ($child.HasExited) { throw 'Concurrent configuration was displaced.' } }
    $workScopes = @(Get-ChildItem -LiteralPath (Join-Path $folder 'work'))
    if ($workScopes.Count -ne 3) { throw 'Custom configurations did not receive independent executable-side workspaces.' }
    foreach ($scope in $workScopes) {
        $entries = @(Get-ChildItem -LiteralPath $scope.FullName -Force)
        if (!$scope.PSIsContainer -or $scope.Name -cnotmatch '^console-[a-f0-9]{32}$' -or $entries.Count -ne 1 -or $entries[0].Name -cne '.lock' -or $entries[0].PSIsContainer) { throw 'Custom workspace contains unexpected files.' }
    }
    if (Test-Path -LiteralPath (Join-Path $profiles 'work')) { throw 'External configuration moved block work away from the executable.' }

    $smokePassed = $true
    Write-Host 'Portable smoke passed: stable ZIP paths, lazy data layout, independent launch directory, config lock, consent, legal notices, JSON logs, duplicate rejection, restart, overlay upgrade, whole-directory move, concurrent custom configurations.'
} finally {
    foreach ($child in $customProcesses) { if (!$child.HasExited) { $child.Kill(); $child.WaitForExit() } }
    if ($null -ne $duplicate -and !$duplicate.HasExited) { $duplicate.Kill(); $duplicate.WaitForExit() }
    if ($null -ne $process -and !$process.HasExited) { $process.Kill(); $process.WaitForExit() }
    # CI only collects *.log. Keep the original stderr local and publish a
    # filtered copy on failure, including errors before the app logger starts.
    if (!$smokePassed) {
        try {
            foreach ($file in Get-ChildItem -LiteralPath $root -File -Filter '*.stderr.txt') {
                if (!$file.Length) { continue }
                $text = [IO.File]::ReadAllText($file.FullName) -replace (Get-SmokePathPattern $root), '<smoke>'
                if ($env:USERPROFILE) { $text = $text -replace (Get-SmokePathPattern $env:USERPROFILE), '<home>' }
                $text = $text -replace '(?im)^.*(?:://|authorization|cookie|password|secret|token|key["'']?\s*[=:]).*$', '<redacted>'
                [IO.File]::WriteAllText([IO.Path]::ChangeExtension($file.FullName, 'log'), $text)
            }
        } catch { Write-Warning 'Could not prepare filtered smoke diagnostics.' }
    }
    # Keep the isolated extraction for inspection; never touch an existing installation.
    Write-Host "Smoke test files: $root"
}
