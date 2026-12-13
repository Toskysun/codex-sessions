# Codex Sessions

独立的 Codex 本地会话管理工具，基于 magpie 的会话处理思路与界面交互抽取实现。不需要启动或安装 magpie。

## 使用

双击 `dist/codex-sessions.exe`，直接打开桌面主窗口。使用与 magpie 相同的 Wails + WebView2 外壳，复用 magpie 原始主题；没有浏览器地址栏、标签页或控制台窗口。关闭主窗口后会等待已开始的转换和账号刷新完成，确保续期凭据保存后再退出。

分发包 `dist/codex-sessions-windows.zip` 包含同一版本的程序、说明和许可证，以及 `branding` 目录中的 SVG、透明 PNG、多尺寸 ICO 和 Logo 预览；解压后双击程序即可使用。

左侧切换“会话”“项目”和“账号”，右上角切换深浅主题。界面采用紧凑工具栏，会话预览占主要宽度；窄屏仍保留全部导航。Windows 需要 Microsoft Edge WebView2 Runtime（与 magpie 相同）。

默认窗口为 1180×760，启动时按屏幕缩放后的可用工作区自动缩小并居中，保留标题栏和任务栏空间。

无法识别的旧 rollout 文件只显示为默认收起的“扫描提示”，不会在启动或刷新时弹出大块提示遮挡列表。需要排查时点击展开。

1. 默认不勾选任何会话，列表按文件最近修改时间降序排列。
2. 搜索标题、工作目录或会话 ID，按 provider、归档状态筛选。
3. 勾选所需会话，或点击“最近 5 / 10 / 20 条”。快捷选择会替换原选择，并仅作用于当前筛选结果。
4. 在目标 provider 下拉框选择 `openai`、`custom` 或从 Codex 配置、会话中检测到的其他 provider，点击“转换所选”并确认。刷新列表会保留仍可用的目标选择。
5. 转换后，在使用目标 provider 的 Codex 中继续原对话。之后需要改到其他 provider 时，再次转换即可，已追加的对话内容会完整保留。

转换不会修改 `config.toml`，不会调用模型 API。目标名称必须与 Codex 使用的 provider ID 一致；`custom` 不是所有自定义服务的通用名称。

默认读取 `CODEX_HOME` 或 `%USERPROFILE%\.codex`。程序数据默认存于 `%APPDATA%\codex-sessions`，可用 `--data` 指定其他目录。

## 按项目查看

打开“项目”，会话会按记录的工作目录自动分组，每个项目显示完整路径、会话数量和最近活动时间。可以搜索项目名称或路径，并按最近活动、项目名称、会话数量排序。

点击项目进入该项目的会话列表，继续使用搜索、provider／归档筛选、预览和转换。快捷选择仅作用于当前项目的筛选结果；切换项目会清空选择和会话筛选，避免带入其他项目的会话。刷新会保留当前项目和筛选条件。“全部项目”返回项目列表，“会话”查看所有项目的会话。

同名但路径不同的目录、项目子目录分别展示。Windows 路径会统一斜杠、尾部斜杠、大小写和扩展路径前缀；Unix 路径保留大小写区别。缺少工作目录的会话放在“未记录项目”，仍可预览和转换。分组只使用会话元数据，不扫描项目文件或修改工作目录。

## 多账号 auth.json

左侧打开“账号”，可以管理当前 Codex 目录下的 `auth.json`：

1. 点击“保存当前账号”，将现在的登录信息加入账号库。
2. 点击“批量导入 JSON”，在文件选择框中多选多个 auth.json 文件（名称可以不同）。每批最多 200 个文件，每个最多 1 MiB，总计最多 30 MiB。
3. 账号默认按文件名或邮箱命名，可重命名。相同身份会去重，更新的凭据会替换库中旧副本；单个无效文件不影响其他有效文件导入。
4. 关闭正在运行的 Codex，点击目标账号的“切换到此账号”，然后重新打开 Codex。
5. 切换前会把当前 auth.json 的最新内容保存并备份，点击“撤销上次切换”可恢复。删除账号只删除账号库中的副本，不删除当前 auth.json 或历史切换备份。

支持带 tokens.access_token 的 ChatGPT auth.json 和带 OPENAI_API_KEY 的 API Key auth.json。导入本身不会切换当前账号，也不会发送登录请求。界面不展示密钥或 token。

每个 ChatGPT 账号独立显示 5 小时、周额度的剩余／已用百分比，以及重置倒计时和本地重置时间。点击“时间节点”可查看导入、凭据更新、令牌续期、登录有效期、订阅到期、最近查询等时间；接口未提供的值显示为“未提供”，不会当作 0。API Key 按量计费，不提供 ChatGPT 订阅额度，卡片明确显示“不适用”。

软件启动时自动刷新一次已保存的 ChatGPT 账号额度；即使尚未打开账号页，也会完成这次查询。导入后会自动查询本次新增或更新的账号，保存当前账号后也会查询该账号。“每 10 分钟刷新”默认不勾选，手动勾选后开启，仅在账号页可见时按 10 分钟周期查询，最多同时查询 3 个账号。默认模式下，打开账号页和额度到期只更新本地显示；需要查询时使用每张卡片的“刷新额度”或工具栏的“全部刷新”。可按名称、邮箱搜索或按账号类型筛选。查询失败保留上次数据并显示错误，接口限流时遵守重试时间。额度快照随加密账号库保存，重启后可继续查看。

