# Create GitHub release with assets via REST API.
# Usage: powershell -File tools\create-github-release.ps1 [-Version 2.0.25] [-Proxy http://127.0.0.1:7000]
param(
  [string]$Version = '',
  [string]$Proxy = ''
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

# -- token from git credential store (never hardcode) --
$credQuery = Join-Path $env:TEMP 'dutyon-cred-github.txt'
$credOut = Join-Path $env:TEMP 'dutyon-cred-github-out.txt'
[System.IO.File]::WriteAllText($credQuery, "protocol=https`nhost=github.com`n")
Start-Process git -ArgumentList 'credential','fill' -RedirectStandardInput $credQuery `
  -RedirectStandardOutput $credOut -NoNewWindow -Wait | Out-Null
$fill = Get-Content $credOut
Remove-Item $credQuery, $credOut -ErrorAction SilentlyContinue
$token = ($fill | Where-Object { $_ -match '^password=' }) -replace '^password=', ''
if (-not $token) { throw 'no credential token for github.com' }

$headers = @{
  'Authorization'       = "Bearer $token"
  'Accept'              = 'application/vnd.github+json'
  'X-GitHub-Api-Version' = '2022-11-28'
  'User-Agent'          = 'dutyon-release-script'
}

$repo = 'marine841023/duty-on'
$api  = "https://api.github.com/repos/$repo"
$up   = "https://uploads.github.com/repos/$repo"

$notesPath = Join-Path $root "docs\release-notes\$tag.md"
if (-not (Test-Path -LiteralPath $notesPath)) { throw "Release notes not found: $notesPath" }
$lines = Get-Content -LiteralPath $notesPath -Encoding UTF8
$relName = ($lines | Where-Object { $_ -match '^# ' } | Select-Object -First 1) -replace '^# ', ''
if (-not $relName) { $relName = "Duty On $tag" }
$bodyText = (($lines | Where-Object { $_ -notmatch '^# ' }) -join "`n").Trim()

$assets = @(
  @{ Path = (Join-Path $root "tools\dist\DutyOn_${Version}_x64-setup.exe"); Mime = 'application/vnd.microsoft.portable-executable' },
  @{ Path = (Join-Path $root "tools\dist\DutyOn-$tag.zip"); Mime = 'application/zip' },
  @{ Path = (Join-Path $root "tools\dist\DutyOn-update-$tag.zip"); Mime = 'application/zip' }
)
foreach ($a in $assets) {
  if (-not (Test-Path -LiteralPath $a.Path)) { throw "Asset not found: $($a.Path)" }
}

$proxyParams = @{}
if ($Proxy) { $proxyParams['Proxy'] = $Proxy }

try {
  $rel = Invoke-RestMethod -Uri "$api/releases/tags/$tag" -Headers $headers @proxyParams -Method Get
  Write-Output "[$tag] release already exists (id $($rel.id)) - reusing"
} catch {
  $payload = @{
    tag_name    = $tag
    name        = $relName
    body        = $bodyText
    draft       = $false
    prerelease  = $false
    make_latest = 'true'
  } | ConvertTo-Json -Depth 4
  $jsonBytes = [System.Text.Encoding]::UTF8.GetBytes($payload)
  $rel = Invoke-RestMethod -Uri "$api/releases" -Headers $headers @proxyParams `
    -Method Post -ContentType 'application/json; charset=utf-8' -Body $jsonBytes
  Write-Output "[$tag] release created (id $($rel.id))"
}

foreach ($a in $assets) {
  $assetName = Split-Path -Leaf $a.Path
  $existing = $rel.assets | Where-Object { $_.name -eq $assetName }
  if ($existing) {
    Write-Output "[$tag] asset $assetName already uploaded - skipping"
  } else {
    Invoke-RestMethod -Uri "$up/releases/$($rel.id)/assets?name=$assetName" `
      -Headers $headers @proxyParams -Method Post `
      -ContentType $a.Mime -InFile $a.Path | Out-Null
    Write-Output "[$tag] asset uploaded: $assetName ($([math]::Round((Get-Item $a.Path).Length/1MB,2)) MB)"
  }
}
Write-Output 'DONE'
