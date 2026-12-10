# `neue` 核心子系统详细设计文档

本文档深入拆解 `neue` 的四大技术子系统：**确定性编辑器内核**、**Vault 文件系统与持久化引擎**、**零 cgo 原生模块（Rust / Swift）** 以及 **Toolkit 与自动化子系统（CLI / IPC / 终端 / 混合浏览器 / 外部 IDE 桥接）**。

---

## 1. 确定性编辑器引擎（`internal/editor/`）

### 1.1 核心模型
- **不可变 AST（`internal/editor/doc`）**：文档由带唯一稳定 `doc.ID` 的块节点与行内 Item 树构成，支持任意视图无锁读取快照。
- **可逆事务引擎（`internal/editor/engine`）**：所有编辑操作以 `vocab.Input`（携带 `Intent` 与时间戳）进入 `Engine.Do(viewID, input)`，编译后的 Policy 管道产出最小化原子变更并进入撤销栈（`history`）。
- **记忆化展示层（`internal/editor/present`）**：将 `doc` 快照与各 Policy 的视觉装饰（幽灵语法标记、代码行聚焦、标签胶囊、Wikilink 下划线、拼写波浪线、查找高亮）按块级缓存生成 `Presentation`，避免未改动的块重复计算。

### 1.2 Policy 隔离与核心策略矩阵（`internal/editor/policies/`）
超过 30 个策略彼此完全隔离，由 `internal/editor/policy` 统一编排顺序并在开发模式（`manifest.Checked = true`）下校验每个重写声明是否越界：

| 策略分组 | 关键包 | 职责 |
| --- | --- | --- |
| **基础编辑与导航** | `core`, `navigation`, `deletion`, `history`, `scopes`, `words`, `cjk`, `pairs`, `rollback` | 光标/选区扩展、括号匹配（`⌘⌥\`）、UAX #29 + ICU CJK 分词、自动配对与 **单次 Backspace 智能回滚** |
| **Markdown 与排版** | `blocks`, `formats`, `lists`, `markdown`, `notation`, `typography`, `tables`, `figures` | 标题/块移动、加粗/斜体/行内代码(`⌘⌥E`)/删除线(`⌘⇧X`)/高亮(`⌘⇧H`)/波浪下划线(`⌘⇧U`)、隐藏列表标记、表格编辑、浮动图文混排 |
| **公式与代码** | `formulas`, `latexsuite`, `code` | `untie` TeX/Typst 公式渲染、`mk`/`dm`/微积分/矩阵 LaTeX Suite（`${1:default}` 占位符与矩阵 `Tab`/`Enter`）、围栏自动补全、Shiki 风格 `[!code focus]` 与行号 |
| **知识连接与 Obsidian** | `obsidian`, `tags`, `outline`, `find`, `statistics`, `spelling`, `guides`, `feedback` | `[[wikilink]]` 补全与解析、YAML/TOML Frontmatter、`> [!callout]`、`<details>`、`#nested/tag` 扫描、大纲、页内查找、字数统计与拼写检查 |

### 1.3 块级无损 Markdown 往返（`internal/app/markdown/`）
- 导入外部 `.md` 文件时记录原始源块边界与语义哈希（`ImportSource` / `blockSemanticHash`）。
- 保存时仅对被编辑的块重新序列化，未改动的 Frontmatter、HTML 注释、未知 Obsidian 扩展语法、原始换行风格（CRLF/LF）**逐字节原样保留**，杜绝“打开再保存产生全篇无关 Git diff”。

---

## 2. Vault 文件系统与持久化（`internal/app/vault/`）

### 2.1 并发锁层级（严防死锁）
`vault.Manager` 严格遵守如下单向加锁顺序：

```text
Manager.treeMu (RWMutex)   ──▶   Manager.lockPath(canonicalPath)   ──▶   Manager.mu (状态内存锁)
```

- **单文件操作**（`SaveNote`、`CreateNoteInDir`、`RenameNote`、`MoveNote`、`DuplicateNote`、`TrashNote`）：持 `treeMu.RLock()` + 目标路径锁（多路径按字典序获取）。
- **目录级树操作**（`CreateFolder`、`RenameFolder`、`MoveFolder`、`TrashFolder`、`RestoreTrashedFolder`）：持 `treeMu.Lock()`，与所有文件保存和后台扫描严格互斥。
- **后台扫描防陈旧发布**：每次目录树变更递增 `treeGen`；后台扫描完成准备发布到 `VaultIndex` 前比对 `treeGen`，若期间发生目录变更则丢弃陈旧快照并重试。

