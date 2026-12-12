# DutyOn 云服务

提供 Windows 安装包下载与 OTA、用户名密码账号、配置备份、用户动画/音频/Live2D 文件管理，以及角色生成工作台。生成工作台的界面、持久化、任务队列和供应商适配已实现；真实付费生成需配置账号，并完成供应商联调后启用。

## 角色生成工作台

创作台依次为角色资料、角色形象、三种动画、声音与台词、检查并发布。角色资料由用户填写，不提供 AI 整理整套人设与三动作的入口。上传原图、说明多人图中的目标角色后，可点击“AI 提取角色并生成基准图”，由 Packy 图像引擎移除背景与无关场景，生成绿幕或蓝幕候选。原图与基准图分别保存；生成式整理可能补全缺失部分，需检查后选用。每个动作可单独 AI 改写，不覆盖其他动作或人设；未描述的猫耳、尾巴等结构不得凭空添加。

云空间新建角色后，进入角色的创作台。支持角色资料与来源、可编辑动作、提示词和中文台词、基准图、多图参考或独立首尾帧、画布位置/缩放编辑、绿幕/蓝幕、逐动作生成与候选选择、音色登记和逐句配音。每个动作默认多图参考，最多九张，支持用途说明、排序和画布编辑；未添加时使用基准图。参考图用于约束外观和动作，不能同时硬指定首尾帧，也不是顺序播放的关键帧。切换首尾帧模式后，尾帧默认跟随首帧，不重复生成图片。上传录音建议 30–60 秒清晰单人中文，去除静音后须为 10–60 秒。候选记录折叠在各步骤内，没有独立“任务记录”步骤；支持保存草稿和重新读取。

新注册用户积分为 0；手动新建角色、上传素材和保存草稿不扣分，AI 生成前会显示报价并在服务端原子扣分，余额不足返回 HTTP 402。1 元兑换 10 积分，当前提供 20 元/200 积分和 50 元/500 积分档位。登录后可在云空间使用通联支付主扫充值；支付通知与主动查单均按订单、金额、商户、应用和签名校验，重复回调只入账一次。尚未开始调用的排队任务取消后退分；已调用模型的失败、取消或待核对任务不自动退款，继续查询和复用视频导出不重复扣分。删除候选不会清除扣分或幂等记录；积分费用不是供应商实际账单。

草稿带版本号，任务保存提交时的参数快照；修改草稿不会改动运行中的任务。没有项目累计预算限制，有积分可继续逐项重抽。无远程任务 ID 的不确定付费提交需要核对控制台，不自动重新消费；保留 ID 或原视频的任务可继续查询/处理。

生成素材按账号保存在 `/data/generation`，每账号 1 GiB，单文件 50 MiB，每角色最多保留 800 个素材、180 个候选任务。可先删除未选用候选，再清理未使用素材；草稿、任务快照或已发布候选引用的素材受保护。首版不自动过期删除。发布仅复制选中 GIF 和声音到同步空间，并使用配置版本检查避免覆盖其他端修改。

积分、扣分账目与生成项目保存在 `/data/settings/generation.db`（bbolt）。旧 `generation/<账号>/<角色>/project.json` 在首次保存时迁入数据库，原文件保留；数据库中的版本优先。升级前停 cloud 并备份完整数据卷；回滚旧二进制必须配套恢复升级前的数据，否则旧版会读到过期 JSON。备份同时保留供应商参数库、主密钥和全部素材。

### 配置通联充值

充值只使用 Cloud 服务。Compose 中设置 `ALLINPAY_CUSID`、`ALLINPAY_APPID` 和公网 HTTPS 回调 `ALLINPAY_NOTIFY_URL`（路径 `/api/payments/notify`）。在 `ALLINPAY_KEY_DIR` 挂载目录放入 `merchant-private.pem`（商户签名私钥）和 `platform-public.pem`（通联平台验签公钥，不能使用商户自己的公钥）。密钥不得提交到仓库。沙箱使用独立凭据并设置 `ALLINPAY_SANDBOX=1`；配置更新后重建 Cloud。缺少配置时不允许创建订单或确认付款，返回 HTTP 503。本次本地模拟支付验证不代表正式收款已开通。

### 配置账号与启动 Worker

