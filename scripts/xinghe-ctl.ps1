#Requires -Version 5.1
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [ValidateSet("start", "stop", "status")]
    [string]$Action
)

$ErrorActionPreference = "Stop"

$root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$addr = if ($env:XINGHE_ADDR) { $env:XINGHE_ADDR } else { "127.0.0.1:8787" }
$dataDir = if ($env:XINGHE_DATA_DIR) { $env:XINGHE_DATA_DIR } else { Join-Path $root ".xinghe" }
$webPort = if ($env:XINGHE_WEB_PORT) { [int]$env:XINGHE_WEB_PORT } else { 8173 }

$binDir = Join-Path $dataDir "bin"
$logDir = Join-Path $dataDir "logs"
$pidDir = Join-Path $dataDir "pids"
$backendExe = Join-Path $binDir "xinghe.exe"
$backendPidFile = Join-Path $pidDir "backend.pid"
$webPidFile = Join-Path $pidDir "web.pid"
$viteJs = Join-Path $root "web\node_modules\vite\bin\vite.js"

function Quote-Arg([string]$Value) {
    if ($Value -match '[\s"]') {
        return '"' + ($Value -replace '"', '\"') + '"'
    }
    return $Value
}

function Read-PidRecord([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return $null }
    $line = Get-Content -LiteralPath $Path -TotalCount 1 -ErrorAction SilentlyContinue
    if (-not $line) { return $null }
    $parts = $line -split '\|', 3
    if ($parts.Length -ne 3) { return $null }
    $pidNum = 0
    if (-not [int]::TryParse($parts[0], [ref]$pidNum)) { return $null }
    return [pscustomobject]@{
        Pid   = $pidNum
        Ticks = $parts[1]
        Exe   = $parts[2]
    }
}

function Get-VerifiedProcess([string]$PidFile) {
    $rec = Read-PidRecord $PidFile
    if (-not $rec) { return $null }
    $proc = Get-Process -Id $rec.Pid -ErrorAction SilentlyContinue
    if (-not $proc) { return $null }
    try {
        $ticks = [string]$proc.StartTime.ToUniversalTime().Ticks
    } catch {
        return $null
    }
    if ($ticks -ne $rec.Ticks) { return $null }
    if ($proc.Path -and $rec.Exe -and ($proc.Path -ine $rec.Exe)) { return $null }
    return $proc
}

function Save-PidRecord([string]$PidFile, [System.Diagnostics.Process]$Proc) {
    $live = Get-Process -Id $Proc.Id -ErrorAction SilentlyContinue
    if (-not $live) { return $false }
    $ticks = [string]$live.StartTime.ToUniversalTime().Ticks
    $exePath = if ($live.Path) { $live.Path } else { "" }
    "$($live.Id)|$ticks|$exePath" | Set-Content -LiteralPath $PidFile -Encoding ASCII
    return $true
}

function Wait-TcpReady([string]$TargetHost, [int]$TargetPort, [int]$PidNum, [int]$TimeoutSeconds = 20) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        if (-not (Get-Process -Id $PidNum -ErrorAction SilentlyContinue)) {
            return "exited"
        }
        $client = New-Object System.Net.Sockets.TcpClient
        try {
            $ar = $client.BeginConnect($TargetHost, $TargetPort, $null, $null)
            if ($ar.AsyncWaitHandle.WaitOne(250, $false) -and $client.Connected) {
                $client.EndConnect($ar)
                return "ready"
            }
        } catch {
        } finally {
            $client.Close()
        }
        Start-Sleep -Milliseconds 250
    }
    return "timeout"
}

function Show-LogTail([string]$LogFile) {
    if (Test-Path -LiteralPath $LogFile) {
        Get-Content -LiteralPath $LogFile -Tail 20 -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "  $_" }
    }
}

