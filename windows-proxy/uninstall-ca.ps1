[CmdletBinding()]
param(
    [string]$CertPath = (Join-Path $env:LOCALAPPDATA 'rhodes-webview\certs\ca.crt')
)

$ErrorActionPreference = 'Stop'

if (-not [System.IO.Path]::IsPathRooted($CertPath)) {
    $CertPath = Join-Path $PSScriptRoot $CertPath
}
$CertPath = [System.IO.Path]::GetFullPath($CertPath)

$principal = New-Object Security.Principal.WindowsPrincipal(
    [Security.Principal.WindowsIdentity]::GetCurrent()
)
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    $psExe = (Get-Process -Id $PID).Path
    try {
        $elevated = Start-Process -FilePath $psExe -ArgumentList @(
            '-NoProfile',
            '-ExecutionPolicy', 'Bypass',
            '-File', ('"' + $PSCommandPath + '"'),
            '-CertPath', ('"' + $CertPath + '"')
        ) -Verb RunAs -Wait -PassThru
        exit $elevated.ExitCode
    } catch {
        Write-Host "UAC 提权已取消或失败：$($_.Exception.Message)" -ForegroundColor Red
        exit 1
    }
}

$targetThumbprint = $null
if (Test-Path -LiteralPath $CertPath -PathType Leaf) {
    try {
        $targetThumbprint = (New-Object System.Security.Cryptography.X509Certificates.X509Certificate2($CertPath)).Thumbprint
    } catch {
        $targetThumbprint = $null
    }
}
if (-not $targetThumbprint) {
    Write-Host "未找到本地根证书文件或无法读取指纹：$CertPath" -ForegroundColor Yellow
    exit 0
}

$removed = New-Object System.Collections.Generic.List[string]
foreach ($location in @('LocalMachine', 'CurrentUser')) {
    try {
        $store = New-Object System.Security.Cryptography.X509Certificates.X509Store('Root', $location)
        $store.Open([System.Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite)
        try {
            foreach ($current in @($store.Certificates)) {
                if ($current.Thumbprint -eq $targetThumbprint) {
                    $store.Remove($current)
                    $removed.Add("$location|$($current.Thumbprint)")
                }
            }
        } finally {
            $store.Close()
        }
    } catch {
        Write-Host "警告：清理 $location\Root 失败：$($_.Exception.Message)" -ForegroundColor Yellow
    }
}

if ($removed.Count -eq 0) {
    Write-Host "未找到需要移除的根证书。" -ForegroundColor Yellow
} else {
    Write-Host "已移除以下受信任根证书：" -ForegroundColor Green
    foreach ($item in $removed) {
        Write-Host "  $item"
    }
}
exit 0
