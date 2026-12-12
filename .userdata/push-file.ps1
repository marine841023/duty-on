# Upload over authenticated OpenSSH/SFTP. No passwords on command lines.
param([Parameter(Mandatory=$true)][string]$LocalFile,
      [Parameter(Mandatory=$true)][string]$RemotePath,
      [string]$Device = $(if ($env:DUTYON_DEVICE) { $env:DUTYON_DEVICE } else { 'root@192.168.7.1' }))
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/device-ssh.ps1"
# Stage in the destination directory; a connection failure cannot truncate the old file.
$temp = "$RemotePath.dutyon-$([guid]::NewGuid().ToString('N'))"
try {
    Send-DeviceFile $Device $LocalFile $temp
    Invoke-DeviceCommand $Device "mv -fT -- $temp $RemotePath"
} catch {
    # Only issue remote cleanup for validated paths; never echo unchecked input to SSH.
    if ($temp -cmatch '\A/(?:[a-zA-Z0-9._-]+/)*[a-zA-Z0-9._-]+\z' -and $temp -notmatch '/\.{1,2}/') {
        Assert-Device $Device
        & ssh @sshOpts $Device "rm -f -- $temp"
    }
    throw
}