function Resolve-GoExe {
    if ($env:XINGHE_GO_BIN) {
        if (-not (Test-Path -LiteralPath $env:XINGHE_GO_BIN)) {
            throw "XINGHE_GO_BIN not found: $($env:XINGHE_GO_BIN)"
        }
        return $env:XINGHE_GO_BIN
    }
    $localGo = "D:\env\go1.27.4\bin\go.exe"
    if (Test-Path -LiteralPath $localGo) {
        $env:PATH = "D:\env\go1.27.4\bin;$env:PATH"
        return $localGo
    }
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if (-not $cmd) {
        throw "go.exe not found (Go 1.26+ required; override via XINGHE_GO_BIN)."
    }
    return $cmd.Source
}

function Stop-One([string]$Name, [string]$PidFile) {
    if (-not (Test-Path -LiteralPath $PidFile)) {
        Write-Host "[INFO] $Name is not running."
        return $false
    }
    $rec = Read-PidRecord $PidFile
    $proc = Get-VerifiedProcess $PidFile
    if (-not $proc) {
        if ($rec) {
            Write-Host "[INFO] $Name already exited or PID identity changed (removed stale PID $($rec.Pid))."
        }
        Remove-Item -LiteralPath $PidFile -Force -ErrorAction SilentlyContinue
        return $false
    }

    & taskkill.exe /PID $proc.Id /T /F 2>&1 | Out-Null
    $deadline = (Get-Date).AddSeconds(5)
    while ((Get-Date) -lt $deadline) {
        if (-not (Get-Process -Id $proc.Id -ErrorAction SilentlyContinue)) { break }
        Start-Sleep -Milliseconds 150
    }
    if (Get-Process -Id $proc.Id -ErrorAction SilentlyContinue) {
        throw "Failed to confirm exit of $Name (PID $($proc.Id))."
    }
    Remove-Item -LiteralPath $PidFile -Force -ErrorAction SilentlyContinue
    Write-Host "[OK]   Stopped $Name (PID $($proc.Id))."
    return $true
}

if ($Action -eq "status") {
    $b = Get-VerifiedProcess $backendPidFile
    $w = Get-VerifiedProcess $webPidFile
    Write-Host ("Backend : " + $(if ($b) { "RUNNING (PID $($b.Id), http://$addr)" } else { "STOPPED" }))
    Write-Host ("Web UI  : " + $(if ($w) { "RUNNING (PID $($w.Id), http://127.0.0.1:$webPort/)" } else { "STOPPED" }))
    exit 0
}

if ($Action -eq "stop") {
    $stoppedWeb = Stop-One "Web UI" $webPidFile
    $stoppedBackend = Stop-One "Backend" $backendPidFile
    if ($stoppedWeb -or $stoppedBackend) {
        Write-Host "[OK]   Xinghe stopped (runtime data preserved at $dataDir)."
    } else {
        Write-Host "[INFO] No running Xinghe services found."
    }
    exit 0
}

# --- start ---
New-Item -ItemType Directory -Path $binDir, $logDir, $pidDir -Force | Out-Null
Write-Host "[Xinghe] Repo Dir : $root"
Write-Host "[Xinghe] Data Dir : $dataDir"

$idx = $addr.LastIndexOf(":")
if ($idx -le 0) { throw "Invalid XINGHE_ADDR: $addr (expected host:port, e.g. 127.0.0.1:8787)" }
$apiHost = $addr.Substring(0, $idx)
$apiPort = [int]$addr.Substring($idx + 1)