### 2.2 原子操作、安全边界与崩溃恢复
1. **路径与符号链接防御（`tree_paths.go`, `fileops_folder.go`）**：
   - 所有目录/文件操作通过 `EvalSymlinks` 与 `filepath.Rel(vaultRoot, ...)` 锚定在所属 Vault 根或 `<dataDir>/trash` 内；拒绝修改或移动任何已挂载 Vault 根目录及其物理祖先（基于 `os.SameFile` 跨 APFS 大小写别名识别），逐段创建目录时拒绝穿透已有符号链接父目录。
   - 文件/目录名校验：NFC 比较但保留磁盘原始拼写（兼容 macOS NFD 目录名不产生误删）；按 UTF-8 边界截断生成回收站名称避免 `ENAMETOOLONG` 无限重试；排他创建（`O_CREATE|O_EXCL`）与 Darwin `renamex_np(RENAME_EXCL)` 消除 TOCTOU 覆盖窗口。
2. **跨卷安全转移（`tree_transfer.go`, `tree_copy_unix.go`）**：
   - 跨文件系统移动/回收目录时先用 `os.Lstat` 校验条目类型：原样保留符号链接、遇到 FIFO/Socket/设备文件立即报错终止（防阻塞 UI），完整复制至操作独占临时目录并发布后再移除源目录。
3. **崩溃恢复日志（`folder_journal.go`）**：
   - 目录重命名/移动/回收前先写入持久化意图日志 `folder_journal.json`，启动 `loadState()` 时自动回放修复因进程异常退出造成的磁盘路径与 `vaults.json` 元数据不同步。
4. **3 级优先级异步落盘与草稿恢复（`internal/ui/window/disk_autosave.go`, `internal/app/vault/drafts.go`）**：
   - 写入分级：`P0`（当前编辑/置顶）> `P1`（后台打开笔记）> `P2`（元数据），最长等待不超过 `2s`；原子写临时文件 + 父目录 `fsync`，自保存指纹抑制 macOS 虚假外部冲突。
   - 发生写入失败或崩溃前，未落盘内容持久化到 `<dataDir>/drafts/`；下次打开自动弹出非阻塞 Draft Recovery 横幅（保留恢复稿 / 丢弃），且存在与磁盘不同的恢复稿时严禁文件树 Trash 静默清除。

### 2.3 空目录索引与统一标签引擎
- **空目录索引（`index.go`, `index_dirs.go`, `watch.go`）**：在 `WalkDir` 单遍扫描中同时收集 `dirs`（尊重 `.git`/`.obsidian`/`.trash`/`node_modules`/点目录忽略规则），`buildVaultDirTrees` 将有笔记目录与空目录求并集，Watcher 同步处理目录创建/删除/重命名事件（并在外部目录重命名时迁移 `PageKey`/Pin/Recents，删除事件二次 `os.Stat` 防误删）。
- **统一标签引擎（`internal/text/tags/`, `internal/app/vault/tags.go`）**：Go 与 Rust `vaultcore` 共用同一套 Frontmatter（YAML/TOML）+ 行内 `#nested/tag` 规范（含一致性测试语料库），`TagSnapshot` 基于位图（bitset）提供 O(1) 多标签 AND/NOT 交并过滤与共现标签（Co-occurring Facets）计算。

---

## 3. 零 cgo 原生模块架构（`modules/`）

所有原生模块均基于 Evil MyGo 的 `//mygo:native` 接口声明 + `go tool mygo generate` 生成绑定，运行时通过 `purego` 动态加载共享库，无 `cgo` 依赖；当共享库缺失或处于非目标平台时，通过 `fallback.go` 自动降级（返回纯 Go 实现或 `errors.ErrUnsupported`）。

