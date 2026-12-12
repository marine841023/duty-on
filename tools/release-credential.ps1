# Keep Git credential protocol traffic in redirected pipes, never in TEMP.
function Get-ReleaseToken {
  param([ValidateSet('github.com','gitee.com')][string]$Service, [switch]$Optional)
  $response = "protocol=https`nhost=$Service`n" | git credential fill 2>$null
  if ($LASTEXITCODE -eq 0) {
    foreach ($line in $response) {
      if ($line -match '^password=(.+)$') { return $Matches[1] }
    }
  }
  if (!$Optional) { throw "No release credential for $Service" }
}
