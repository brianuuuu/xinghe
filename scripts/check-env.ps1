#Requires -Version 5.1
$ErrorActionPreference = "Continue"

Write-Host "=== Xinghe P0 Local Environment Check ===" -ForegroundColor Cyan

$goPath = "D:\env\go1.27.4\bin\go.exe"
if (Test-Path -LiteralPath $goPath) {
    $env:PATH = "D:\env\go1.27.4\bin;$env:PATH"
} else {
    $goPath = "go"
}
$env:GOTOOLCHAIN = "local"
$env:CGO_ENABLED = "0"
$env:GOCACHE = Join-Path $env:TEMP "xinghe-go-cache"

$tools = @(
    @{ Name = $goPath;     Args = @("version") },
    @{ Name = "git";    Args = @("--version") },
    @{ Name = "node";   Args = @("-v") },
    @{ Name = "npm";    Args = @("-v") },
    @{ Name = "codex";  Args = @("--version") },
    @{ Name = "agy"; Args = @("--version") }
)

foreach ($t in $tools) {
    $cmd = Get-Command $t.Name -ErrorAction SilentlyContinue
    if (-not $cmd) {
        Write-Host ("[MISSING] {0}" -f $t.Name) -ForegroundColor Yellow
        continue
    }
    $out = & $t.Name @($t.Args) 2>&1 | Select-Object -First 1
    Write-Host ("[OK]      {0,-8} -> {1} ({2})" -f $t.Name, $out, $cmd.Source) -ForegroundColor Green
}
