# Deploy the existing cross build (no remote source checkout required).
param([string]$Device = 'root@192.168.7.1', [string]$Repo = (Split-Path -Parent $PSScriptRoot))
$ErrorActionPreference = 'Stop'
try {
    . "$PSScriptRoot/device-ssh.ps1"
    Install-DeviceBundle $Repo $Device 'unknown'
    Write-Host 'RESULT=OK'
} catch {
    Write-Host "RESULT=FAIL:$($_.Exception.Message)"
    exit 1
}
