# Shared read-only checks. No credential helpers or network access.
function Get-ProjectReleaseVersion($Root) {
    $cmake = Get-Content -LiteralPath (Join-Path $Root 'device\CMakeLists.txt') -Raw -Encoding UTF8
    $clean = $cmake -replace '(?m)#.*$', ''
    if ($clean -notmatch '(?im)^\s*project\s*\(\s*dutyon-2\.0\s+VERSION\s+((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))(?=\s|\))') {
        throw 'Expected dutyon-2.0 project VERSION major.minor.patch'
    }
    $ver = $Matches[1]
    foreach ($n in $ver.Split('.')) { if ([long]$n -gt 65535) { throw "VERSION exceeds PE version limits: $ver" } }
    return $ver
}

function Assert-ReleasePE($Path, $Version, $OriginalFilename) {
    $info = [Diagnostics.FileVersionInfo]::GetVersionInfo($Path)
    $file = '{0}.{1}.{2}.{3}' -f $info.FileMajorPart,$info.FileMinorPart,$info.FileBuildPart,$info.FilePrivatePart
    $product = '{0}.{1}.{2}.{3}' -f $info.ProductMajorPart,$info.ProductMinorPart,$info.ProductBuildPart,$info.ProductPrivatePart
    if ($file -ne "$Version.0" -or $product -ne "$Version.0" -or
        $info.FileVersion -cne $Version -or $info.ProductVersion -cne $Version -or
        $info.OriginalFilename -ine $OriginalFilename -or $info.ProductName -cne 'DutyOn') {
        throw "PE identity/version mismatch for $Path (expected $OriginalFilename $Version; got $($info.OriginalFilename) $file/$product). Rebuild Release first."
    }
}

function Get-ReleaseNames($Version) {
    "DutyOn_${Version}_x64-setup.exe"
    "DutyOn-v$Version.zip"
    "DutyOn-update-v$Version.zip"
}

function Get-EntryHash($Entry) {
    $stream = $Entry.Open()
    try { (Get-FileHash -InputStream $stream -Algorithm SHA256).Hash }
    finally { $stream.Dispose() }
}

function Assert-LocalRelease($Root, $Dist, $Version) {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $setup,$bundle,$update = Get-ReleaseNames $Version
    $exe = Join-Path $Dist $setup
    Assert-ReleasePE $exe $Version $setup
    $zip = [IO.Compression.ZipFile]::OpenRead((Join-Path $Dist $bundle))
    try {
        if ($zip.Entries.Count -ne 1 -or $zip.Entries[0].FullName -cne $setup -or
            (Get-EntryHash $zip.Entries[0]) -ne (Get-FileHash -LiteralPath $exe).Hash) {
            throw 'Installer ZIP does not contain the exact standalone installer'
        }
    } finally { $zip.Dispose() }

    $zip = [IO.Compression.ZipFile]::OpenRead((Join-Path $Dist $update))
    try {
        $entries = @{}
        foreach ($entry in $zip.Entries) {
            $name = $entry.FullName.Replace('\','/')
            if ($entries.ContainsKey($name)) { throw "Duplicate update entry: $name" }
            $entries[$name] = $entry
        }
        foreach ($name in 'NOTICE','LICENSE','dutyon-pet.exe','glfw3.dll','hooks/trae-hook-bridge.ps1','assets/device/font-noto-sc.otf') {
            if ($entries[$name].Length -le 0) { throw "Missing or empty update entry: $name" }
        }
        foreach ($dir in 'FrameworkShaders','assets/live2d','assets/device/sounds') {
            if (-not ($entries.Keys | Where-Object { $_ -like "$dir/*" -and $entries[$_].Length -gt 0 } | Select-Object -First 1)) {
                throw "Missing update files under $dir"
            }
        }
        foreach ($name in 'NOTICE','LICENSE') {
            if ((Get-EntryHash $entries[$name]) -ne (Get-FileHash -LiteralPath (Join-Path $Root $name)).Hash) {
                throw "Update $name differs from repository copy"
            }
        }
        $tmp = [IO.Path]::GetTempFileName()
        try {
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entries['dutyon-pet.exe'], $tmp, $true)
            Assert-ReleasePE $tmp $Version 'dutyon-pet.exe'
        } finally { Remove-Item -LiteralPath $tmp }
    } finally { $zip.Dispose() }
}
