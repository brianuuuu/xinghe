#Requires -Version 5.1
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [ValidateSet("start", "stop", "status")]
    [string]$Action
)

$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$addr = if ($env:XINGHE_ADDR) { $env:XINGHE_ADDR } else { "127.0.0.1:8787" }
$dataDir = if ($env:XINGHE_DATA_DIR) { $env:XINGHE_DATA_DIR } else { Join-Path $root ".xinghe" }
$webPort = if ($env:XINGHE_WEB_PORT) { [int]$env:XINGHE_WEB_PORT } else { 5173 }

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
            throw "XINGHE_GO_BIN 指向的 Go 不存在: $($env:XINGHE_GO_BIN)"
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
        throw "未找到 go.exe（需 Go 1.26+，可通过 XINGHE_GO_BIN 指定路径）。"
    }
    return $cmd.Source
}

function Stop-One([string]$Name, [string]$PidFile) {
    if (-not (Test-Path -LiteralPath $PidFile)) {
        Write-Host "[INFO] $Name 未在运行。"
        return $false
    }
    $rec = Read-PidRecord $PidFile
    $proc = Get-VerifiedProcess $PidFile
    if (-not $proc) {
        if ($rec) {
            Write-Host "[INFO] $Name 已退出或 PID 身份已变更（清理过期 PID $($rec.Pid)）。"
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
        throw "$Name（PID $($proc.Id)）未能确认退出。"
    }
    Remove-Item -LiteralPath $PidFile -Force -ErrorAction SilentlyContinue
    Write-Host "[OK]   已停止 $Name（PID $($proc.Id)）。"
    return $true
}

if ($Action -eq "status") {
    $b = Get-VerifiedProcess $backendPidFile
    $w = Get-VerifiedProcess $webPidFile
    Write-Host ("Go 后端  : " + $(if ($b) { "运行中 (PID $($b.Id), http://$addr)" } else { "已停止" }))
    Write-Host ("Web 前端 : " + $(if ($w) { "运行中 (PID $($w.Id), http://127.0.0.1:$webPort/)" } else { "已停止" }))
    exit 0
}

if ($Action -eq "stop") {
    $stoppedWeb = Stop-One "Web 前端" $webPidFile
    $stoppedBackend = Stop-One "Go 后端" $backendPidFile
    if ($stoppedWeb -or $stoppedBackend) {
        Write-Host "[OK]   星河服务已全部停止（运行期数据保留在 $dataDir）。"
    } else {
        Write-Host "[INFO] 未发现运行中的星河服务。"
    }
    exit 0
}

# --- start ---
New-Item -ItemType Directory -Path $binDir, $logDir, $pidDir -Force | Out-Null
Write-Host "[Xinghe] 仓库目录: $root"
Write-Host "[Xinghe] 数据目录: $dataDir"

$idx = $addr.LastIndexOf(":")
if ($idx -le 0) { throw "无效的 XINGHE_ADDR: $addr（示例：127.0.0.1:8787）" }
$apiHost = $addr.Substring(0, $idx)
$apiPort = [int]$addr.Substring($idx + 1)

# 1. Backend
$existingBackend = Get-VerifiedProcess $backendPidFile
if ($existingBackend) {
    Write-Host "[INFO] Go 后端已在运行（PID $($existingBackend.Id), http://$addr）"
} else {
    $goExe = Resolve-GoExe
    $env:GOTOOLCHAIN = "local"
    $env:CGO_ENABLED = "0"
    Write-Host "[Xinghe] 正在编译后端二进制..."
    Push-Location $root
    try {
        & $goExe build -o $backendExe ./cmd/xinghe
        if ($LASTEXITCODE -ne 0) { throw "Go 后端编译失败（退出码 $LASTEXITCODE）。" }
    } finally {
        Pop-Location
    }

    $bOut = Join-Path $logDir "backend.stdout.log"
    $bErr = Join-Path $logDir "backend.stderr.log"
    Write-Host "[Xinghe] 正在启动 Go 后端（http://$addr）..."
    $bArgs = @("-addr", (Quote-Arg $addr), "-data", (Quote-Arg $dataDir))
    $bProc = Start-Process -FilePath $backendExe -ArgumentList $bArgs -WorkingDirectory $root -WindowStyle Hidden -RedirectStandardOutput $bOut -RedirectStandardError $bErr -PassThru
    Start-Sleep -Milliseconds 200
    if (-not (Save-PidRecord $backendPidFile $bProc)) {
        Write-Host "[ERROR] Go 后端启动后立即退出，最近错误日志："
        Show-LogTail $bErr
        exit 1
    }
    $state = Wait-TcpReady $apiHost $apiPort $bProc.Id 20
    if ($state -ne "ready") {
        Write-Host "[ERROR] Go 后端未就绪（$state），最近错误日志："
        Show-LogTail $bErr
        $null = Stop-One "Go 后端" $backendPidFile
        exit 1
    }
    Write-Host "[OK]   Go 后端已就绪（PID $($bProc.Id), http://$addr）"
}

# 2. Web frontend
$existingWeb = Get-VerifiedProcess $webPidFile
if ($existingWeb) {
    Write-Host "[INFO] Web 前端已在运行（PID $($existingWeb.Id), http://127.0.0.1:$webPort/）"
} else {
    $nodeCmd = Get-Command node -ErrorAction SilentlyContinue
    if (-not $nodeCmd) { throw "未找到 node.exe，请先安装 Node.js。" }
    if (-not (Test-Path -LiteralPath $viteJs)) {
        $npmCmd = Get-Command npm -ErrorAction SilentlyContinue
        if (-not $npmCmd) { throw "未找到 npm，请先安装 Node.js/npm。" }
        Write-Host "[Xinghe] 首次启动，正在安装前端依赖..."
        Push-Location (Join-Path $root "web")
        try {
            & $npmCmd.Source install
            if ($LASTEXITCODE -ne 0) { throw "npm install 失败（退出码 $LASTEXITCODE）。" }
        } finally {
            Pop-Location
        }
    }

    $wOut = Join-Path $logDir "web.stdout.log"
    $wErr = Join-Path $logDir "web.stderr.log"
    Write-Host "[Xinghe] 正在启动 Web 前端（http://127.0.0.1:$webPort/）..."
    $wArgs = @((Quote-Arg $viteJs), "--host", "127.0.0.1", "--port", "$webPort", "--strictPort")
    $wProc = Start-Process -FilePath $nodeCmd.Source -ArgumentList $wArgs -WorkingDirectory (Join-Path $root "web") -WindowStyle Hidden -RedirectStandardOutput $wOut -RedirectStandardError $wErr -PassThru
    Start-Sleep -Milliseconds 200
    if (-not (Save-PidRecord $webPidFile $wProc)) {
        Write-Host "[ERROR] Web 前端启动后立即退出，最近错误日志："
        Show-LogTail $wErr
        exit 1
    }
    $state = Wait-TcpReady "127.0.0.1" $webPort $wProc.Id 20
    if ($state -ne "ready") {
        Write-Host "[ERROR] Web 前端未就绪（$state），最近错误日志："
        Show-LogTail $wErr
        $null = Stop-One "Web 前端" $webPidFile
        exit 1
    }
    Write-Host "[OK]   Web 前端已就绪（PID $($wProc.Id), http://127.0.0.1:$webPort/）"
}

Write-Host ""
Write-Host "============================================================"
Write-Host "  星河（Xinghe）已启动"
Write-Host "  工作台地址  : http://127.0.0.1:$webPort/"
Write-Host "  后端 API    : http://$addr"
Write-Host "  登录凭据文件: $(Join-Path $dataDir 'bootstrap.credential')"
Write-Host "  运行日志目录: $logDir"
Write-Host "  停止服务    : scripts\stop.bat"
Write-Host "============================================================"
exit 0
