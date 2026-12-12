param(
    [string]$Repo = (Split-Path -Parent $PSScriptRoot),
    [string]$LogFile = '',
    [string]$Version = '',
    # 默认 USB 管理口（手动 CLI 兜底）；PC 自动同步会传 -Device root@<设备真实
    # WiFi IP>（设备正式运行走 WiFi 在线，非 USB 直连）
    [string]$Device = 'root@192.168.7.1'
)

# 必须 Continue：原生命令（ssh/scp/cmake）的 stderr 在 Stop 下会变终止性错误，
# 脚本会在写 RESULT=FAIL 前崩溃（日志停在 PROGRESS=5，进度窗只见笼统失败）。
# 每步均有显式 $LASTEXITCODE 检查，Continue 不影响失败判定。
$ErrorActionPreference = 'Continue'

function Log([string]$msg) {
    if ($LogFile) { Add-Content -Path $LogFile -Value $msg -Encoding ASCII }
    Write-Host $msg
}
function Fail([string]$msg) { Log "RESULT=FAIL:$msg"; exit 1 }

# VS BuildTools 自带 cmake（PATH 里没有）；找不到则回退 PATH cmake
$cmake = 'C:\Program Files (x86)\Microsoft Visual Studio\2022\BuildTools\Common7\IDE\CommonExtensions\Microsoft\CMake\CMake\bin\cmake.exe'
if (-not (Test-Path $cmake)) { $cmake = 'cmake' }

try {
    . "$PSScriptRoot/device-ssh.ps1"
    Assert-Device $Device
    if ($Version -and $Version -cnotmatch '\A[a-f0-9]{16}\z') { throw 'Invalid source version' }
$buildDir = Join-Path $Repo 'device\build-cross'
$bin = Join-Path $buildDir 'dutyon-pet'

# ---- 1. SSH 探活（设备不可达时干净失败，进度窗 4 秒后自动关）----
Log 'PROGRESS=5 remote'
# 捕获 stderr 进失败原因（区分超时/密钥拒绝），便于进度窗与日志定位
$probe = (ssh @sshOpts $Device 'echo ok' 2>&1 | Out-String) -replace '\s+', ' '
if ($LASTEXITCODE -ne 0) { Fail "device unreachable: $($probe.Trim())" }

# ---- 2. 本地交叉构建（增量；首次/工具链变更时自动 configure）----
$ninja = Join-Path $buildDir 'build.ninja'
if (-not (Test-Path $ninja)) {
    Log 'PROGRESS=15 configure'
    # FetchContent 本地源码覆盖（离线加速；目录不存在时留空走网络拉取）
    $jsonSrc = Join-Path $Repo '.userdata\deps-src\json'
    $stbSrc = Join-Path $Repo 'device\third_party\deps\stb-master'
    $extra = @()
    if (Test-Path $jsonSrc) { $extra += "-DFETCHCONTENT_SOURCE_DIR_JSON=$jsonSrc" }
    if (Test-Path $stbSrc) { $extra += "-DFETCHCONTENT_SOURCE_DIR_STB=$stbSrc" }
    & $cmake -G Ninja -S (Join-Path $Repo 'device') -B $buildDir `
        -DCMAKE_TOOLCHAIN_FILE="$Repo\device\cmake\aarch64-toolchain.cmake" `
        -DCMAKE_BUILD_TYPE=Release -DCPR_ENABLE_SSL=OFF @extra `
        *> $null
    if ($LASTEXITCODE -ne 0) { Fail 'cross configure failed' }
}

Log 'PROGRESS=30 build'
# 构建输出进临时文件防污染进度日志（解析器只认 PROGRESS= 行）
$buildLog = [IO.Path]::GetTempFileName()
& $cmake --build $buildDir -j 4 *> $buildLog
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $bin)) {
    Get-Content $buildLog -Tail 15 | ForEach-Object { Log "  $_" }
    Fail 'cross build failed'
}

function Write-RestartProgress { Log 'PROGRESS=90 restart' }
Log 'PROGRESS=70 deploy'
Install-DeviceBundle $Repo $Device $Version
Log 'PROGRESS=100 done'
Log 'RESULT=OK'
} catch {
    Fail $_.Exception.Message
} finally {
    if ($buildLog -and (Test-Path -LiteralPath $buildLog)) { Remove-Item -LiteralPath $buildLog }
}
