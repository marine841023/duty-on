# DutyOn 2.0.27：重构与本地系统验证

基线 v2.0-dev / 487436f；这是未发布工作区的验证，不是对已发布版本的测试证明。[原评审](refactor-review-v2.0.27.md)保留了修改前的现象与判断。以下命令除注明外从仓库根目录运行。

| 范围 | 验证入口与实际结果 |
|---|---|
| 客户端构建 | VS 2022 x64 Release、Linux AArch64 交叉构建均成功；独立 device/tests 测试可指定离线 JSON_INCLUDE_DIR，CTest 1/1 通过。主程序及预览工具共享布局；固定动画时钟对比 77 张预览图，全部哈希相同。隔离 Windows 桌面做了 5 轮菜单重复点击与退出。 |
| IDE 完成事件 | `node hooks/tests/bridge.test.cjs`：40 个 Windows 桥接场景通过；`node hooks/tests/opencode.test.cjs`：事件流通过；`python hooks/test_bridge_delivery.py`：本地 HTTP 成功、拒绝、服务错误和超时四种结果通过。未逐一启动七种真实 IDE 做听感测试。 |
| 云与同步 | server 下 `go vet ./...` 和 `go test -count=1 ./...` 通过。Windows 运行 `device/tests/run-cloud-sync-e2e.cmd`：C++ 客户端与临时 Go 服务完成上传、网页修改、删除、强制推送、冲突和文件引用保护。 |
| 网页创作台 | `python server/tools/test_generation_web.py`：一次性数据库、Playwright、真实 Edge；注册、新建角色、向导限制、保存并重新打开草稿通过，无页面脚本异常。可用 BROWSER_EXE 指定本地 Chromium 系浏览器。未向外部模型下单。 |
| 媒体 Worker | server/worker 下 `python -m unittest test_worker`：39 项通过。需要完整 FFmpeg；本机默认 IDE 附带的精简版有 4 个媒体错误，用 FFMPEG 指向 imageio-ffmpeg 0.6.0 随附的完整程序后通过。 |
| 部署及容器输入 | `python .userdata/test_deploy.py -v`：首次安装、素材缺失不更改现网目录、模拟重启失败切回旧版并保留设备数据，3 项通过。Docker 忽略规则另在临时 Go 模块用 moby/patternmatcher v0.6.0 验证源码、网页、占位文件和预编译程序放行，运行数据、密钥示例及备份路径排除，仅用虚拟路径。 |
| Windows 发布工具 | `powershell -File tools/test-release.ps1` 和 pwsh 均通过，包括版本错误、同名产物、许可证文件与远端附件不一致等反例。用重建的真实 Release EXE，在全新临时目录运行 `tools/build-package.ps1 -Dist <dir>` 后，`tools/verify-releases.ps1 -LocalOnly -Version 2.0.27 -Dist <dir>` 核验三件产物通过；未访问发布凭证或上传。 |

**改动范围。** 桌面进程清理与 Hook 菜单后台线程已拆开；云端生成按 HTTP、任务、存储、资产、Worker 拆分，网页按表单、任务与历史拆分。清除了已确认无效的内部变量、选择器及样式；不能排除外部调用的 C++ 公共接口保留。设备部署改为分阶段准备、校验后切换；发布工具核对 PE 版本、构建输入与产物完整性，构建和使用文档已同步。

**发布前仍需补验。** 无真实 ARM 设备部署及音频输出、SSH/文件系统原子交换、Windows 安装/升级/卸载、Docker 镜像运行和第三方线上联调；本机无可用 cgo 环境运行 Go race detector。Windows 全编仍报告 APIENTRY 重定义及运行库链接警告，未屏蔽。这些项目不计入“已通过”。
