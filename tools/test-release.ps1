# Offline test. Requires x64 MSVC, Windows SDK and a local NSIS installation.
# The real installer is compiled, never run. Only the read-only NSIS path probe runs.
$ErrorActionPreference = 'Stop'
$src = Split-Path $PSScriptRoot -Parent
$base = (Resolve-Path ([IO.Path]::GetTempPath())).ProviderPath.TrimEnd('\')
$box = Join-Path $base ("dutyon-test-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $box | Out-Null
$dist = Join-Path $box dist
$rel = Join-Path $box 'device\build\Release'
function Reject($pattern, [scriptblock]$action) {
    try { & $action | Out-Null } catch {
        if ($_.Exception.Message -notmatch $pattern) { throw }
        Write-Host "PASS rejected: $pattern"
        return
    }
    throw "Expected failure: $pattern"
}
try {
    foreach ($dir in 'tools\packager','device\resources','device\build\Release\FrameworkShaders','hooks','frontend\assets\live2d','frontend\assets\device\sounds') {
        [IO.Directory]::CreateDirectory((Join-Path $box $dir)) | Out-Null
    }
    foreach ($file in 'release-checks.ps1','verify-releases.ps1','build-package.ps1') {
        Copy-Item -LiteralPath "$PSScriptRoot\$file" -Destination "$box\tools"
    }
    Copy-Item "$PSScriptRoot\packager\*" "$box\tools\packager"
    Copy-Item "$src\device\resources\icon.ico" "$box\device\resources"
    foreach ($file in 'LICENSE','NOTICE','device\build\Release\glfw3.dll','device\build\Release\FrameworkShaders\sample','hooks\trae-hook-bridge.ps1','frontend\assets\live2d\sample','frontend\assets\device\sounds\sample','frontend\assets\device\font-noto-sc.otf') {
        Set-Content -LiteralPath "$box\$file" -Value "fixture: $file" -Encoding ASCII
    }
    Set-Content "$box\device\CMakeLists.txt" 'project(dutyon-2.0 VERSION 3.4.5 LANGUAGES C CXX)'
    $nsis = Get-ChildItem "$PSScriptRoot\nsis" -Filter makensis.exe -Recurse -ErrorAction SilentlyContinue |
        Where-Object { $_.DirectoryName -notmatch '\\Bin$' } | Select-Object -First 1
    if (-not $nsis) { $nsis = Get-Item (Get-Command makensis.exe).Source }
    $oldPath = $env:Path
    $env:Path = $nsis.DirectoryName + ';' + $env:Path
    $vswhere = "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe"
    $vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
    $vc = Get-ChildItem "$vs\VC\Tools\MSVC\*\bin\Hostx64\x64\cl.exe" | Select-Object -Last 1
    $rc = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\*\x64\rc.exe" | Select-Object -Last 1

    $template = [IO.File]::ReadAllText("$src\device\resources\app-version.rc.in")
    [IO.File]::WriteAllText("$box\app.rc", $template.Replace('@PROJECT_VERSION_MAJOR@','3').Replace('@PROJECT_VERSION_MINOR@','4').Replace('@PROJECT_VERSION_PATCH@','5').Replace('@PROJECT_VERSION@','3.4.5'))
    Set-Content "$box\stub.c" 'int entry(void) { return 0; }' -Encoding ASCII
    & $rc.FullName /nologo /fo "$box\app.res" "$box\app.rc"
    if ($LASTEXITCODE) { throw 'rc failed' }
    & $vc.FullName /nologo /c "/Fo$box\stub.obj" "$box\stub.c"
    if ($LASTEXITCODE) { throw 'cl failed' }
    & "$($vc.DirectoryName)\link.exe" /nologo /nodefaultlib /entry:entry /subsystem:windows "/out:$rel\dutyon-pet.exe" "$box\stub.obj" "$box\app.res"
    if ($LASTEXITCODE) { throw 'link failed' }

    $build = "$box\tools\build-package.ps1"
    $verify = "$box\tools\verify-releases.ps1"
    Reject 'differs from CMake' { & $build -Version 1.0.0 }
    Set-Content "$box\device\CMakeLists.txt" 'project(dutyon-2.0 VERSION 3.4.6)'
    Reject 'PE identity/version mismatch' { & $build }
    Set-Content "$box\device\CMakeLists.txt" 'project(dutyon-2.0 VERSION 3.4.5)'
    & "$($vc.DirectoryName)\link.exe" /nologo /nodefaultlib /entry:entry /subsystem:windows "/out:$box\no-version.exe" "$box\stub.obj"
    if ($LASTEXITCODE) { throw 'unversioned fixture link failed' }
    [IO.File]::Move("$rel\dutyon-pet.exe", "$box\versioned.exe")
    Copy-Item "$box\no-version.exe" "$rel\dutyon-pet.exe"
    Reject 'PE identity/version mismatch' { & $build }
    Copy-Item "$box\versioned.exe" "$rel\dutyon-pet.exe" -Force
    & $build -Dist $dist | Out-Null
    & $verify -Dist $dist -LocalOnly
    Reject 'Output exists' { & $build -Dist $dist }
    . "$box\tools\release-checks.ps1"
    $names = Get-ReleaseNames '3.4.5'

    # Stub only the HTTP boundary; validate both provider adapters and hashes.
    $scenario = 'good'
    function Invoke-RestMethod($Uri,$Headers,$Proxy) {
        if ($Uri -notmatch '/releases/tags/v3\.4\.5$') { throw 'Unexpected request' }
        $assets = foreach ($name in $names) {
            $f = Get-Item -LiteralPath "$dist\$name"
            $digest = if ($Uri -match 'github') { 'sha256:' + (Get-FileHash $f.FullName).Hash }
            [pscustomobject]@{name=$name;size=$f.Length;state='uploaded';digest=$digest;browser_download_url="https://fixture.invalid/$name"}
        }
        $tag = 'v3.4.5'
        switch ($scenario) {
            'wrong tag' { $tag = 'v3.4.4' }
            'missing' { $assets = $assets[0..1] }
            'duplicate' { $assets += $assets[0] }
            'bad state' { $assets[0].state = 'new' }
            'bad size' { $assets[0].size++ }
            'bad digest' { $assets[0].digest = 'sha256:bad' }
        }
        [pscustomobject]@{tag_name=$tag;assets=$assets}
    }
    function Invoke-WebRequest([switch]$UseBasicParsing,[uri]$Uri,$OutFile,$Proxy) {
        if ($Uri.Host -ne 'fixture.invalid') { throw 'Unexpected download' }
        if ($scenario -eq 'bad download') { return }
        Copy-Item -LiteralPath (Join-Path $dist $Uri.Segments[-1]) -Destination $OutFile -Force
    }
    & $verify -Dist $dist
    foreach ($case in @(@('wrong tag','published release'),@('missing','exactly one asset'),@('duplicate','exactly one asset'),@('bad state','not uploaded'),@('bad size','size mismatch'),@('bad digest','digest mismatch'),@('bad download','download mismatch'))) {
        $scenario = $case[0]
        Reject $case[1] { & $verify -Dist $dist }
    }
    Set-Content "$box\NOTICE" 'changed notice'
    Reject 'NOTICE differs' { & $verify -Dist $dist -LocalOnly }
    $zip = [IO.Compression.ZipFile]::Open("$dist\$($names[2])", 'Update')
    try { $zip.GetEntry('NOTICE').Delete() } finally { $zip.Dispose() }
    Reject 'Missing or empty update entry: NOTICE' { & $verify -Dist $dist -LocalOnly }
    Add-Content -LiteralPath "$dist\$($names[0])" -Value 'changed setup'
    Reject 'exact standalone installer' { & $verify -Dist $dist -LocalOnly }

    # Test the production detector without reading HKCU or running install/uninstall.
    $probe = @('Unicode True','RequestExecutionLevel user','SilentInstall silent','OutFile "probe.exe"',
        '!include "LogicLib.nsh"','!include "tools\packager\previous-install.nsh"','Section',
        'StrCpy $R9 ""','!insertmacro TryOldRoot "$EXEDIR\missing"','!insertmacro TryOldRoot "$EXEDIR\tools"',
        'StrCmp $R9 "" +3','SetErrorLevel 1','Quit','!insertmacro TryOldRoot "$EXEDIR\device\build\Release"',
        'StrCmp $R9 "$EXEDIR\device\build\Release" +3','SetErrorLevel 2','Quit','SetErrorLevel 0','SectionEnd')
    Set-Content "$box\probe.nsi" $probe -Encoding ASCII
    & $nsis.FullName /V2 "$box\probe.nsi"
    if ($LASTEXITCODE) { throw 'NSIS probe compilation failed' }
    $p = Start-Process -FilePath "$box\probe.exe" -Wait -PassThru -WindowStyle Hidden
    if ($p.ExitCode) { throw "NSIS path probe failed: $($p.ExitCode)" }
    Write-Output 'PASS offline release checks and NSIS path probe'
} finally {
    if ($oldPath) { $env:Path = $oldPath }
    $resolved = (Resolve-Path -LiteralPath $box).ProviderPath
    if ((Split-Path $resolved -Parent) -eq $base -and (Split-Path $resolved -Leaf) -match '^dutyon-test-[a-f0-9-]{36}$') {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
