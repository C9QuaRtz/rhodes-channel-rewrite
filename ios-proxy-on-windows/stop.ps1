$ErrorActionPreference = 'SilentlyContinue'
$here = $PSScriptRoot
$pidFile = Join-Path $here 'proxy.pid'
if (Test-Path -LiteralPath $pidFile) {
    $pidText = (Get-Content -LiteralPath $pidFile -Raw).Trim()
    if ($pidText -match '^\d+$') {
        Stop-Process -Id ([int]$pidText) -Force
        Write-Host "stopped proxy pid=$pidText"
    }
    Remove-Item -LiteralPath $pidFile -Force
} else {
    Write-Host 'no proxy.pid found'
}
Write-Host 'Remember to set Configure Proxy back to Off on the iPhone.'