# 1. Backend
$existingBackend = Get-VerifiedProcess $backendPidFile
if ($existingBackend) {
    Write-Host "[INFO] Backend already running (PID $($existingBackend.Id), http://$addr)"
} else {
    $goExe = Resolve-GoExe
    $env:GOTOOLCHAIN = "local"
    $env:CGO_ENABLED = "0"
    Write-Host "[Xinghe] Building backend binary..."
    Push-Location $root
    try {
        & $goExe build -o $backendExe ./cmd/xinghe
        if ($LASTEXITCODE -ne 0) { throw "Go build failed (exit code $LASTEXITCODE)." }
    } finally {
        Pop-Location
    }

    $bOut = Join-Path $logDir "backend.stdout.log"
    $bErr = Join-Path $logDir "backend.stderr.log"
    Write-Host "[Xinghe] Starting Backend (http://$addr)..."
    $bArgs = @("-addr", (Quote-Arg $addr), "-data", (Quote-Arg $dataDir))
    $bProc = Start-Process -FilePath $backendExe -ArgumentList $bArgs -WorkingDirectory $root -WindowStyle Hidden -RedirectStandardOutput $bOut -RedirectStandardError $bErr -PassThru
    Start-Sleep -Milliseconds 200
    if (-not (Save-PidRecord $backendPidFile $bProc)) {
        Write-Host "[ERROR] Backend exited immediately. Recent stderr:"
        Show-LogTail $bErr
        exit 1
    }
    $state = Wait-TcpReady $apiHost $apiPort $bProc.Id 20
    if ($state -ne "ready") {
        Write-Host "[ERROR] Backend not ready ($state). Recent stderr:"
        Show-LogTail $bErr
        $null = Stop-One "Backend" $backendPidFile
        exit 1
    }
    Write-Host "[OK]   Backend ready (PID $($bProc.Id), http://$addr)"
}

# 2. Web frontend
$existingWeb = Get-VerifiedProcess $webPidFile
if ($existingWeb) {
    Write-Host "[INFO] Web UI already running (PID $($existingWeb.Id), http://127.0.0.1:$webPort/)"
} else {
    $nodeCmd = Get-Command node -ErrorAction SilentlyContinue
    if (-not $nodeCmd) { throw "node.exe not found. Please install Node.js." }
    if (-not (Test-Path -LiteralPath $viteJs)) {
        $npmCmd = Get-Command npm -ErrorAction SilentlyContinue
        if (-not $npmCmd) { throw "npm not found. Please install Node.js/npm." }
        Write-Host "[Xinghe] Installing web dependencies (web/node_modules)..."
        Push-Location (Join-Path $root "web")
        try {
            & $npmCmd.Source install
            if ($LASTEXITCODE -ne 0) { throw "npm install failed (exit code $LASTEXITCODE)." }
        } finally {
            Pop-Location
        }
    }

    $wOut = Join-Path $logDir "web.stdout.log"
    $wErr = Join-Path $logDir "web.stderr.log"
    Write-Host "[Xinghe] Starting Web UI (http://127.0.0.1:$webPort/)..."
    $wArgs = @((Quote-Arg $viteJs), "--host", "127.0.0.1", "--port", "$webPort", "--strictPort")
    $wProc = Start-Process -FilePath $nodeCmd.Source -ArgumentList $wArgs -WorkingDirectory (Join-Path $root "web") -WindowStyle Hidden -RedirectStandardOutput $wOut -RedirectStandardError $wErr -PassThru
    Start-Sleep -Milliseconds 200
    if (-not (Save-PidRecord $webPidFile $wProc)) {
        Write-Host "[ERROR] Web UI exited immediately. Recent stderr:"
        Show-LogTail $wErr
        exit 1
    }
    $state = Wait-TcpReady "127.0.0.1" $webPort $wProc.Id 20
    if ($state -ne "ready") {
        Write-Host "[ERROR] Web UI not ready ($state). Recent stderr:"
        Show-LogTail $wErr
        $null = Stop-One "Web UI" $webPidFile
        exit 1
    }
    Write-Host "[OK]   Web UI ready (PID $($wProc.Id), http://127.0.0.1:$webPort/)"
}

Write-Host ""
Write-Host "============================================================"
Write-Host "  Xinghe Started"
Write-Host "  Web UI          : http://127.0.0.1:$webPort/"
Write-Host "  Backend API     : http://$addr"
Write-Host "  Credential File : $(Join-Path $dataDir 'bootstrap.credential')"
Write-Host "  Logs Directory  : $logDir"
Write-Host "  Stop Command    : scripts\stop.bat"
Write-Host "============================================================"
exit 0
