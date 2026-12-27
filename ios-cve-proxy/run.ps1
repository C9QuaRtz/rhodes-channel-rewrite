param(
    [string]$Addr = '0.0.0.0:8463',
    [string]$Config = 'rhodes-posts.json',
    [string]$Targets = 'ak-webview.hypergryph.com',
    [switch]$Control,
    [switch]$InsecureUpstream,
    [switch]$Build,
    [switch]$NoBuild
)

$ErrorActionPreference = 'Stop'
$here = $PSScriptRoot
$root = Split-Path -Parent $here
$exe = Join-Path $here 'rhodes-ios-proxy.exe'

if ($Build -and $NoBuild) {
    throw '-Build 与 -NoBuild 不能同时使用。'
}

if ($Build) {
    $go = if ($env:GO) { $env:GO } else { 'go' }
    $hadCgo = Test-Path Env:CGO_ENABLED
    $previousCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = '0'
    try {
        & $go -C $here build -trimpath -o $exe .
        if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    } finally {
        if ($hadCgo) {
            $env:CGO_ENABLED = $previousCgo
        } else {
            Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
        }
    }
}

if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) {
    throw "找不到 $exe；请使用 Release 压缩包，或仅在从源码运行时使用 -Build。"
}

$pidFile = Join-Path $here 'proxy.pid'
if (Test-Path -LiteralPath $pidFile) {
    $old = (Get-Content -LiteralPath $pidFile -Raw -ErrorAction SilentlyContinue)
    if ($old -and $old.Trim() -match '^\d+$') {
        Stop-Process -Id ([int]$old.Trim()) -Force -ErrorAction SilentlyContinue
    }
    Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue
}

$stdout = Join-Path $here 'proxy.log'
$stderr = Join-Path $here 'proxy.log.err'
Remove-Item -LiteralPath $stdout -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $stderr -Force -ErrorAction SilentlyContinue

$argList = @('-addr', $Addr, '-config', $Config, '-targets', $Targets)
if ($Control) { $argList += '-control' }
if ($InsecureUpstream) { $argList += '-insecure-upstream' }

Push-Location $root
try {
    $proc = Start-Process -FilePath $exe -ArgumentList $argList -WorkingDirectory $root -WindowStyle Hidden `
        -RedirectStandardOutput $stdout -RedirectStandardError $stderr -PassThru
    Set-Content -LiteralPath $pidFile -Value $proc.Id -Encoding ascii
    Start-Sleep -Seconds 2
    if ($proc.HasExited) {
        Write-Host 'proxy exited:'
        Get-Content -LiteralPath $stdout -ErrorAction SilentlyContinue
        Get-Content -LiteralPath $stderr -ErrorAction SilentlyContinue
        exit 1
    }
    Write-Host "proxy started pid=$($proc.Id)"
    Get-Content -LiteralPath $stdout -ErrorAction SilentlyContinue
    Get-Content -LiteralPath $stderr -ErrorAction SilentlyContinue

    $isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
        [Security.Principal.WindowsBuiltInRole]::Administrator)
    if (-not $isAdmin) {
        Write-Host "`nIf the iPhone cannot connect, run this in an elevated PowerShell:"
        Write-Host "  & '$here\allow-firewall.ps1'"
    }
} finally {
    Pop-Location
}
