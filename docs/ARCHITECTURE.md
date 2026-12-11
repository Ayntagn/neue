# `neue` 系统总体架构文档

本文档描述 `neue` 的分层边界、启动与运行生命周期、数据存储拓扑、核心状态流转以及性能/内存架构设计。

---

## 1. 分层架构与依赖红线

`neue` 采用严格的单向分层架构，核心目标是保证**编辑器内核绝对无头、可确定性测试**，以及**纯 Go 业务层与原生 UI 渲染层彻底解耦**。

```mermaid
flowchart TD
    CMD["cmd/neue (入口与 CLI/GUI 分发)"] --> CLI["internal/app/cli + ipc"]
    CMD --> WIN["internal/ui/window (AppState 总控)"]

    WIN --> SHELL["internal/ui/shell (Field/Desk 舞台与交互)"]
    WIN --> PAGE["internal/ui/page (编辑器视图与排版)"]
    WIN --> UISET["internal/ui/settings (声明式设置页)"]
    WIN --> APP["internal/app/* (Vault/Workspace/Storage/Settings/Terminal/Browser)"]

    SHELL --> COMP["internal/ui/components + theme + motion"]
    PAGE --> COMP
    PAGE --> ED_ENG["internal/editor/engine + present"]

    APP --> ED_ENG
    APP --> CORE["internal/core/* (mdshortcuts/callout/snippets/templates)"]
    APP --> MODS["modules/* (vaultcore/weavonexport/webhost)"]
    APP --> TEXT["internal/text/* (query/tags/wordseg)"]

    ED_ENG --> ED_POL["internal/editor/policy + policies/*"]
    ED_POL --> ED_VOC["internal/editor/vocab + profile + doc"]
```

### 1.1 编辑器内核 §2.1 强制依赖约束
`internal/editor/imports_test.go`（`TestImportsFollowTheModuleTable`）在每次 `go test` 时通过 Go AST 静态检查强制守卫以下红线：

1. **`internal/editor/**` 严禁导入 `internal/app/*` 或 `internal/ui/*`**。
2. **`policies/*` 之间严禁互相导入**：所有策略只能通过 `doc`、`vocab`、`policy`（及可选 `internal/text/query`）协作。
3. **Kind 隔离**：只有白名单中的 `profiled` 策略（`blocks`, `code`, `find`, `figures`, `formats`, `formulas`, `latexsuite`, `lists`, `markdown`, `notation`, `obsidian`, `outline`, `spelling`, `tables`, `tags`, `words`）可以导入 `internal/editor/profile`、`internal/core/mdshortcuts` 与 `internal/core/callout`。
4. **标签语法共享白名单**：`internal/text/tags` 仅允许被 `internal/editor/profile` 与 `internal/editor/policies/obsidian` 导入，以确保编辑器内 `#nested/tag` 识别与 Vault/Rust 索引 100% 字节级一致。
5. **零 cgo 不变量**：整个 Go 工程始终在 `CGO_ENABLED=0` 下编译与测试；所有 Rust / Swift 原生能力均通过 Evil MyGo 的 `//mygo:native` + `purego` 动态加载，并强制提供纯 Go 降级实现。

---

## 2. 启动、分发与运行生命周期

入口位于 [cmd/neue/main.go](../cmd/neue/main.go)：

```mermaid
flowchart LR
    A["main()"] --> B{"GOGC 未显式设置?"}
    B -- 是 --> C["debug.SetGCPercent(50)"]
    B -- 否 --> D["保留用户 GOGC"]
    C --> E{"cli.IsCLICommand(args)?"}
    D --> E
    E -- 是 --> F["cli.Run() (无头模式 / IPC 客户端)"]
    E -- 否 --> G["manifest.Checked = IsDev()\nstorage.VerifyOnAutosave = IsDev()"]
    G --> H["window.MustRun()"]
    H --> I["打开 notebook.db + settings.json + vaults.json"]
    I --> J["启动本地 IPC Server + 挂载 Vaults + 恢复 Desk 树"]
    J --> K["进入 MyGo 主事件循环"]
```

