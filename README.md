<div align="center">

<img src="design/logo/v2/kestray-horizontal.png" width="380" alt="Kestray logo">

**重新想象本地桌面搜索：纯 Go 原生触感，一句话、一段录音、一帧字幕，毫秒直达。**

简体中文 · [English](README.en.md)

<a href="mygo.json"><img src="https://img.shields.io/badge/version-0.0.1-F21158" alt="版本 0.0.1"></a>
<img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows-F25F11" alt="支持 macOS 与 Windows">
<a href="https://github.com/egoist/mygo"><img src="https://img.shields.io/badge/built%20with-Go%20%2B%20MyGo-00ADD8?logo=go&amp;logoColor=white" alt="使用 Go 与 MyGo 原生开发"></a>
<a href="https://kestray.wl.do"><img src="https://img.shields.io/badge/website-kestray.wl.do-2088ff" alt="Kestray 官网"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-C912D6" alt="AGPL-3.0 许可证"></a>

</div>

https://github.com/user-attachments/assets/3950d166-0f33-4e37-b5e5-2d18fafb8702

<div align="center">

<br>

<a href="https://kestray.wl.do/#download"><img src="docs/images/download-macos-zh-CN.svg" height="56" alt="下载 Kestray macOS 版：Apple 芯片与 Intel"></a>
<a href="https://kestray.wl.do/#download"><img src="docs/images/download-windows-zh-CN.svg" height="56" alt="下载 Kestray Windows 版：x64 安装程序"></a>

<sub>当前版本为 0.0.1，可前往 <a href="https://kestray.wl.do/#download">官网下载</a>（自动匹配设备）或 <a href="https://github.com/Ciao1019/kestray/releases">GitHub Releases</a>，也可以直接<a href="#从源码运行">从源码运行</a>。</sub>

<br><br>

