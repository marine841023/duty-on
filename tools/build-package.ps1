# Build all three Windows release artifacts from one validated payload.
# -Version asserts the CMake version; it cannot relabel an old binary.
param([string]$Version, [string]$Dist = (Join-Path $PSScriptRoot 'dist'))

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'release-checks.ps1')
$root = Split-Path $PSScriptRoot -Parent
$expected = Get-ProjectReleaseVersion $root
if ($PSBoundParameters.ContainsKey('Version') -and $Version -cne $expected) {
    throw "Requested version '$Version' differs from CMake '$expected'"
}
$Version = $expected
$dist = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Dist)
$names = Get-ReleaseNames $Version
foreach ($name in $names) {
    if (Test-Path -LiteralPath (Join-Path $dist $name)) { throw "Output exists: $name. Use a new -Dist directory." }
}
$release = Join-Path $root 'device\build\Release'
Assert-ReleasePE (Join-Path $release 'dutyon-pet.exe') $Version 'dutyon-pet.exe'
$makensis = Get-ChildItem (Join-Path $PSScriptRoot 'nsis') -Recurse -Filter makensis.exe -ErrorAction SilentlyContinue |
    Where-Object { $_.DirectoryName -notmatch '\\Bin$' } | Select-Object -First 1 -ExpandProperty FullName
if (-not $makensis) { $makensis = (Get-Command makensis.exe -ErrorAction Stop).Source }

[IO.Directory]::CreateDirectory($dist) | Out-Null
$work = Join-Path $dist ('.dutyon-build-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $work | Out-Null
try {
    $stage = Join-Path $work 'payload'
    [IO.Directory]::CreateDirectory("$stage\hooks") | Out-Null
    [IO.Directory]::CreateDirectory("$stage\assets\device") | Out-Null
    foreach ($file in 'dutyon-pet.exe','glfw3.dll','FrameworkShaders') {
        Copy-Item -LiteralPath (Join-Path $release $file) -Destination $stage -Recurse
    }
    foreach ($file in 'NOTICE','LICENSE') { Copy-Item -LiteralPath (Join-Path $root $file) -Destination $stage }
    Copy-Item -LiteralPath "$root\hooks\trae-hook-bridge.ps1" -Destination "$stage\hooks"
    Copy-Item -LiteralPath "$root\frontend\assets\live2d" -Destination "$stage\assets" -Recurse
    Copy-Item -LiteralPath "$root\frontend\assets\device\sounds" -Destination "$stage\assets\device" -Recurse
    Copy-Item -LiteralPath "$root\frontend\assets\device\font-noto-sc.otf" -Destination "$stage\assets\device"
    Assert-ReleasePE "$stage\dutyon-pet.exe" $Version 'dutyon-pet.exe'

    $exe = Join-Path $work $names[0]
    & $makensis "/DAPP_VERSION=$Version" "/DPAYLOAD=$stage" "/DSETUP_OUT=$exe" (Join-Path $PSScriptRoot 'packager\dutyon.nsi')
    if ($LASTEXITCODE -ne 0) { throw "makensis failed: $LASTEXITCODE" }
    Compress-Archive -LiteralPath $exe -DestinationPath (Join-Path $work $names[1])
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::CreateFromDirectory($stage, (Join-Path $work $names[2]))
    Assert-LocalRelease $root $work $Version
    # File.Move (two arguments) never replaces a concurrent writer's output.
    foreach ($name in $names) { [IO.File]::Move((Join-Path $work $name), (Join-Path $dist $name)) }
    Write-Output "Verified DutyOn $Version artifacts in $dist"
} finally {
    $resolved = (Resolve-Path -LiteralPath $work).ProviderPath
    if ((Split-Path $resolved -Parent) -eq $dist.TrimEnd('\','/') -and (Split-Path $resolved -Leaf) -match '^\.dutyon-build-[a-f0-9-]{36}$') {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
