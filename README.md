<div align="center">

<img src="docs/images/readme/intro-zh-CN.svg" width="840" alt="Kestray — 纯 Go 打造的本地全能桌面搜索">

简体中文 · [English](README.en.md) · [官网](https://kestray.wl.do/) · [Releases](https://github.com/Ciao1019/kestray/releases)

<a href="mygo.json"><img src="https://img.shields.io/badge/version-0.0.4-F21158" alt="版本 0.0.4"></a>
<img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows-F25F11" alt="支持 macOS 与 Windows">
<a href="https://github.com/egoist/mygo"><img src="https://img.shields.io/badge/built%20with-Go%20%2B%20MyGo-00ADD8?logo=go&amp;logoColor=white" alt="使用 Go 与 MyGo 原生开发"></a>
<a href=".github/workflows/ci.yml"><img src="https://img.shields.io/badge/CI-GitHub%20Actions-2088ff?logo=githubactions&amp;logoColor=white" alt="CI 工作流配置"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-C912D6" alt="AGPL-3.0 许可证"></a>

<br>

<a href="https://kestray.wl.do/#download"><img src="docs/images/download-macos-zh-CN.svg" height="56" alt="下载 Kestray macOS 版：Apple 芯片与 Intel"></a>
<a href="https://kestray.wl.do/#download"><img src="docs/images/download-windows-zh-CN.svg" height="56" alt="下载 Kestray Windows 版：x64 安装程序"></a>

<sub>当前版本 0.0.4 · <a href="https://github.com/Ciao1019/kestray/releases">全部安装包</a> · <a href="#从源码运行">从源码运行</a> · <a href="#完全本地与模型">完全本地与模型</a></sub>

<br><br>

<a href="https://hellogithub.com/repository/Ciao1019/kestray" target="_blank"><img src="https://api.hellogithub.com/v1/widgets/recommend.svg?rid=99286cacf3354c9695dcb852cd33f130&claim_uid=OTFpImdJ2BM4aef" alt="Featured｜HelloGitHub" style="width: 250px; height: 54px;" width="250" height="54" /></a>

</div>

<br>

https://github.com/user-attachments/assets/3950d166-0f33-4e37-b5e5-2d18fafb8702

**Kestray** 是一款完全运行在本机的桌面搜索客户端，使用 **Go** 与 **[MyGo](https://github.com/egoist/mygo) Native UI** 原生构建（零 Electron / WebView）。按下快捷键，文件名、文档正文、图片文字、语义内容、录音原话与视频字幕毫秒直达。

## 顶部灵动岛（macOS）

macOS 版默认开启屏幕顶部灵动岛，直接融入物理刘海区域：

- **无缝贴合**：MacBook 刘海屏由 GPU 直接绘制顶部内凹耳朵与纯黑材质，贴死屏幕最顶边与物理刘海零色差融合；无刘海屏 / 外接屏自动居中贴顶，透明区域 100% 点击穿透。
- **实时状态**：胶囊右侧实时展示文件扫描、正文/OCR 提取、语义向量编码、音视频识别进度条以及约 865 MB 模型下载百分比；空闲时极简收起，悬停轻微微胀提示防误触。
- **液态展开与滚轮交互**：点击胶囊或用鼠标滚轮 / 触控板下拉，直接在**同一个窗口内**以 120fps 阻尼弹簧变形展开搜索面板（固定内容宽度零重排抖动），上推滚轮、按 `Esc` 或失焦丝滑缩回刘海。
- **拖拽投递搜图**：从访达或浏览器拖着图片/文件靠近屏幕顶部，灵动岛自动检测拖拽并弹开蓝色投递区，松手即触发以图搜图或按文件名检索。
- **独立双入口**：灵动岛与全局快捷键（默认 `⌥ Space`）呼出的居中磨砂搜索框彼此独立、互不干扰，也可在菜单栏或「设置 › 快捷键与启动」中随时开关。

## 核心功能

- **毫秒级关键词与拼音**：双阶段检索（首轮即时从文件名前缀与 SQLite FTS5 返回，130 ms 后合并扩展关键词与语义结果）；支持中文拼音、首字母、多音字以及 `pdf:合同`、`in:Archive`、`>1mb`、`7d` 等筛选组合。
- **文档正文与 OCR**：支持纯文本、Markdown、代码、DOCX/XLSX/PPTX/EPUB 与 PDF 逐页提取；图片与无文字层 PDF 自动调用 macOS Apple Vision 或 Windows WinRT OCR（零自带 OCR 权重）。
- **本地语义与以图搜图**：基于 EmbeddingGemma 2（768 维）与内存 `int8` 量化预筛，可用大白话按意思搜文档和照片，也支持粘贴/拖入图片以图搜图。
- **语音搜索与视频字幕**：音频优先读取 `.lrc`/`.srt`/`.vtt`，其余由本机 whisper.cpp 转写并支持原位片段试听；视频优先读取外挂/内封字幕并提取关键帧画面向量与硬字幕 OCR，同时提供默认关闭的无字幕视频音轨转写开关。
- **启动器与只读 CLI / MCP**：内置应用启动、快速命令、计算器、图钉置顶与系统主题切换，并提供只读 CLI 与 MCP 接口供本地工具调用。
- **中英文界面**：默认跟随系统语言，也可在「设置 › 快捷键 › 界面语言」中切换。

## 界面预览

<p align="center"><img src="docs/images/readme/preview-indexing.jpg" width="100%" alt="Kestray 设置与索引进度主窗口"></p>

<p align="center">
  <img src="docs/images/readme/preview-instant.png" width="32%" alt="毫秒级关键词搜索与高亮">
  <img src="docs/images/readme/preview-voice.png" width="32%" alt="语音搜索与命中片段实时播放">
  <img src="docs/images/readme/preview-video.png" width="32%" alt="视频字幕搜索与关键帧预览">
</p>

## 常用快捷键

| 操作 | macOS | Windows |
| --- | --- | --- |
| 呼出 / 收起居中搜索框 | <kbd>⌥</kbd> <kbd>Space</kbd> | <kbd>Alt</kbd> + <kbd>Space</kbd> |
| 展开 / 收起顶部灵动岛 | 点击或滚轮下拉 / 上推 | — |
| 切换类型与检索引擎 | <kbd>Tab</kbd> / <kbd>⌘</kbd> <kbd>/</kbd> | <kbd>Tab</kbd> / <kbd>Ctrl</kbd> <kbd>/</kbd> |
| 进入结果预览 / 系统快览 | <kbd>→</kbd> 或 <kbd>⌘</kbd> <kbd>Y</kbd> | <kbd>→</kbd> 或 <kbd>Ctrl</kbd> <kbd>Y</kbd> |
| 打开 / 在访达或资源管理器显示 | <kbd>Enter</kbd> / <kbd>⌘</kbd> <kbd>Enter</kbd> | <kbd>Enter</kbd> / <kbd>Ctrl</kbd> <kbd>Enter</kbd> |
| 打开设置 / 收起搜索框 | <kbd>⌘</kbd> <kbd>,</kbd> / <kbd>Esc</kbd> | <kbd>Ctrl</kbd> <kbd>,</kbd> / <kbd>Esc</kbd> |

## 完全本地与模型

- 索引库位于本机应用数据目录（macOS：`~/Library/Application Support/Kestray/index`，Windows：`%APPDATA%\Kestray\index`），绝不修改或上传你的原文件，删除该目录即可清空索引。
- 语义搜索默认开启，通过本机 `llama.cpp` 加载 `EmbeddingGemma 2` GGUF 权重（约 865 MB，SHA-256 校验，仅监听回环地址）；语音转写使用本机 `whisper.cpp`。
- macOS 可在提示中开启「完全磁盘访问权限」以补扫受保护目录；未授权也可正常使用。

<details>
<summary>常用环境变量</summary>

| 环境变量 | 说明 |
| --- | --- |
| `KESTRAY_MODEL_DIR` | 指定语义模型目录（默认优先 `.app`/`.exe` 同级 `models/`，其次用户数据目录）。 |
| `KESTRAY_LLAMA_SERVER` | 指定 `llama-server` 绝对路径。 |
| `KESTRAY_WHISPER_CLI` / `KESTRAY_WHISPER_MODEL` | 指定本机 `whisper-cli` 与模型绝对路径。 |
| `KESTRAY_WHISPER_LANGUAGE` | 语音识别语言，默认 `auto`（可设为 `zh` / `en`）。 |
| `KESTRAY_FFMPEG` | 可选 FFmpeg 绝对路径（构建不捆绑 FFmpeg）。 |

</details>

## 从源码运行

需要 **Go 1.27.3+**（MyGo `v1.0.0-beta.14`）：

```sh
git clone https://github.com/Ciao1019/kestray.git
cd kestray
go run ./cmd/kestray  # 或 go tool mygo dev
```

<details>
<summary>本地打包与测试命令</summary>

```sh
# 打包 macOS arm64 与 Windows x64 本地包
sh scripts/build-desktop.sh

# 获取并校验 whisper.cpp v1.9.2 运行时
sh scripts/stage-speech.sh --fetch

# 代码检查与测试
gofmt -l . && go vet ./... && go test -race ./...
```

</details>

## Star History

<a href="https://www.star-history.com/?repos=ciao1019%2Fkestray&type=timeline&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
 </picture>
</a>

## 致谢与许可证

感谢 [MyGo](https://github.com/egoist/mygo)、[llama.cpp](https://github.com/ggml-org/llama.cpp)、[EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2) 与 [whisper.cpp](https://github.com/ggml-org/whisper.cpp) 等开源项目；设计灵感参考了 Everything、Listary、Raycast、Alfred、Findex 与 boring.notch。

Kestray 基于 [AGPL-3.0](LICENSE) 开源，Copyright © 2026 Ciao1019。