[四大核心亮点](#四大核心亮点) · [界面与交互亮点](#界面与交互亮点) · [完全本地化](#完全本地化不绑架你的文件) · [功能全景](#功能全景) · [常用快捷键](#常用快捷键) · [模型与运行时](#模型与运行时) · [从源码运行](#从源码运行) · [参与贡献](#参与贡献)

</div>

<br>

Kestray 是一款完全运行在本机的桌面搜索客户端，目标平台为 **macOS** 与 **Windows**。
完全使用 **Go** 与 **[MyGo](https://github.com/egoist/mygo) Native UI** 原生开发——由 Go 直接驱动窗口绘制、字形排版、增量索引与系统监听，**零 HTML、JavaScript、WebView 或 Electron**。

| ⚡ 毫秒级即输即搜 | 🧠 语义、语音与字幕全覆盖 | 🔒 完全本地，零文件上传 |
| --- | --- | --- |
| 首轮查询不等待向量模型，敲下第一个字立即从文件名前缀、SQLite FTS5 与拼音索引返回结果；130 ms 后自动合并语义召回。 | 集文件名、文档正文、图片 OCR、本地语义向量、录音语音转写与视频字幕/画面文字于同一个浮动搜索框。 | 索引、向量、转写与模型推理全部留在你的电脑里运行，不上传任何文件、搜索词或记录。 |

---

## 四大核心亮点

不用在多个工具和目录之间来回切换——按下全局快捷键 <kbd>⌥ Space</kbd>（Windows 为 <kbd>Alt</kbd> + <kbd>Space</kbd>），一切线索都在同一个磨砂搜索框里展开：

| ⚡ 毫秒级搜索 | 🧠 本地语义搜索 |
| --- | --- |
| 输入或类别变化后立即取消上一轮查询，首轮优先从文件名前缀索引、SQLite FTS5 trigram 与近期记录中限量取候选；中文文件名支持拼音、首字母与多音字组合，再多文件也不用等。 | 基于 [EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2) 768 维统一向量空间，内存维护紧凑 `int8` 量化镜像做毫秒级预筛，再回 SQLite 按原始 `float32` 精确重排。只记得大概意思或无文字照片的画面，直接用大白话搜就行。 |
| **🎙️ 语音搜索与片段试听** | **🎬 视频字幕与画面搜索** |
| 开启语音转写后优先读取同名 `.lrc`、`.srt` 或 `.vtt`，其余音频交由本机 [whisper.cpp](https://github.com/ggml-org/whisper.cpp) 输出毫秒级时间戳文本。搜一句记得的原话，直接标出所在时间点并原位试听命中片段。 | 优先读取同目录外挂字幕（`.srt`、`.vtt`、`.ass`、`.ssa`）与内封软字幕轨，同时对关键帧提取画面向量与画面硬字幕 OCR（**不统计、不转写视频音轨**），搜一句台词即可定位到对应画面。 |

---

## 界面与交互亮点

### 设置与实时索引进度：点阵进度、范围可控、浅深自如

<p align="center"><img src="docs/images/readme/preview-indexing.jpg" width="100%" alt="Kestray 设置与索引进度主窗口：点阵进度条直观展示正文、语义、音频与视频字幕的处理进度"></p>

打开 Kestray 主窗口（或从菜单栏 / 托盘进入「设置与索引进度…」）即可查看各在线磁盘收录量、正文与 OCR、语义向量、音频转写与视频字幕的实时点阵进度与跳过/无权限统计。左上角可收起导航栏，右上角可切换浅色、深色与跟随系统主题；关闭主窗口后 Kestray 会继续驻留菜单栏 / 系统托盘。

### 浮动搜索框：即输即显、语音试听、视频定位

<p align="center">
  <img src="docs/images/readme/preview-instant.png" width="32%" alt="毫秒级关键词搜索与高亮">
  <img src="docs/images/readme/preview-voice.png" width="32%" alt="语音搜索与命中片段实时播放">
  <img src="docs/images/readme/preview-video.png" width="32%" alt="视频字幕搜索与关键帧预览">
</p>

日常搜索通过独立的**全局深色磨砂搜索框**呼出，不打断当前应用。结果按类型分组展开，面板高度随数量平滑变化；语义命中会带有脑电路图标的「语义匹配」标签。按 <kbd>→</kbd>（或 <kbd>⌘ Y</kbd> / <kbd>Ctrl Y</kbd>）滑入结果预览，可直接复制路径、定位文件或试听命中片段；点图钉可让搜索框在切换应用后保持显示。

---

## 完全本地化，不绑架你的文件

Kestray 将所有索引数据保存在当前用户的应用数据目录下：macOS 为 `~/Library/Application Support/Kestray/index`，Windows 为 `%APPDATA%\Kestray\index`。采用 SQLite WAL 与独立只读连接，**绝不修改或上传你的原始文件**；关闭应用后直接删除该目录即可清除全部本地索引，原文件不受任何影响。

- **首次打开与索引范围**：默认勾选文稿、图片、视频、音乐、桌面和下载，「其他本机位置」默认关闭。保存范围前不会启动扫描；文档、图片和视频的内容索引仅覆盖勾选范围，启用任一范围后音频内容索引覆盖全机未明确排除的用户目录。
- **智能排除与系统监听**：默认跳过系统内部目录、应用容器与缓存、隐藏工具链目录、`node_modules` / `target` / `DerivedData` 等依赖缓存以及常见敏感文件（如 `.ssh`、`.env`、私钥、证书），详见 [scan.go](internal/search/scan.go)。通过 macOS FSEvents 与 Windows ReadDirectoryChangesW 实时增量同步，每 15 秒检测一次磁盘挂载变化。
- **macOS 权限说明**：搜索启动磁盘与 `/Volumes` 下可浏览的本机卷，通过 MyGo PermissionFlow 检查「完全磁盘访问权限」。未授权时顶部会显示可关闭的提示，点击「打开隐私设置」即可授权，返回应用后自动补扫；未授权也能正常使用。

---

## 功能全景

| 领域 | 内置能力 |
| --- | --- |
| **毫秒级关键词与筛选** | 双阶段检索（首轮即时命中 + 130 ms 后扩展关键词与语义并发返回）；SQLite FTS5 trigram 精确匹配字面与双汉字；中文文件名拼音、首字母与多音字组合；支持 `pdf:合同`、`.pdf`、`in:Archive`、`>1mb`、`<=2gb`、`7d`、`30d` 及今天 / 昨天 / 本周 / 本月等条件组合，最多展示 100 条。 |
| **正文、图片与 PDF** | UTF-8 纯文本、Markdown、CSV、JSON、部分代码与 DOCX 主文档（上限 8 MiB）；macOS 原生 Apple Vision 与 Windows PowerShell WinRT OCR（零自带 OCR 权重）；PDF 逐页提取（macOS PDFKit / Windows Go 读取器，无文字层页自动渲染并 OCR，最多前 1500 页）；图片支持 PNG、JPEG、BMP、WebP（上限 24 MiB，静态 WebP 内存转换不改原图）。 |
| **本地语义与多模态** | 统一 768 维语义空间（EmbeddingGemma 2），长文档先编码首 / 中 / 尾三段并在空闲队列分批补全（最多 128 段）；内存 `int8` 量化预筛 + `float32` 精确重排，按文件 / 页码 / 时间点去重，语义结果最多补充 12 条，可用文字直接搜无字照片与概念。 |
| **音频语音转写** | 优先读取同名 `.lrc`、`.srt`、`.vtt` 歌词与字幕；无现成字幕时转换为 16 kHz 单声道并由本机 Whisper 输出毫秒级时间戳文本。原生及 FFmpeg 支持 `.mp3`、`.flac`、`.wav`、`.m4a`、`.ogg`、`.opus`、`.aac`、`.aiff`、`.caf`、`.wma` 等格式，预览卡片内置片段试听。 |
| **视频字幕与画面** | 仅处理字幕与画面（**不统计、不转写视频音轨**）：优先读取外挂字幕（`.srt`、`.vtt`、`.ass`、`.ssa`）与内封软字幕轨，同时抽取关键帧画面向量并识别画面硬字幕 OCR。优先使用系统原生播放器（推荐 H.264 + AAC 的 MP4），部分编码支持可选本地 FFmpeg 辅助解码。 |
| **浮动框与系统集成** | 全局快捷键随时呼出、图钉置顶、最近修改浏览、筛选与检索引擎面板、一键切换「应用 / 本机」；内置应用启动、快速命令（如锁屏 / 息屏、需二次确认的清空废纸篓）与计算器；开机自动启动、压缩优化索引库与浅色 / 深色 / 跟随系统主题。 |

---

## 常用快捷键

全局呼出快捷键可在「设置 › 快捷键」中切换：

| 操作 | macOS | Windows |
| --- | --- | --- |
| 全局呼出 / 隐藏搜索框 | <kbd>⌥</kbd> <kbd>Space</kbd> | <kbd>Alt</kbd> + <kbd>Space</kbd> |
| 展开最近修改（搜索框为空时） | <kbd>↓</kbd> | <kbd>↓</kbd> |
| 选择类型与检索引擎 | <kbd>Tab</kbd> 或 <kbd>⌘</kbd> <kbd>/</kbd> | <kbd>Tab</kbd> 或 <kbd>Ctrl</kbd> <kbd>/</kbd> |
| 进入结果预览 | 光标在末尾按 <kbd>→</kbd>，或 <kbd>⌘</kbd> <kbd>Y</kbd> | 光标在末尾按 <kbd>→</kbd>，或 <kbd>Ctrl</kbd> <kbd>Y</kbd> |
| 系统快速预览 | 预览内按 <kbd>⌘</kbd> <kbd>Y</kbd>，或查找为空时按 <kbd>Space</kbd> | 不支持 |
| 选择 / 打开文件 | <kbd>↑</kbd> <kbd>↓</kbd>、<kbd>Enter</kbd> | <kbd>↑</kbd> <kbd>↓</kbd>、<kbd>Enter</kbd> |
| 在访达 / 资源管理器中定位 | <kbd>⌘</kbd> <kbd>Enter</kbd> | <kbd>Ctrl</kbd> <kbd>Enter</kbd> |
| 打开设置与索引进度 | <kbd>⌘</kbd> <kbd>,</kbd> | <kbd>Ctrl</kbd> <kbd>,</kbd> |
| 清空输入 / 收起搜索框 | <kbd>Esc</kbd> | <kbd>Esc</kbd> |

> macOS 的「关闭显示器」只请求息屏，锁定时机取决于系统安全设置；Windows 的「锁定屏幕」会锁定当前会话。清空废纸篓需要明确确认，默认选中取消。

---

## 模型与运行时

语义搜索基于 [EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2) 768 维模型，通过 [llama.cpp](https://github.com/ggml-org/llama.cpp) 本机服务加载 [GGUF 量化权重](https://hf-mirror.com/ggml-org/embeddinggemma-2-GGUF)，**无需 Python**。模型与视觉/音频投影文件共约 **865 MB**：

- `embeddinggemma-2-Q8_0.gguf`：文本主模型。
- `mmproj-embeddinggemma-2-Q8_0.gguf`：图像与音频编码器。

语义搜索默认开启。缺少权重时自动从 `hf-mirror.com` 下载并校验 [model.go](internal/embedding/model.go) 中固定的版本与 SHA-256，校验通过才会加载。推理服务仅绑定本机回环地址、临时端口与随机密钥，不经过代理也不跟随重定向；关闭语义搜索或退出应用时自动停止进程。

语音转写使用本机 [whisper.cpp](https://github.com/ggml-org/whisper.cpp) 的 `whisper-cli`、多语种 `ggml-small-q5_1.bin` 与可选语音活动检测模型 `ggml-silero-v6.2.0.bin`，音频通过管道传给本机子进程，不会在线转写或在启动时下载语音模型。缺少语音资源时待处理任务会保留，其余搜索与画面识别仍正常可用。

<details>
<summary>路径查找顺序与环境变量</summary>

| 环境变量 | 作用与默认查找顺序 |
| --- | --- |
| `KESTRAY_MODEL_DIR` | 模型目录。优先该变量，其次查找与 `.app` / `.exe` 同级的 `models/`，最后使用用户数据目录下的 `models/`。 |
| `KESTRAY_LLAMA_SERVER` | `llama-server`（Windows 为 `llama-server.exe`）绝对路径。其次查找打包资源 `llama/`、Homebrew 或系统 `PATH`。 |
| `KESTRAY_WHISPER_CLI` | 本机 `whisper-cli` 可执行文件绝对路径。 |
| `KESTRAY_WHISPER_MODEL` | Whisper 模型文件绝对路径。 |
| `KESTRAY_WHISPER_LANGUAGE` | 语音识别语言，默认 `auto`，可设为 `zh` 或 `en`。 |
| `KESTRAY_FFMPEG` | 可选 FFmpeg 可执行文件绝对路径。其次查找资源目录 `ffmpeg/`、Windows 同级 `ffmpeg/ffmpeg.exe` 或系统 `PATH`。构建脚本不捆绑 FFmpeg。 |

Windows 版 `llama-server.exe` 与语音程序依赖 Microsoft Visual C++ 2015–2022 x64 运行库。

</details>

---

## 获取与从源码运行

可前往 [Kestray 官网](https://kestray.wl.do/#download)（自动识别设备）或 [GitHub Releases](https://github.com/Ciao1019/kestray/releases) 下载对应平台安装包：

| 平台 | 芯片 / 架构 | 安装包 |
| --- | --- | --- |
| macOS | Apple Silicon（M1 / M2 / M3 / M4） | macOS 13.3+ 安装包 |
| macOS | Intel | macOS 13.3+ 安装包 |
| Windows | x64 | Windows 10 / 11（64 位）安装程序 |

### 从源码运行

需要 **Go 1.27.3** 或更高版本，MyGo 固定为 `v1.0.0-beta.14`。基础关键词与正文搜索无需额外安装模型或推理运行时：

```sh
git clone https://github.com/Ciao1019/kestray.git
cd kestray
go mod download
go run ./cmd/kestray  # 或 go tool mygo dev
```

修改 `design/logo/v2/` 中的头像或单色 SVG 后，运行 `go generate ./...` 重新生成桌面端图标。

构建 macOS Apple Silicon 与 Windows x64 本地包：

```sh
sh scripts/build-desktop.sh
```

产物位于 `build/darwin-arm64/Kestray.app` 与 `build/windows-amd64/Kestray.exe`（可用 `KESTRAY_BUILD_DIR` 自定义输出目录；移动时请保留同级 `models` 及 Windows 下的 `llama`、`speech` 子目录）。脚本使用本地临时签名，不含商店签名、公证或安装器。

<details>
<summary>随包集成推理运行时与运行集成测试</summary>

#### 1. 随包打包 `llama.cpp b13435`

构建前将以下官方压缩包放到对应路径，脚本会校验 SHA-256 并提取所需运行文件；若 `.cache/models/` 已有上述权重文件，会自动复制到产物旁：

| 发行包 | 本地路径 |
| --- | --- |
| [macOS arm64](https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-macos-arm64.tar.gz) | `.cache/runtime/llama-b13435.tar.gz` |
| [Windows x64 CPU](https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-win-cpu-x64.zip) | `.cache/runtime/llama-b13435-bin-win-cpu-x64.zip` |

#### 2. 随包打包 `whisper.cpp v1.9.2`

在 Apple Silicon 构建机上准备好 CMake 与 Xcode 命令行工具后执行：

```sh
sh scripts/stage-speech.sh --fetch
```

脚本按 SHA-256 校验源码、Windows 二进制及约 191 MB 的模型资源（可用 `HF_ENDPOINT` 指定镜像）。此后运行 `scripts/build-desktop.sh` 会自动离线校验、编译并随包复制。

#### 3. 大规模与本地集成测试

```sh
# 10 万条模拟文件名的写入、查询与空队列基准
KESTRAY_TEST_SCALE=1 go test -count=1 -v -run '^TestLargeCatalog$' ./internal/search

# macOS 本地真实模型、文件监听与下载流程测试（需要权重、Vision、Swift 与 Samantha 语音）
KESTRAY_TEST_WATCH=1 KESTRAY_TEST_BUNDLE="$PWD/build/darwin-arm64/Kestray.app" \
  go test -count=1 -run '^Test(LocalModel|LocalWatch|ModelDownloadFlow)$' -v ./cmd/kestray

# 12 份临时长文档的向量覆盖与补全耗时
KESTRAY_TEST_SCALE=1 KESTRAY_TEST_BUNDLE="$PWD/build/darwin-arm64/Kestray.app" \
  go test -count=1 -run '^TestLongDocumentCoverage$' -v ./internal/search

# 本地音视频、字幕与播放测试（需额外设置 KESTRAY_TEST_FFMPEG）
KESTRAY_TEST_FFMPEG=/path/to/ffmpeg KESTRAY_TEST_BUNDLE="$PWD/build/darwin-arm64/Kestray.app" \
  go test -count=1 -v -run '^Test(LocalVideo|VideoPlayerUI|VideoCodecs)$' ./cmd/kestray ./internal/extract

# 对已有版本 9 索引只读测试首轮输入查询耗时
KESTRAY_TEST_READONLY_INDEX="/绝对路径/index.sqlite" \
  go test -count=1 -v -run '^TestReadOnlyTyping$' ./internal/search
```

</details>

---

## 参与贡献

欢迎通过 [GitHub Issues](https://github.com/Ciao1019/kestray/issues) 反馈问题或建议，也欢迎直接提交 Pull Request。提交改动前请确保以下检查通过：

```sh
gofmt -l .
go test ./...
go vet ./...
go test -race ./...
```

## Star History

<a href="https://www.star-history.com/?repos=ciao1019%2Fkestray&type=timeline&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
 </picture>
</a>

## 致谢与参考

- 交互与索引流程参考了 [Everything](https://www.voidtools.com/support/everything/using_everything/)、[Listary](https://help.listary.com/zh-Hans/options-index)、[Raycast](https://manual.raycast.com/file-search)、[Alfred](https://www.alfredapp.com/help/features/default-results/) 与 [Findex](https://findexmac.com/)：自动发现本机磁盘、在同一输入框内逐步呈现文件名与语义结果。
- 感谢 [MyGo](https://github.com/egoist/mygo)、[llama.cpp](https://github.com/ggml-org/llama.cpp)、[EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2) 与 [whisper.cpp](https://github.com/ggml-org/whisper.cpp) 等开源项目。
- 应用图标、横版标志与菜单栏模板说明见 [小红隼图标说明](design/logo/v2/README.md)。

## 许可证

Kestray 基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源。第三方组件保留各自许可：构建脚本自动收集 Go 依赖许可声明，`llama.cpp` 运行文件随附 MIT 许可，EmbeddingGemma 2 模型卡标注为 Apache 2.0，随包转写程序的 `speech` 目录保留 whisper.cpp、Whisper 与 Silero VAD 的许可声明。

Copyright (c) 2026 Ciao1019.