### 2.1 关键生命周期节点
1. **内存紧凑策略**：默认设置 `GOGC=50`，在多 Vault 索引和编辑器运行期间将 Go 堆内存体积压缩约 40–50%。
2. **双模式单二进制**：同一 `neue` 可执行文件既可作为 GUI 应用启动，也可通过符号链接（`/usr/local/bin/neue` 或 Toolkit 设置页一键安装）直接运行无头 CLI 命令（如 `neue vault list --json`、`neue note read`、`neue gui open`）。
3. **单实例与外部文件打开**：macOS Finder 双击 `.md`、拖放至 Dock 或再次带路径运行 `neue` 时，通过 MyGo 单实例桥接进入 `AppState.HandleExternalPathsFrom`，自动挂载/打开文件并聚焦主窗口。
4. **优雅关闭（`AppState.Close`）**：
   - 等待进行中的磁盘自动保存（`waitDiskAutosaves`），同步刷盘所有脏磁盘会话；
   - 刷新 `settings.json`、`vaults.json`（含最近打开时间戳 `RecentOpened`）与 `DeskTree` 布局快照；
   - 关闭原生 `WKWebView` 会话、PTY 终端进程、外部 IDE 监听、文件系统 Watcher、Rust `vaultcore` 句柄与本地 IPC Socket。

---

## 3. 磁盘数据拓扑与双后端存储

`neue` 采用**双后端共存模型**：原生 SQLite 笔记本（Incipit 内置体验）与本地文件系统 Vault / Loose `.md` 文件无缝共存，**绝不向用户的 Obsidian Vault 写入私有元数据文件**。

```text
<AppDataDir>/                     # macOS: ~/Library/Application Support/dev.ayntagn.neue/
├── notebook.db                   # SQLite：原生 SQLite Sheet、Group、SmartGroup、Trash 与 Desk 布局
├── settings.json                 # 全局设置（Appearance / Presentation / Keymap / Policy / Toolkit / Bookmarks）
├── vaults.json                   # 挂载的 Vault 列表、path ↔ PageKey 稳定映射、Pin、RecentOpened、文件状态
├── folder_journal.json           # 目录重命名/移动/回收的预写崩溃恢复日志（启动自动回放）
├── drafts/                       # 崩溃安全恢复草稿（按 canonicalPath 哈希存储未落盘修改）
├── trash/                        # 安全回收站（<UTC-ts>-<name>/，支持 ⌘Z 精确撤销与 PageKey 恢复）
├── backups/                      # 定期笔记本备份快照
└── runtime/ipc.sock              # 本地 Unix Domain Socket（GUI 存活期间供 CLI 实时控制）
```

### 3.1 `PageKey` 稳定身份映射
- SQLite 笔记使用数字 `PageID`（字符串形式如 `"12"`）；
- 磁盘笔记通过 `vault.Manager` 维护双向映射：`absPath ↔ PageKey`（对外稳定 ID 为 `disk:<PageKey>`）。
- 当文件或整个目录被重命名/移动/恢复时，通过 `MigratePageKey` / `MigratePageKeyPrefix` + `rebindDiskPathPrefix` 原子迁移映射、打开中的 `diskSessions`、恢复草稿、File Tree 展开状态与 Desk 标签，保持书签/历史/打开状态不断裂。

---

## 4. 核心数据流与控制流

### 4.1 渲染与状态同步循环
`AppState`（`internal/ui/window`）是整个应用的单一事实来源编排器（Orchestrator），`shell.State`（`internal/ui/shell`）是无 I/O 副作用的纯 UI 状态机：

```mermaid
sequenceDiagram
    participant User as 用户输入 / 系统事件
    participant Win as window.AppState
    participant Core as Workspace / Vault / Engine
    participant Shell as shell.State
    participant UI as MyGo UI Surface

    User->>Win: 菜单/快捷键/文件事件/拖拽
    Win->>Core: 执行领域变更（编辑/保存/分屏/文件操作）
    Core-->>Win: 返回新快照 + Revision 递增
    Win->>Shell: 投影状态（Open / Active / Library / QuickLibrary / Appearance）
    Win->>UI: Invalidate() 触发重绘
    UI->>Shell: View(c) 构建声明式元素树
    Shell->>Win: 回调意图（OpenSheet / CreateNoteAt / OnTreeChanged / RunCommand）
```