额度读取使用 `https://chatgpt.com/backend-api/wham/usage`，不调用模型。登录临近过期或被接口拒绝时，若凭据带 refresh_token，会向 `https://auth.openai.com/oauth/token` 续期并保存新凭据；不能续期的账号需要重新登录后导入。优先使用当前 auth.json 中 Codex 最新更新的凭据，不用旧副本覆盖已在外部更新的文件。时间来自接口或登录文件，登录文件中的时间仅供参考。

网络请求支持 `HTTPS_PROXY` / `HTTP_PROXY` / `ALL_PROXY`、`NO_PROXY`，未设置环境代理时读取 Windows Internet 选项的手动系统代理及例外列表。PAC 自动配置脚本不在解析范围内。

账号库与切换备份使用 Windows 当前用户的 DPAPI 加密，默认位于 `%APPDATA%\codex-sessions\accounts.vault`（自定义 `--data` 时随之改变）。该文件绑定 Windows 用户，不能直接复制给其他 Windows 用户使用。真正激活的 `.codex\auth.json` 仍保留 Codex 所需的原始 JSON 格式。账号切换只管理此文件，不改变 config.toml、provider 或会话归属。

```powershell
.\dist\codex-sessions.exe --home D:\CodexData --data D:\CodexSessionsData
.\dist\codex-sessions.exe --sqlite-home D:\CodexState --port 8765
.\dist\codex-sessions.exe --web  # 可选浏览器模式，默认不使用
```

## 功能与限制

- JSONL、Zstandard 压缩会话、归档会话、SQLite 标题与归属同步、按需正文预览。
- 首次读取只解析会话头；列表缓存元数据，转换直接查选中会话的文件索引，不为每一条遍历会话目录。
- 每次展示 60 条，按需加载更多；预览最多读取 8 MiB、100 条消息。
- 最近一分钟内写入的会话会跳过。转换前请关闭相关 Codex 会话，避免另一个进程同时写入。
- provider 不一致的会话会拒绝转换并提示检查。数据库繁忙或结构不兼容时会报告错误。
- 文件与多份 SQLite 数据库不能组成一个原子事务；转换失败时尝试回滚，原始副本与操作清单保存在 data 下的 `backups` 目录供异常处理。已有副本保留，不提供历史会话恢复页面或接口。强制中断后仍可能需要检查文件与数据库的一致性。
- 不包含网关、供应商登录、模型路由等 magpie 功能。

## 开发与验证

Go 1.26+。Windows 桌面版使用 Wails v3，与本地 magpie 锁定同一版本。普通构建不需要 Node.js。

```powershell
go test ./...
.\build.ps1
npm ci
npm test
go build -tags desktoptest -ldflags "-H windowsgui" -o dist/codex-sessions-test.exe .
node tests/desktop-smoke.cjs
```

UI 测试使用本机 Microsoft Edge，无需额外下载 Chromium。测试创建临时 Codex 数据，验证默认零勾选、筛选选择、预览、继续对话后再次转换、主题、默认收起扫描提示与窄屏布局。项目测试覆盖路径分组、同名目录、归档筛选、项目内选择与转换、分页及刷新后的项目变化。账号测试验证批量导入、去重、加密存储、重命名、切换、保存最新令牌及撤销。额度测试覆盖逐账号刷新、缺失窗口、失败缓存、限流、时间节点和 390–1440 像素布局。Go 用本机 HTTP 测试服务验证真实查询／续期路径、轮换令牌持久化、并发保护和代理规则；UI 拦截额度接口，不把合成凭据发到外网，不读取真实会话或 auth.json。桌面 smoke 测试会短暂显示原生窗口，在隔离 WebView2 数据目录内验证项目浏览、预览、账号导入/切换与关闭退出。仅 desktoptest 构建开放测试 DevTools 端口，正式版本不开放。

结构：`internal/store` 负责会话扫描、转换与失败补偿；`internal/accounts` 负责加密账号库和 auth.json 切换；`internal/web` 提供本地 API 和嵌入界面；`main.go` 负责启动，`desktop_windows.go` 托管原生主窗口。目前桌面外壳与账号加密支持 Windows，其他平台可用 `--web` 管理会话。

## Logo 与应用图标

标志把对话气泡与 `>_` 提示符组合，沿用界面的靛蓝强调色。侧栏、浏览器 favicon、Windows 窗口与程序文件使用同一套图标。

可编辑源文件为 `internal/web/assets/logo.svg`。`dist/branding` 提供 SVG、1024×1024 透明 PNG、包含 16–256 像素九种尺寸的 ICO，以及深浅背景预览图。

修改 SVG 后运行 `npm ci`、`npm run icons` 重新生成素材。生成脚本需要 Node.js、本机 Microsoft Edge 和 PATH 中的 MinGW `windres`，会同步更新嵌入 PNG、ICO 与 Windows x64 资源 `app_windows_amd64.syso`。这些生成文件随源码提供，普通 Go 构建直接使用它们，无需安装图标工具链。

许可与上游归属见 `LICENSE` 和 `THIRD_PARTY_NOTICES.md`。