先复制 `.env.example` 为 `.env`。账号可以稍后配置；没有 Key 时仍可编辑、上传和保存草稿。

| 账号 | 开通与配置 |
| --- | --- |
| [火山方舟](https://console.volcengine.com/ark) | 填写 `ARK_API_KEY`、`ARK_MODEL`、`ARK_BASE_URL`；文字模型将 `ARK_VISION` 设为 `false`。Coding Plan 是否允许网站服务调用需按套餐确认 |
| Packy（与 `packy-imagegen` 技能一致） | 将技能的 `OPENAI_API_KEY`、`OPENAI_BASE_URL` 分别填入 `PACKY_API_KEY`、`PACKY_BASE_URL`；默认地址 `https://slb-v1.api.fan`，默认模型 `gpt-image-2.6-flare`，也可显式选择 `gpt-image-2.6-sunburst` |
| [阿里百炼](https://bailian.console.aliyun.com/) | 仅用于 CosyVoice 语音，填写 `DASHSCOPE_API_KEY`、业务空间及地域；默认模型为 `cosyvoice-v3.5-plus`。`ALI_TTS_MODEL` 仅保存备选通用模型，不用于克隆配音 |
| [MiniMax 开放平台](https://platform.minimaxi.com/) | 注册、实名认证、开通 H3 视频 API，填写 `MINIMAX_API_KEY`；默认 `MiniMax-H3-Lite`，通过 V2 接口支持多图参考与首尾帧两种模式 |
| 角色资料网页检索 | Worker 使用必应 RSS 查询角色与作品，将标题、摘要及来源编号与用户描述一并交给配置的文本模型。检索无结果时在模型调用前结束，模型只能引用本次检索结果。 |

所有正常注册账号都可按余额使用生成服务。填写 `GENERATION_PUBLIC_URL` 为本站 HTTPS 根地址，并用 `openssl rand -hex 32` 生成 `GENERATION_WORKER_TOKEN`。模型服务由平台统一配置，普通用户没有供应商账号配置入口。

填写 `GENERATION_ADMIN_USERS` 为允许配置平台参数的现有用户名，重启 cloud 后登录网页，进入“平台参数”。管理员可以保存模型、地址及 Key；Key 输入留空保留，勾选清除则停用。普通账号无权读取或修改参数。参数采用 AES-256-GCM 加密保存到数据目录的 `settings/providers.db`，主密钥默认在 `secrets/provider.key`，也可通过 `PROVIDER_MASTER_KEY_FILE` 指定。备份和迁移必须保留配套的数据库与主密钥，不能仅复制数据库。默认文件权限为 0600；Windows 部署还应限制目录 ACL。

配置优先级为默认值 → 环境变量 → 数据库；数据库中的显式空 Key 会禁用环境中的同名 Key。浏览器读取参数时不会获得已存 Key；Worker 领取任务时只接收该任务需要的平台配置。参数变更用于新领取的任务，模型名称仍由提交快照固定。命令行也支持 `--configure-provider <平台>` 从标准输入读取参数 JSON、`--test-provider ark` 检查已保存的方舟配置。管理参数与使用生成额度是独立权限。

图片请求与绘画技能使用相同的 Images API：没有参考图时向 API 根地址追加 `/images/generations` 发送 JSON；有参考图（包括原图整理、基准图与首尾帧修改）时追加 `/images/edits` 发送 multipart 文件。仅配置域名时自动使用 `/v1`，已配置 `/v1` 时直接使用。参数固定为 `n=1`、`size=auto`、`quality=medium`、`output_format=png`，读取 `data[].b64_json`，不下载外部图片链接。单次请求最多等待 600 秒，超时标记待核实，不自动重发付费请求。

默认使用阿里百炼 `qwen-image-3.0-pro` 生成图片并整理参考图，复用 `DASHSCOPE_API_KEY`，北京地域 2K 纯文生图每个候选 0.50 元（5 积分），带一张参考图 0.52 元（按候选向上取整为 6 积分）。若 Packy 线路恢复，可配置 `IMAGE_PROVIDER=packy` 并重新创建 cloud 服务。按任务快照执行，无自动切换或跨供应商重试。

默认视频为 5 秒 768P：H3-Lite 参考价 1.30 元，前五张参考图免费，超出部分每张 0.13 元；480P 为 0.80 元。H3/Highspeed/Max 也可在平台参数中选择，报价随模型、分辨率和参考图数量变化。Lite 不支持 2K，标准 H3 不支持 480P。以 [MiniMax 官方价格](https://platform.minimax.cn/docs/pricing/overview) 及账号实际账单为准。

使用与下文部署方式一致的 `dc` 函数：

```sh
dc --profile generation up -d --build cloud generation-worker
dc logs --tail=100 generation-worker
```

ECS 下载系统依赖较慢时，可在构建阶段指定镜像站；这些参数不影响运行时的模型接口配置：

```sh
dc --profile generation build \
  --build-arg ALPINE_MIRROR=https://mirrors.aliyun.com/alpine \
  --build-arg DEBIAN_MIRROR=https://mirrors.aliyun.com/debian \
  --build-arg PIP_INDEX_URL=https://mirrors.aliyun.com/pypi/simple \
  cloud generation-worker
dc --profile generation up -d --no-build cloud generation-worker
```

Worker 是单进程串行队列，使用 Python、`websocket-client`（CosyVoice 官方双向流式接口）和 FFmpeg，不需 GPU。容器上限 1 CPU、1 GiB 内存，临时目录 384 MiB；复杂素材可能需要降低输出参数或调整资源。仅启动一个 Worker，配合单 cloud 实例。下载仅接受允许域名的 HTTPS 公网链接；如供应商 CDN 变化，核对后再更新 `MEDIA_HOST_SUFFIXES`。

媒体处理输出透明 GIF、PNG 序列 ZIP 和原视频；调整抠色、尺寸、帧率后可复用原视频重新导出。自动检查只提示首尾像素差、透明区域，实际循环和抠图边缘需人工预览。首版不提供客户端一键导入 ZIP。

本地 Go 回归覆盖账号隔离、草稿冲突、积分持久化、并发扣费、幂等、取消退款、旧项目迁移、任务租约恢复、发布冲突和参数加密存储；Python 测试覆盖请求结构、避免重复付费、CosyVoice 流式协议及真实 FFmpeg 透明导出。Linux Docker 的 Cloud 与 Worker 已部署到正式 ECS，17 项 Worker 测试通过。真实模型结果与剩余音色验收范围见[联调记录](../docs/generation-validation.md)。

## 网页

网页随二进制一起分发（`web/` 下的页面、脚本、样式和 `web/img/` 下的图片，编译时嵌入），不需要单独部署静态文件。视觉沿用桌宠本体：黑色舞台、主题色、值班牌和状态灯；首页的设备屏是用网页画出来的演示，不是截图。

- 下载：三类发布包各一张牌，内容来自 `/api/app/releases`。
- 云空间按角色展示：每个自定义角色一张卡片，点开后分睡着、在忙、叫你三种状态，各自更换或移除动画和声音，还可以改名、删除、新建角色。桌宠正在使用的角色不能在网页上删除。
- Live2D 按模型文件夹合成一行，删除时整个模型一起删；可以上传整个模型文件夹。
- 没有被任何角色用到的文件单独列在"没有归属的文件"里，可以下载或删除。
- 右上角五个色点切换主题色，和硬件屏的时钟颜色是同一组，选择保存在浏览器本地。

页面只加载本站资源（CSP `default-src 'none'`），预览用户自己的图片和声音时使用 `blob:`。`web/img/` 里的角色图由 `tools/prep-web-art.ps1` 从桌宠渲染的透明底图裁剪而来：用 `DUTYON_THUMB_SIZE=720` 启动一次桌宠即可在 `~/.dutyon/thumbnails/` 得到高清缩略图。

正式服务：[https://dutyon.megrezsoft.com](https://dutyon.megrezsoft.com)。官方 2.0.16 起预置此地址；自行部署时可替换客户端的服务地址。

## 在 ECS 部署（已有 Nginx）

建议 Linux 主机至少 2 核、2 GiB 内存，安装受维护的 Docker Engine 与 Compose 插件。准备域名并将 A 记录解析到 ECS 公网 IP，安全组开放 TCP 80/443。8787 仅绑定本机回环，无需开放。正式主机复用已有 Nginx，不启动 Caddy。

```sh
git clone -b v2.0-dev https://github.com/marine841023/duty-on.git
cd duty-on/server
mkdir -p packages
# 在开发机使用最新受支持的 Go 编译；Windows PowerShell 用 $env:GOOS 等设置环境变量。
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dutyon-cloud-linux .
# 将本目录配置、runtime-data/ 和二进制上传到服务器的 /opt/dutyon-cloud。
# 以下在服务器该目录执行；CPU 架构不同需调整 GOARCH。
chmod +x dutyon-cloud-linux
dc() { docker compose -p dutyon -f compose.yaml -f compose.nginx.yaml "$@"; }
dc up -d --build cloud
dc ps
dc logs --tail=100 cloud
curl -f http://127.0.0.1:8787/healthz
```

宿主机安装 Nginx 和 Certbot，先仅配置 HTTP 的 `/.well-known/acme-challenge/`，webroot 为 `/var/lib/letsencrypt`，通过 `nginx -t` 并 reload。再申请证书：

```sh
sudo certbot certonly --webroot -w /var/lib/letsencrypt -d dutyon.megrezsoft.com
# 证书成功后才启用完整 HTTPS 配置；自建域名需替换示例中的域名及证书路径。
sudo cp nginx.conf.example /etc/nginx/conf.d/dutyon-cloud.conf
sudo nginx -t && sudo systemctl reload nginx
sudo systemctl enable --now certbot-renew.timer
curl -f https://dutyon.megrezsoft.com/healthz
```

确保 Certbot 的 deploy hook 在续期后执行 `nginx -t && systemctl reload nginx`；timer 名随发行版可能为 `certbot.timer`。容器镜像不含 shell、tar 或系统软件包，健康检查由程序自身的 `--healthcheck` 模式完成。生产主机使用的静态 Docker 及 CLI 插件需由管理员单独跟进官方安全版本，不受 dnf 自动升级管理。

`172.30.84.0/24` 是 Compose 内网；若与 ECS/VPC 网络冲突，需同时修改子网、固定 IP 和 `--trusted-proxy`。宿主 Nginx 模式仅信任网关 `172.30.84.1/32`；Nginx 覆盖外部传入的 X-Real-IP。

## 独占 80/443 的新主机（可选 Caddy）

不使用 Nginx 覆盖配置；使用 `Dockerfile` 在容器内构建 Go 程序，Caddy 自动申请和续期证书。域名须可从公网访问且指向本机：

```sh
cp .env.example .env
# 编辑 .env，将 DUTYON_DOMAIN 改成真实域名。
docker compose -p dutyon --profile production up -d --build
docker compose -p dutyon ps
# 本节部署在后续发布/备份步骤中使用这个 dc 函数：
dc() { docker compose -p dutyon "$@"; }
```

此模式只信任 Caddy 的 `172.30.84.3/32`，Caddy 覆盖 X-Real-IP；HTTP/3 可选开放 UDP 443。两种模式不能同时运行。

没有域名时可先仅启动 cloud，在 ECS 本机使用 `http://127.0.0.1:8787`，或通过 SSH 转发到本机测试。公网账号使用 HTTPS。以下命令使用与部署模式对应的 `dc` 函数。

## 发布安装包和 OTA

先在 Windows 执行 `tools/build-package.ps1`，将所需包复制到服务器 `server/packages/`。三个类型分开发布；更新包根目录必须有 `dutyon-pet.exe`，安装包 ZIP 根目录必须有对应版本的 NSIS 安装器。

```sh
dc exec -T cloud /usr/local/bin/dutyon-cloud --data /data --kind installer --publish /packages/DutyOn_2.0.16_x64-setup.exe --notes '正式云服务上线'
dc exec -T cloud /usr/local/bin/dutyon-cloud --data /data --kind bundle --publish /packages/DutyOn-v2.0.16.zip --notes '安装包 ZIP'
dc exec -T cloud /usr/local/bin/dutyon-cloud --data /data --kind update --publish /packages/DutyOn-update-v2.0.16.zip --notes '正式云服务上线'
curl -f https://dutyon.megrezsoft.com/api/app/releases
```

版本取自文件名。发布先校验包结构，再写入 SHA-256 寻址文件，最后更新当前版本指针。客户端检查后的下载固定 SHA-256，新发布不会换掉下载中的包。旧版本文件保留用于已有下载；暂不自动清理。发布命令由服务器管理员通过 SSH 执行，**没有公开的发布 HTTP 接口**，一次只运行一个发布命令。可重新发布已保存的旧包回退当前指针；已升级客户端不会自动降级。

ZIP 外包装是安装器压缩包，不是便携版。服务端检查 ZIP 目录和所需文件，不替代杀毒、代码签名或发布者对包内容的审核。OTA 依赖 HTTPS 保证来源真实性，SHA-256 用于传输完整性校验。

## 配置桌宠

桌宠默认使用 `https://dutyon.megrezsoft.com`，在云账号窗口可注册或登录。未登录也可检查 OTA。自建服务可在登录窗口填写 `https://你的域名`（不带路径），或在 CMake 配置阶段覆盖默认值：

```sh
cmake -S device -B device/build -DDUTYON_CLOUD_URL=https://你的域名
cmake --build device/build --config Release
```

已有非空自定义地址优先于编译默认值。云端文件在桌宠中选择“从云端恢复”下载。上传文件不会自动建立角色配置：自定义角色的动作映射仍在桌宠里设置，然后随配置备份。恢复会覆盖同名本地文件和云同步白名单配置，请先保存需要的本机内容。

### 同步规则

桌宠每分钟和云端对一次账，网页上的修改不需要手动恢复：

| 情况 | 结果 |
| --- | --- |
| 只有本机改了设置 | 上传到云端 |
| 只有云端改了设置（网页或另一台电脑） | 取回并立即应用到桌宠 |
| 两边都改了设置 | 都不覆盖，桌宠提示选择："从云端恢复"用云端的，再点一次"立即同步"用本机的 |
| 本机有、云端没有的文件 | 以前同步过且没被角色用到：是在网页上删的，本机那份移到 `~/.dutyon/cloud-trash/`；否则是新文件，上传 |
| 云端有、本机没有的文件 | 以前同步过且没被角色用到：是在本机删的，云端跟着删；否则下载 |
| 同一个文件两边内容不同 | 云端在别处变过则提示先恢复，否则上传本机版 |

"被角色用到"指当前设置里某个角色的动画或声音正在用这个文件，或它属于正在使用的 Live2D 模型；这类文件不会被删除。云端清单为空而本机记着同步过不少文件时，按服务端异常处理，不删除本机文件。

设置带版本号。网页和 2.0.17 起的桌宠保存时都带 `If-Match`，版本对不上就不覆盖。2.0.16 及更早的桌宠每分钟无条件上传本机设置；一旦云端设置被网页或新版桌宠改过，这种无条件上传只有内容相同才会被接受，否则返回 412，旧版桌宠显示同步失败，"从云端恢复"一次后恢复正常。从没在网页上改过设置的账号不受影响。

## 存储与备份

云同步配置仍读取旧的 `config.json` 和 `config.json.guard`。用户首次成功带版本号保存后，以同目录的 `config.protected.json` 为准：文件内容就是快照，文件存在即表示禁止旧客户端覆盖。备份请保留整个数据卷；回滚旧服务需同时恢复升级前备份，否则看不到升级后保存的配置。

服务是单实例 JSON/文件存储，平台参数另存加密 bbolt 数据库；不能运行多个 cloud 副本共同写同一数据卷。普通请求中的写入有进程内互斥及临时文件替换。数据卷包含密码哈希、会话令牌、配置、上传内容、发布包和参数主密钥，应限制访问并定期备份；不要提交到 Git。外置的 `PROVIDER_MASTER_KEY_FILE` 需单独备份。

```sh
# Linux 宿主执行；先定位数据卷，再暂停服务，退出时自动恢复启动。
# 不要执行 down -v。备份包含账号及令牌，按私密数据保管。
(
  set -eu
  umask 077
  data_dir=$(docker inspect "$(dc ps -aq cloud)" --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Source}}{{end}}{{end}}')
  test -n "$data_dir" && test "$data_dir" != / && sudo test -d "$data_dir"
  trap 'dc start cloud' EXIT
  dc stop cloud
  sudo tar -C "$data_dir" -czf "$PWD/dutyon-backup.tar.gz" .
  sudo chmod 600 "$PWD/dutyon-backup.tar.gz"
)
```

恢复时先保留旧数据卷，准备空的目标卷；由宿主 tar 操作，不依赖 scratch 容器内的工具：

```sh
(
  set -eu
  data_dir=$(docker inspect "$(dc ps -aq cloud)" --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Source}}{{end}}{{end}}')
  test -n "$data_dir" && test "$data_dir" != / && sudo test -d "$data_dir"
  dc stop cloud
  # 仅使用可信的自有备份；失败时保持停止，排查后再 start。
  sudo tar -C "$data_dir" -xzf "$PWD/dutyon-backup.tar.gz"
  sudo chown -R 10001:10001 "$data_dir"
  dc start cloud
)
```

恢复应使用空数据卷或先保留旧卷，否则归档不含的旧文件仍会存在。升级服务端先重新编译/上传二进制（预编译模式），再执行 `dc up -d --build cloud`，不删除数据卷。

## API 与限制

| 接口 | 用途 |
| --- | --- |
| `GET /healthz` | 存活检查 |
| `POST /api/auth/register` / `login` | `{username,password}` → `{token,username}` |
| `POST /api/auth/logout` | 注销当前 Bearer token |
| `GET /api/profile` | 用户名、配额和用量 |
| `GET/PUT /api/sync/config` | 获取 `{config:{...},rev}` / 保存白名单配置对象，返回新的 `rev`；`If-Match: "rev"` 不匹配时返回 412 和当前 `rev` |
| `GET /api/sync/manifest` | `[{path,size,sha256}]` |
| `GET/PUT/DELETE /api/sync/file?path=...` | 文件下载、原始字节上传、幂等删除 |
| `GET /api/app/version` / `download` | 当前更新包；下载可用 `?sha256=...` 固定版本 |
| `GET /api/app/releases` | update、installer、bundle 当前元数据及下载链接 |
| `GET /api/app/artifact?kind=...&sha256=...` | 不可变发布包 |
| `/api/generation/project`、`upload`、`asset` | 私有草稿与生成素材 |
| `/api/generation/estimate`、`submit`、`cancel`、`resume` | 确认费用、提交与恢复任务 |
| `/api/generation/select`、`remove`、`publish` | 候选选择、清理及发布到同步配置 |
| `/api/generation/worker/*` | Worker 专用令牌与租约接口，不使用用户登录令牌 |
| `GET /api/admin/status` | 当前账号的平台参数管理权限 |
| `GET/PUT /api/admin/providers` | 管理员读取脱敏参数 / 加密保存，PUT 带 `?provider=ark\|packy\|aliyun\|minimax` |
| `POST /api/admin/providers/test?provider=ark` | 测试已保存的方舟配置 |

profile/sync 使用 `Authorization: Bearer <token>`。账号名 3–32 位字母数字/下划线/连字符；密码 6–1024 字节，PBKDF2-HMAC-SHA256 加盐存储。令牌有效期约 90 天，活动时续期、按小时节流持久化。网页令牌仅放当前标签页 sessionStorage。首版无密码找回、邮件验证、账号删除或公开内容市场。

文件只允许 `animations/` 和 `live2d/` 内具体路径，拒绝路径穿越和 Windows 保留文件名。单文件 50 MiB、每账号 500 MiB；配置快照最大 1 MiB，不接受本机账号密钥等非白名单字段。支持 PUT `If-Match: "sha256"` 或 `If-None-Match: *` 防止并发覆盖，冲突返回 412。认证按来源 IP 限流，并限制哈希及文件传输并发；大量公开注册需进一步接入运营侧防滥用措施。

## 本地验证

```sh
cd server
go test ./...
go vet ./...
go run . --addr 127.0.0.1:8787 --data ./data
```

测试覆盖账号持久化/注销、跨用户隔离、配置过滤、非法 JSON/路径、配额、并发清单、上传前置条件、三类发布与固定版本下载。正式 Nginx + Docker 部署已通过 HTTPS、C++ 客户端同步及三类下载验收；自建部署仍需在自己的环境验证。
