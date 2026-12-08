# Create Gitee release with attachments via API v5.
# Usage: powershell -File tools\create-gitee-release.ps1 [-Version 2.0.25]
param(
  [string]$Version = ''
)

$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$root = Split-Path $PSScriptRoot -Parent
if (-not $Version) {
  $cmake = Get-Content (Join-Path $root 'device\CMakeLists.txt') -Raw
  if ($cmake -match 'project\([^)]*?VERSION\s+(\d+\.\d+\.\d+)') { $Version = $Matches[1] }
  else { throw 'Cannot parse project VERSION from device\CMakeLists.txt' }
}
$Version = $Version.TrimStart('v')
$tag = "v$Version"

$credQuery = Join-Path $env:TEMP 'dutyon-cred-gitee.txt'
$credOut = Join-Path $env:TEMP 'dutyon-cred-gitee-out.txt'
[System.IO.File]::WriteAllText($credQuery, "protocol=https`nhost=gitee.com`n")
Start-Process git -ArgumentList 'credential','fill' -RedirectStandardInput $credQuery `
  -RedirectStandardOutput $credOut -NoNewWindow -Wait | Out-Null
$fill = Get-Content $credOut
$token = ($fill | Where-Object { $_ -match '^password=' }) -replace '^password=', ''
Remove-Item $credQuery, $credOut -ErrorAction SilentlyContinue
if (-not $token) { throw 'no credential token for gitee.com' }

$api = 'https://gitee.com/api/v5/repos/megrezsoft/duty-on'
$curl = 'C:\Windows\System32\curl.exe'
if (-not (Test-Path $curl)) { throw 'curl.exe not found' }

$notesPath = Join-Path $root "docs\release-notes\$tag.md"
if (-not (Test-Path -LiteralPath $notesPath)) { throw "Release notes not found: $notesPath" }
$lines = Get-Content -LiteralPath $notesPath -Encoding UTF8
$bodyText = (($lines | Where-Object { $_ -notmatch '^# ' }) -join "`n").Trim()
$relName = ($lines | Where-Object { $_ -match '^# ' } | Select-Object -First 1) -replace '^# ', ''
if (-not $relName) { $relName = "Duty On $tag" }

$assets = @(
  @{ Path = (Join-Path $root "tools\dist\DutyOn_${Version}_x64-setup.exe"); Mime = 'application/octet-stream' },
  @{ Path = (Join-Path $root "tools\dist\DutyOn-$tag.zip"); Mime = 'application/zip' },
  @{ Path = (Join-Path $root "tools\dist\DutyOn-update-$tag.zip"); Mime = 'application/zip' }
)
foreach ($a in $assets) {
  if (-not (Test-Path -LiteralPath $a.Path)) { throw "Asset not found: $($a.Path)" }
}

$code = & $curl -s -o "$env:TEMP\gitee_rel.json" -w '%{http_code}' `
  "$api/releases/tags/$($tag)?access_token=$token"
$relId = $null
$existingNames = @()
if ($code -eq '200') {
  $rawRel = Get-Content "$env:TEMP\gitee_rel.json" -Raw -Encoding UTF8
  if ($rawRel -and $rawRel.Trim() -ne 'null') {
    $relObj = $rawRel | ConvertFrom-Json
    $relId = $relObj.id
    if ($relObj.assets) { $existingNames = @($relObj.assets | ForEach-Object { $_.name }) }
  }
}

if ($relId) {
  Write-Output "[$tag] release already exists (id $relId) - reusing"
} else {
  $sha = (git rev-list -n 1 $tag | Select-Object -First 1).Trim()
  $payload = @{
    access_token     = $token
    tag_name         = $tag
    name             = $relName
    target_commitish = $sha
    body             = $bodyText
    prerelease       = $false
  } | ConvertTo-Json -Depth 4
  [System.IO.File]::WriteAllBytes("$env:TEMP\gitee_body.json", [System.Text.Encoding]::UTF8.GetBytes($payload))
  $code = & $curl -s -o "$env:TEMP\gitee_rel.json" -w '%{http_code}' -X POST `
    "$api/releases" -H 'Content-Type: application/json' --data-binary "@$env:TEMP\gitee_body.json"
  if ($code -ne '201') {
    Write-Output "[$tag] create failed HTTP $code"
    Get-Content "$env:TEMP\gitee_rel.json" -Raw
    throw 'release create failed'
  }
  $relId = (Get-Content "$env:TEMP\gitee_rel.json" -Raw -Encoding UTF8 | ConvertFrom-Json).id
  Write-Output "[$tag] release created (id $relId)"
}

foreach ($a in $assets) {
  $assetName = Split-Path -Leaf $a.Path
  if ($existingNames -contains $assetName) {
    Write-Output "[$tag] attachment $assetName already exists - skipping"
    continue
  }
  $code = & $curl -s -o "$env:TEMP\gitee_att.json" -w '%{http_code}' -X POST `
    "$api/releases/$relId/attach_files?access_token=$token" -F "file=@$($a.Path);type=$($a.Mime)"
  if ($code -eq '200' -or $code -eq '201') {
    Write-Output "[$tag] attachment uploaded: $assetName ($([math]::Round((Get-Item $a.Path).Length/1MB,2)) MB)"
  } else {
    Write-Output "[$tag] attach failed HTTP $code"
    Get-Content "$env:TEMP\gitee_att.json" -Raw
    throw 'attach failed'
  }
}
Remove-Item "$env:TEMP\gitee_rel.json", "$env:TEMP\gitee_body.json", "$env:TEMP\gitee_att.json" -ErrorAction SilentlyContinue
Write-Output 'DONE'