### 4.2 多窗口与命令路由隔离
`neue` 支持多原生窗口并存（主窗口、浮动文件树 `fileTree.win`、导出窗口 `exportWindow`、图片检查器、链接浮窗等）：
- **严格窗口路由**：[routing.go](../internal/ui/window/routing.go) 与 [menu.go](../internal/ui/window/menu.go) 根据当前焦点的原生窗口分发命令。当浮动文件树拥有焦点时，仅允许文件树白名单命令（`⌘N`、`⌘⇧N`、`⌘R`、`⌘D`、`⌘⌫`、`⌘Z`、`⌘F`、`⌘W`、`⌘⇧B`、`⌘P`、`RevealInFinder`），其余主窗口命令全部禁用，彻底杜绝快捷键穿透误操作后台编辑器。
- **按需菜单同步**：`syncMenu()` 由 `menuDirty` + 快照指纹驱动，避免每帧无意义地跨 FFI 重刷 macOS 原生菜单栏。
- **内容浮窗的归属**：浮出的是一个 `ColumnID` 对应的视图，不是整篇笔记，也不是会话的副本。`Workspace` 在视图离开 Desk 时保留它的列号；停靠时将原列插回当前窗格旁，其他列不变。文件、终端和浏览器会话仍由原 `PageID` 持有。菜单先按实际目标窗口分发；从渲染回调发起的关闭经 `Window.Update` 排队，再由 `OnClose` 判定是否需要确认。停靠后到达的旧窗口回调无权释放会话。

---

## 5. 性能架构与内存预算

`neue` 针对 **10,000+ 篇笔记 / 2,000 万+ 词** 的大型 Vault 进行了系统性优化（详见 Round 4–7 基准与提交历史）：

| 瓶颈领域 | 优化手段 | 实现位置 |
| --- | --- | --- |
| **大 Vault 内存占用** | Rust `vaultcore` 单竞技场 Delta-Varint 倒排三元组/Unicode 索引 + 延迟按需 OS page-cache 校验；冷启动仅走 `ScanSlim` 不传输正文/摘要/上下文，物理内存下降约 **66.5%**（10,956 篇从 641MB 降至 ~215MB） | `modules/vaultcore/rust/`, `internal/app/vault/vaultcore_backend.go` |
| **冷启动速度** | 后台异步扫描 + 延迟初始化 Bleve 全文索引 + 分层目录树 O(1) 懒展开，万篇笔记冷启动 `< 1s` | `internal/app/vault/scan.go`, `internal/ui/window/file_tree_window.go` |
| **120Hz 编辑器滚动** | 视口单元二分裁剪 O(log N)、O(1) 单元/Wikilink 映射表、段颜色缓存、主题混合动画不触发文字重排（layoutKey 剔除 theme 指针）、关闭会话及时回收 `engine` | `internal/ui/page/`, `internal/ui/window/session.go` |
| **自动保存零卡顿** | 3 级优先级磁盘持久化队列（`P0` 当前/置顶 > `P1` 后台 > `P2` 元数据），2s 最大等待上限，生产构建关闭 `VerifyOnAutosave` | `internal/ui/window/disk_autosave.go`, `internal/app/storage/` |
| **快速切换零抖动** | `⌘P` 双通道搜索：0ms 同步 Fast Lane（Rust `FuzzyPaths` + SQLite 内存标题） + 120ms 防抖后台 Goroutine 异步正文通道（Generation 取消，严格追加不篡改当前选中） | `internal/ui/shell/desk_switch_rows.go`, `internal/ui/window/quick_content.go` |
| **大图谱流畅渲染** | Barnes-Hut 四叉树力导向布局，将图谱斥力计算从 O(N²) 降至 O(N log N) | `internal/ui/shell/graph_layout.go` |