| 模块 | 实现语言 | 位置 | 核心能力 | 降级策略 |
| --- | --- | --- | --- | --- |
| **`vaultcore`** | Rust（零外部 Cargo 依赖） | `modules/vaultcore/` | 并行扫描（`ScanSlim`/`Scan`）、单竞技场 Delta-Varint 倒排索引 + 按需 page-cache 校验、目录排名（`SearchFolders`）、模糊路径搜索（`FuzzyPaths`）、ARM NEON SIMD `f32` 余弦 Top-K 向量检索 | `fallback.go` + `fallback_parse.go`（完整纯 Go 实现） |
| **`weavonexport`** | Rust（Weavon v0.3.0） | `modules/weavonexport/` | 沙盒化 Markdown → PDF（零 TeX Knuth-Plass）/ HTML / DOCX / EPUB / LaTeX / Typst / ODT / RTF / PPTX / RST / Org / AsciiDoc / MediaWiki / JSON AST，支持内嵌本地图片资源、超时与协作取消 | `fallback.go`（纯 Go 导出回退） |
| **`webhost`** | Swift（macOS AppKit + WebKit） | `modules/webhost/` | 在 `MyGoSurfaceView` 上方直嵌原生 `WKWebView` 浮层，支持持久化/无痕 `WKWebsiteDataStore`、与 Go Lite Reader 双向 Cookie 桥接（`CookiesForURL`/`SetCookies`）、原生 OAuth 登录弹窗与关闭即回收 WebContent 进程 | `fallback.go`（返回 `errors.ErrUnsupported`，自动停留在纯 Go Lite Reader） |

---

## 4. Toolkit 与自动化子系统

### 4.1 无头 CLI 与本地 GUI IPC（`internal/app/cli/`, `internal/app/ipc/`）
- **脚本化与 AI 友好**：所有 CLI 子命令支持 `--json` 统一信封格式（`envelope.go`），并提供 `neue agent-guide`（`--human` / `--json`）输出面向 Agent 的自描述操作指南。
- **能力范围**：`vault`（列表/挂载/状态）、`note`（读取/创建/编辑/追加/删除，采用原子文件写 + 文件锁）、`search`、`tags`、`links`（反向链接与提及）、`outline`、`context`、`export`、`install`（安装 CLI 软链）与 `gui`（`open`/`focus`/`reveal`/`ping`）。
- **IPC 通信**：GUI 启动时在 `<runtimeDir>/ipc.sock` 创建权限为 `0600` 的本地 Unix Domain Socket 服务端；CLI 的 `gui` 子命令通过该 Socket 实时驱动运行中的 `neue` 窗口打开/聚焦指定笔记或目录。

### 4.2 内嵌纯 Go 终端（`internal/app/terminal/`, `internal/ui/window/terminal_pane.go`）
- 零外部依赖 PTY + VT100/ANSI/256 色/Truecolor 网格仿真器（`pty_darwin.go` / `pty_linux.go`），作为 `Page.Kind = "terminal"` 渲染在 Desk 窗格中。
- 支持回滚缓冲区选区复制/粘贴、可点击 OSC 8 / URL / 本地文件路径、可配置 Shell/登录 Shell/初始目录（当前笔记目录 / Vault 根目录 / 自定义）以及前台活跃任务关闭二次确认（`ConfirmClose`）。

### 4.3 混合轻量阅读器与 Web 浏览器（`internal/app/litebrowser/`, `internal/ui/window/browser_*.go`）
- **Lite 模式（纯 Go）**：将网页 HTML、远程 Markdown、RSS/Atom 订阅清洗为与 `neue` 一致的出版级只读排版，带目录侧栏、可配置延迟加载的视频封面卡片、**书签栏**以及基于 `os.OpenRoot` 的防符号链接逃逸一键 **Clip to Vault**。
- **Web 模式（macOS `webhost`）**：无缝升级到原生 `WKWebView` 浮层，支持持久化账号登录、Cookie 双向同步（Lite 模式可复用 Web 模式登录态）、多标签空闲超时自动卸载（`IdleUnloadMinutes`）。

### 4.4 代码块 ↔ 外部 IDE 实时桥接（`internal/app/idebridge/`, `internal/ui/window/code_ide_bridge.go`）
- 按 `⌘⌥O` 或点击代码块悬浮 `↗`，将当前围栏代码块导出至独立临时文件并唤起预设外部 IDE（VS Code / Cursor / Zed / Windsurf / 自定义 `{file}` 命令）。
- 监听临时文件保存事件，每次 `⌘S` 在 `engine.Engine` 生成号与只读守卫保护下以单次可撤销事务回写原代码块；关闭外部临时标签后自动冲刷最终内容并将焦点切回 `neue`。
