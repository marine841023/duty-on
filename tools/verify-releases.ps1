# Verify releases on GitHub and Gitee.
# Usage: powershell -File tools\verify-releases.ps1 [-Proxy http://127.0.0.1:7000]
param(
  [string]$Proxy = ''
)

$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$proxyParams = @{}
if ($Proxy) { $proxyParams['Proxy'] = $Proxy }

Write-Output '=== GitHub ==='
$gh = Invoke-RestMethod -Uri 'https://api.github.com/repos/marine841023/duty-on/releases?per_page=3' `
  @proxyParams -Headers @{ 'User-Agent' = 'dutyon-verify' }
foreach ($r in $gh) {
  $assets = ($r.assets | ForEach-Object { "$($_.name)[$($_.state)]" }) -join ', '
  Write-Output ("{0} | {1} | assets: {2}" -f $r.tag_name, $r.name, $assets)
}

Write-Output '=== Gitee ==='
$credQuery = Join-Path $env:TEMP 'dutyon-cred-gitee.txt'
$credOut = Join-Path $env:TEMP 'dutyon-cred-gitee-out.txt'
[System.IO.File]::WriteAllText($credQuery, "protocol=https`nhost=gitee.com`n")
Start-Process git -ArgumentList 'credential','fill' -RedirectStandardInput $credQuery `
  -RedirectStandardOutput $credOut -NoNewWindow -Wait | Out-Null
$fill = Get-Content $credOut -ErrorAction SilentlyContinue
$token = ($fill | Where-Object { $_ -match '^password=' }) -replace '^password=', ''
Remove-Item $credQuery, $credOut -ErrorAction SilentlyContinue
$geUrl = 'https://gitee.com/api/v5/repos/megrezsoft/duty-on/releases?page=1&per_page=5&direction=desc'
if ($token) { $geUrl += "&access_token=$token" }
$ge = Invoke-RestMethod -Uri $geUrl
foreach ($r in $ge) {
  $assets = ($r.assets | ForEach-Object { $_.name }) -join ', '
  Write-Output ("{0} | {1} | assets: {2}" -f $r.tag_name, $r.name, $assets)
}
