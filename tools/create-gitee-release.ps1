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

. (Join-Path $PSScriptRoot 'release-credential.ps1')
$token = Get-ReleaseToken 'gitee.com'

$api = 'https://gitee.com/api/v5/repos/megrezsoft/duty-on'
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

Add-Type -AssemblyName System.Net.Http
$client = [Net.Http.HttpClient]::new()
try {
$auth = [Uri]::EscapeDataString($token)
$response = $client.GetAsync("$api/releases/tags/${tag}?access_token=$auth").GetAwaiter().GetResult()
$relId = $null
$existingNames = @()
try {
  if ($response.IsSuccessStatusCode) {
    $relObj = $response.Content.ReadAsStringAsync().GetAwaiter().GetResult() | ConvertFrom-Json
    if ($relObj) {
      $relId = $relObj.id
      $existingNames = @($relObj.assets | ForEach-Object { $_.name })
    }
  } elseif ([int]$response.StatusCode -ne 404) { throw "release lookup failed HTTP $([int]$response.StatusCode)" }
} finally { $response.Dispose() }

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
  $body = [Net.Http.StringContent]::new($payload, [Text.Encoding]::UTF8, 'application/json')
  try {
    $res = $client.PostAsync("$api/releases", $body).GetAwaiter().GetResult()
    try {
      if ([int]$res.StatusCode -ne 201) { throw "release create failed HTTP $([int]$res.StatusCode)" }
      $relId = ($res.Content.ReadAsStringAsync().GetAwaiter().GetResult() | ConvertFrom-Json).id
    } finally { $res.Dispose() }
  } finally { $body.Dispose() }
  Write-Output "[$tag] release created (id $relId)"
}

foreach ($a in $assets) {
  $assetName = Split-Path -Leaf $a.Path
  if ($existingNames -contains $assetName) {
    Write-Output "[$tag] attachment $assetName already exists - skipping"
    continue
  }
  $form = [Net.Http.MultipartFormDataContent]::new()
  try {
    $part = [Net.Http.StreamContent]::new([IO.File]::OpenRead($a.Path))
    $form.Add($part, 'file', $assetName)
    $part.Headers.ContentType = [Net.Http.Headers.MediaTypeHeaderValue]::new($a.Mime)
    $res = $client.PostAsync("$api/releases/$relId/attach_files?access_token=$auth", $form).GetAwaiter().GetResult()
    try {
      if (!$res.IsSuccessStatusCode) { throw "attachment failed HTTP $([int]$res.StatusCode)" }
      Write-Output "[$tag] attachment uploaded: $assetName"
    } finally { $res.Dispose() }
  } finally { $form.Dispose() }
}
} finally { $client.Dispose() }
Write-Output 'DONE'
