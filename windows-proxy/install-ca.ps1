[CmdletBinding()]
param(
    [string]$CertPath = (Join-Path $env:LOCALAPPDATA 'rhodes-webview\certs\ca.crt')
)

$ErrorActionPreference = 'Stop'

if (-not [System.IO.Path]::IsPathRooted($CertPath)) {
    $CertPath = Join-Path $PSScriptRoot $CertPath
}
$CertPath = [System.IO.Path]::GetFullPath($CertPath)
if (-not (Test-Path -LiteralPath $CertPath -PathType Leaf)) {
    Write-Host "找不到根证书：$CertPath" -ForegroundColor Red
    exit 1
}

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

try {
    $cert = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2($CertPath)
    $store = New-Object System.Security.Cryptography.X509Certificates.X509Store('Root', 'LocalMachine')
    $store.Open([System.Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite)
    $existed = $false
    try {
        foreach ($current in $store.Certificates) {
            if ($current.Thumbprint -eq $cert.Thumbprint) {
                $existed = $true
                break
            }
        }
        if (-not $existed) {
            $store.Add($cert)
        }
    } finally {
        $store.Close()
    }

    $verify = New-Object System.Security.Cryptography.X509Certificates.X509Store('Root', 'LocalMachine')
    $verify.Open([System.Security.Cryptography.X509Certificates.OpenFlags]::ReadOnly)
    $found = $false
    try {
        foreach ($current in $verify.Certificates) {
            if ($current.Thumbprint -eq $cert.Thumbprint) {
                $found = $true
                break
            }
        }
    } finally {
        $verify.Close()
    }
    if (-not $found) {
        throw '写入后未能校验到该根证书'
    }

    if ($existed) {
        Write-Host "根证书已存在：LocalMachine\Root" -ForegroundColor Green
    } else {
        Write-Host "已写入本机受信任根证书存储：LocalMachine\Root" -ForegroundColor Green
    }
    Write-Host "  使用者 : $($cert.Subject)"
    Write-Host "  指纹   : $($cert.Thumbprint)"
    Write-Host "  有效期 : $($cert.NotBefore.ToString('yyyy-MM-dd')) ~ $($cert.NotAfter.ToString('yyyy-MM-dd'))"
    exit 0
} catch {
    Write-Host "根证书安装失败：$($_.Exception.Message)" -ForegroundColor Red
    exit 1
}
