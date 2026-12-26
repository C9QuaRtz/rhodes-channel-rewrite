[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$RemoteAddress,
    [ValidateRange(1, 65535)]
    [int]$Port = 8463
)

$ErrorActionPreference = 'Stop'
$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $isAdmin) {
    throw 'Run this script from an elevated (Administrator) PowerShell.'
}

$name = "Rhodes iOS Proxy $Port"
Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName $name -Direction Inbound -Protocol TCP -LocalPort $Port `
    -RemoteAddress $RemoteAddress -Action Allow -Profile Private | Out-Null
Write-Host "Firewall rule '$name' created for $RemoteAddress TCP $Port."
