#Requires -Version 7.0
param(
    [Parameter(Mandatory)][string]$Panel,
    [Parameter(Mandatory)][string]$Mirror
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path "$PSScriptRoot/../..").Path
$runtimeNames = 'vrmonitor','vrcompositor','vrserver','vrdashboard','vrwebhelper','steamvr_room_setup'
function Assert-Idle {
    $active = Get-Process -Name ($runtimeNames + 'SWD-VR' + 'VRChat') -ErrorAction SilentlyContinue
    if ($active) { throw "An existing VR session is active: $($active.ProcessName -join ', ')" }
}

Assert-Idle
$env:SWD_VR_TOAST_PANEL = (Resolve-Path -LiteralPath $Panel).Path
$env:SWD_VR_TEST_MIRROR = (Resolve-Path -LiteralPath $Mirror).Path
$registry = Join-Path $env:LOCALAPPDATA 'openvr/openvrpaths.vrpath'
$paths = Get-Content -LiteralPath $registry -Raw | ConvertFrom-Json
$runtime = $paths.runtime | Where-Object { Test-Path (Join-Path $_ 'bin/win64/vrstartup.exe') } | Select-Object -First 1
if (!$runtime) { throw 'Installed SteamVR runtime not found in openvrpaths.vrpath' }
$bin = Join-Path $runtime 'bin/win64'
$session = Join-Path $repo "artifacts/virtual-headset/$([guid]::NewGuid().ToString('N'))"
$config = Join-Path $session 'config'
$logs = Join-Path $session 'logs'
New-Item -ItemType Directory $config,$logs | Out-Null
Write-Host "Test session: $session"

Push-Location $repo
try {
    $test = Join-Path $session 'console.test.exe'
    & ./scripts/with-test-temp.ps1 node scripts/go-patches.mjs test -c -tags=no_easytier -o $test ./cmd/still-wanna-dance-console
    if ($LASTEXITCODE) { throw 'Building the notification test failed' }
} finally {
    Pop-Location
}

$env:VR_OVERRIDE = $runtime
$env:VR_CONFIG_PATH = $config
$env:VR_LOG_PATH = $logs
$env:VR_PATHREG_OVERRIDE = Join-Path $session 'paths.vrpath'
@{ jsonid='vrpathreg'; version=1; runtime=@($runtime); config=@($config); log=@($logs); external_drivers=@() } |
    ConvertTo-Json | Set-Content $env:VR_PATHREG_OVERRIDE
@{
    steamvr = @{ forcedDriver='null'; requireHmd=$false; activateMultipleDrivers=$false; enableHomeApp=$false
                 startOverlayAppsFromDashboard=$false; startDashboardFromAppLaunch=$true; startCompositorFromAppLaunch=$true }
    driver_null = @{ enable=$true; windowWidth=960; windowHeight=540; renderWidth=1600; renderHeight=1800; displayFrequency=60 }
    power = @{ pauseCompositorOnStandby=$false }
} | ConvertTo-Json | Set-Content (Join-Path $config 'steamvr.vrsettings')
$show = & "$bin/vrpathreg.exe" show
if ($LASTEXITCODE -or !($show -like "*$config*") -or !($show -like "*$logs*")) { throw 'OpenVR isolation check failed' }
$original = @($registry) + @($paths.config | ForEach-Object { Join-Path $_ 'steamvr.vrsettings' })
function Get-OriginalHashes {
    foreach ($file in $original) {
        if (Test-Path -LiteralPath $file) { (Get-FileHash -LiteralPath $file).Hash } else { 'missing' }
    }
}
$before = (Get-OriginalHashes) -join ','
Assert-Idle
$start = Get-Date
function Get-TestProcess([string]$name) {
    Get-Process -Name $name -ErrorAction SilentlyContinue | Where-Object {
        $_.StartTime -ge $start -and $_.Path -and $_.Path.StartsWith("$runtime\", [StringComparison]::OrdinalIgnoreCase)
    }
}
function Get-TestPanel {
    $ownerFile = Join-Path $logs 'panel-parent.pid'
    if (!(Test-Path -LiteralPath $ownerFile)) { return }
    $ownerId = [uint32](Get-Content -LiteralPath $ownerFile -Raw)
    # ParentProcessId survives the test runner exiting. The panel lives outside SteamVR.
    Get-CimInstance Win32_Process -Filter "ParentProcessId = $ownerId" | Where-Object {
        $_.CreationDate -ge $start -and $_.ExecutablePath -eq $env:SWD_VR_TOAST_PANEL
    }
}
try {
    Start-Process "$bin/vrstartup.exe" -WindowStyle Hidden
    $deadline = (Get-Date).AddSeconds(45)
    do {
        Start-Sleep -Milliseconds 500
        $server = Get-TestProcess vrserver
        $ready = $server -and (Get-TestProcess vrcompositor) -and (Get-TestProcess vrmonitor) -and
            (Select-String -LiteralPath "$logs/vrserver.txt" -SimpleMatch "PID=$($server.Id), config=$config," -Quiet -ErrorAction SilentlyContinue)
    } until ($ready -or (Get-Date) -ge $deadline)
    if (!$ready) { throw "Isolated SteamVR did not start. See $logs" }
    Start-Sleep -Seconds 4
    $wizard = Get-TestProcess steamvr_room_setup
    if ($wizard) {
        [void]$wizard.CloseMainWindow()
        if (!$wizard.WaitForExit(8000)) { throw 'Room setup is still active' }
    }
    & "$bin/vrcmd.exe" --hidedashboard
    if ($LASTEXITCODE) { throw 'Could not hide dashboard' }
    Start-Sleep -Seconds 2
    & $test '-test.run' '^TestNativeSteamVRNotification$' '-test.timeout' 40s '-test.v' 2>&1 |
        Tee-Object -FilePath "$session/test.log"
    if ($LASTEXITCODE -or !(Test-Path "$logs/notification.png")) { throw 'Test or mirror capture failed' }
} finally {
    $monitor = Get-TestProcess vrmonitor
    if ($monitor) {
        for ($i=0; $i -lt 3 -and !$monitor.HasExited; $i++) {
            $monitor.Refresh()
            [void]$monitor.CloseMainWindow()
            [void]$monitor.WaitForExit(5000)
        }
    }
    Start-Sleep -Seconds 3
    if (((Get-OriginalHashes) -join ',') -ne $before) { throw 'Original SteamVR configuration changed' }
    $remainingPanel = Get-TestPanel
    if ($remainingPanel) { throw "Test panel still active: PID $($remainingPanel.ProcessId) ($env:SWD_VR_TOAST_PANEL)" }
    foreach ($name in $runtimeNames) {
        if (Get-TestProcess $name) { throw "Test runtime still active: $name" }
    }
}
Write-Host "Review the notification title, body and SWD icon in $logs/notification.png"
