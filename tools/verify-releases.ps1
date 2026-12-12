# Verify one tag and all three artifacts; never creates or changes a release.
# -LocalOnly: no network or credential access.
param(
    [string]$Proxy = '',
    [string]$Version,
    [string]$Dist = (Join-Path $PSScriptRoot 'dist'),
    [switch]$LocalOnly,
    [switch]$UseGiteeCredential
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'release-checks.ps1')
$root = Split-Path $PSScriptRoot -Parent
if (-not $PSBoundParameters.ContainsKey('Version')) { $Version = Get-ProjectReleaseVersion $root }
if ($Version -cnotmatch '\A(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\z') { throw 'Invalid release version' }
$dist = (Resolve-Path -LiteralPath $Dist).ProviderPath
Assert-LocalRelease $root $dist $Version
Write-Output "Local release v$Version verified"
if ($LocalOnly) { return }

[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
$proxyParams = @{}
if ($Proxy) { $proxyParams.Proxy = $Proxy }
$tag = "v$Version"
foreach ($site in 'GitHub','Gitee') {
    $headers = @{ 'User-Agent' = 'dutyon-verify' }
    if ($site -eq 'GitHub') {
        $api = 'https://api.github.com/repos/marine841023/duty-on'
    } else {
        $api = 'https://gitee.com/api/v5/repos/megrezsoft/duty-on'
        if ($UseGiteeCredential) {
            . (Join-Path $PSScriptRoot 'release-credential.ps1')
            $headers.Authorization = 'Bearer ' + (Get-ReleaseToken 'gitee.com')
        }
    }
    $release = Invoke-RestMethod -Uri "$api/releases/tags/$tag" -Headers $headers @proxyParams
    if ($release.tag_name -cne $tag -or $release.draft -or $release.prerelease) { throw "$site did not return published release $tag" }
    foreach ($name in (Get-ReleaseNames $Version)) {
        $found = @($release.assets | Where-Object { $_.name -ceq $name })
        if ($found.Count -ne 1) { throw "$site expected exactly one asset: $name" }
        $asset = $found[0]
        if ($site -eq 'GitHub' -and $asset.state -cne 'uploaded') { throw "$site asset not uploaded: $name" }
        $file = Get-Item -LiteralPath (Join-Path $dist $name)
        if ($null -ne $asset.size -and $asset.size -ne $file.Length) { throw "$site size mismatch: $name" }
        $hash = (Get-FileHash -LiteralPath $file.FullName).Hash
        if ($asset.digest) {
            if ($asset.digest -ine "sha256:$hash") { throw "$site digest mismatch: $name" }
        } else {
            $uri = [uri]$asset.browser_download_url
            if (-not $uri.IsAbsoluteUri -or $uri.Scheme -ne 'https') { throw "$site missing HTTPS download URL: $name" }
            $tmp = [IO.Path]::GetTempFileName()
            try {
                # Never forward API credentials to an attachment/CDN.
                Invoke-WebRequest -UseBasicParsing -Uri $uri -OutFile $tmp @proxyParams
                if ((Get-FileHash -LiteralPath $tmp).Hash -ne $hash) { throw "$site download mismatch: $name" }
            } finally { Remove-Item -LiteralPath $tmp }
        }
    }
    Write-Output "$site $tag assets verified"
}
