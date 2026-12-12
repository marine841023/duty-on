# Only OpenSSH key/agent authentication; enroll the verified key in known_hosts first.
function Assert-Device([string]$Device) {
    if ($Device -cnotmatch '\A(?:[a-zA-Z0-9_][a-zA-Z0-9_.-]*@)?[a-zA-Z0-9][a-zA-Z0-9.-]*\z') {
        throw 'Invalid SSH destination (expected [user@]host or IPv4)'
    }
}
$sshOpts = @('-o','BatchMode=yes','-o','ConnectTimeout=8','-o','StrictHostKeyChecking=yes')

function Invoke-DeviceCommand($Device, $Command) {
    Assert-Device $Device
    & ssh @sshOpts $Device $Command
    if ($LASTEXITCODE -ne 0) { throw "SSH failed (exit $LASTEXITCODE)" }
}

function Send-DeviceFile($Device, $Local, $Remote) {
    Assert-Device $Device
    if ($Remote -cnotmatch '\A/(?:[a-zA-Z0-9._-]+/)*[a-zA-Z0-9._-]+\z' -or
        $Remote -match '(?:^|/)\.{1,2}(?:/|$)') { throw 'Invalid remote file path' }
    $src = (Get-Item -LiteralPath $Local -ErrorAction Stop).FullName
    & scp @sshOpts -- $src ("${Device}:" + $Remote)
    if ($LASTEXITCODE -ne 0) { throw "SCP failed (exit $LASTEXITCODE)" }
}

function Install-DeviceBundle($Repo, $Device, $Version) {
    Assert-Device $Device
    if (!$Version) { $Version = 'unknown' }
    if ($Version -cnotmatch '\A(?:unknown|[a-f0-9]{16})\z') { throw 'Invalid version' }
    $id = [guid]::NewGuid().ToString('N')
    $bundle = Join-Path ([IO.Path]::GetTempPath()) "dutyon-$id.tar"
    $stage = "/opt/.dutyon-upload-$id"
    $files = @('.userdata/deploy.sh','.userdata/deploy_runtime.py','device/build-cross/dutyon-pet',
        'device/scripts','device/third_party/CubismNativeSdk/Framework/src/Rendering/OpenGL/Shaders/StandardES',
        'frontend/assets/live2d','frontend/assets/device')
    $owned = $false
    try {
        & tar -cf $bundle -C $Repo @files
        if ($LASTEXITCODE -ne 0) { throw 'Cannot package release inputs' }
        $sha = (Get-FileHash -Algorithm SHA256 -LiteralPath $bundle -ErrorAction Stop).Hash.ToLowerInvariant()
        Invoke-DeviceCommand $Device "umask 077 && mkdir $stage"
        $owned = $true
        Send-DeviceFile $Device $bundle "$stage/release.tar"
        if (Get-Command Write-RestartProgress -ErrorAction SilentlyContinue) { Write-RestartProgress }
        Invoke-DeviceCommand $Device ("cd $stage && echo '$sha  release.tar' | sha256sum -c - && " +
            "tar --no-same-owner -xf release.tar && sed -i 's/\r$//' .userdata/deploy.sh && " +
            "bash .userdata/deploy.sh --source $stage --binary device/build-cross/dutyon-pet --version $Version --restart")
    } finally {
        if ($owned) {
            & ssh @sshOpts $Device "rm -rf -- $stage"
            if ($LASTEXITCODE -ne 0) { Write-Warning "Inspect remaining upload: $stage" }
        }
        if (Test-Path -LiteralPath $bundle) { Remove-Item -LiteralPath $bundle }
    }
}
