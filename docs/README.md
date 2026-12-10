# `neue` 项目工程文档中心

欢迎查阅 **neue**（基于 [Incipit](https://github.com/caelyreth/incipit) 架构演进的零 cgo 原生空间写作工作台）的完整设计手册、系统架构与维护开发文档。

> [!NOTE]
> 本文档体系反映 **`neue` v2（截至 Round 7 及自由滑动组合模式）** 的实际代码实现。早期 v2 启动阶段的立项蓝图归档在 [ARCHITECTURE_SPEC.md](ARCHITECTURE_SPEC.md) 中供历史追溯。

---

## 文档导航

| 文档 | 目标读者 | 核心内容 |
| --- | --- | --- |
| **[系统总体架构（ARCHITECTURE.md）](ARCHITECTURE.md)** | 架构师、全体开发者 | 分层依赖规则（§2.1 强制约束）、启动与生命周期、磁盘数据拓扑、核心数据流、性能与内存预算 |
| **[产品与交互设计手册（DESIGN_MANUAL.md）](DESIGN_MANUAL.md)** | 产品、UI/UX、前端/渲染开发者 | Incipit 美学基线与零界面膨胀原则、Field↔Desk 空间模型、滑动条/2D分屏/标签自由组合、左下角 `⌘P`/`⌘⇧N`、浮动文件树、安静型效率工具 |
| **[核心子系统详细设计（SUBSYSTEMS.md）](SUBSYSTEMS.md)** | 后端/引擎/原生模块维护者 | 确定性编辑器引擎与 30+ Policy、Vault 并发锁与崩溃恢复日志、3 级异步持久化、Rust/Swift `//mygo:native` 原生模块、CLI/IPC/终端/混合浏览器/IDE 桥接 |
| **[维护与二次开发指南（DEVELOPMENT_GUIDE.md）](DEVELOPMENT_GUIDE.md)** | 新贡献者、日常维护者 | 环境搭建、6 类高频扩展实战清单（新 Policy / 新设置 / 新快捷键 / 新 Desk 窗格 / 原生模块 / 四语言本地化）、测试与竞态检查、签名构建与发布、架构红线 |

---

## 仓库目录全景图

```text
.
├── cmd/neue/                  # 唯一可执行入口（CLI 子命令分发 / GUI 启动 / GOGC=50）
├── internal/
│   ├── editor/                # 无头确定性编辑器内核（严禁依赖 internal/app 与 internal/ui）
│   │   ├── doc/               # 不可变 doc.ID 寻址 AST、Mark、Selection
│   │   ├── vocab/             # 意图（Intent）、命令、Offer、Profile 契约
│   │   ├── profile/           # 文档节点与行内标记类型定义（含 Wikilink/Callout/Highlight 等）
│   │   ├── policy/            # 策略代数、编译与派发框架
│   │   ├── policies/          # 30+ 彼此隔离的编辑策略（latexsuite/obsidian/rollback/code/tables/...）
│   │   ├── present/           # 记忆化展示层（Presentation）
│   │   ├── engine/            # 可逆事务引擎与多视图管理
│   │   └── store/             # 编辑器持久化编解码
│   ├── text/                  # 共享纯文本基础设施（query 解析、统一 tags 语法、wordseg ICU 分词）
│   ├── core/                  # 领域纯 Go 算法包（callout / mdshortcuts / snippets / templates / vaultcontext）
│   ├── app/                   # 应用领域服务层（无 UI 依赖）
│   │   ├── vault/             # 本地 Vault 挂载、原子文件/目录操作、崩溃日志、监听、索引与反向链接
│   │   ├── workspace/         # 递归 2D PaneNode 布局树 + 1D 水平滑动列模型
│   │   ├── markdown/          # 块级无损 Round-Trip Markdown 解析与回写
│   │   ├── library/           # 原生 SQLite 笔记本分组、智能分组、废纸篓与排序
│   │   ├── storage/ & migrate/# SQLite 存储、增量 Autosave、版本迁移与自动备份
│   │   ├── settings/ & keymap/# 全局设置模型/持久化、跨平台快捷键注册与冲突解析
│   │   ├── search/ & export/  # Bleve 全文索引与多格式导出编排
│   │   ├── cli/ & ipc/        # 面向 AI/脚本的无头 CLI（--json）与本地 Unix Socket GUI IPC
│   │   ├── terminal/          # 纯 Go PTY + VT100/ANSI/Truecolor 终端仿真器
│   │   ├── litebrowser/       # 纯 Go 轻量阅读器、RSS/Atom、Cookie 桥接与防逃逸 Vault 剪藏
│   │   └── idebridge/         # 代码块 ↔ 外部 IDE（VS Code/Cursor/Zed/Windsurf）实时往返桥接
│   └── ui/                    # 原生 UI 渲染与窗口编排层（Evil MyGo）
│       ├── components/        # 通用基础控件、矢量图标、弹出菜单、浮动层与过渡原语
│       ├── theme/ & motion/   # 语义色板、Starfield/Daybreak 主题、动效曲线与排版度量
│       ├── page/              # 编辑器视图、120Hz 视口裁剪、浮动图文混排、代码高亮与行号
│       ├── shell/             # Field/Desk 舞台动画、滑动条/2D分屏拖拽、⌘P/⌘⇧N、星座图谱、设置页
│       ├── settings/          # 声明式设置界面组件（外观/语义色/工具箱/快捷键录制）
│       └── window/            # AppState 总控、原生菜单/快捷键路由、多窗口（浮动文件树/导出/图片检查器）
├── modules/                   # 零 cgo MyGo 原生模块（//mygo:native + purego，均含纯 Go 降级）
│   ├── vaultcore/             # Rust：并行扫描、Delta-Varint 倒排索引、目录/模糊搜索、NEON 向量检索
│   ├── weavonexport/          # Rust：Weavon v0.3.0 沙盒多格式文档导出（PDF/DOCX/EPUB/HTML/...）
│   └── webhost/               # macOS Swift：AppKit 直嵌 WKWebView 浮层、持久化登录与 Cookie 桥接
├── locales/                   # 四语言目录（en / zh-Hans / zh-Hant / ja）与生成访问器 catalog_gen.go
├── packaging/ & nix/          # macOS 安装脚本/图标与 Nix Linux 构建配置
└── tools/                     # 词典/字体/图标/多语言校验与发布辅助工具
```

---

## 按角色推荐阅读顺序

- **刚接手项目 / 全局理解**：[ARCHITECTURE.md](ARCHITECTURE.md) → [DESIGN_MANUAL.md](DESIGN_MANUAL.md)
- **修改编辑器语法或 Markdown 往返**：[ARCHITECTURE.md §1](ARCHITECTURE.md#1-分层架构与依赖红线) → [SUBSYSTEMS.md §1](SUBSYSTEMS.md#1-确定性编辑器引擎internaleditor) → [DEVELOPMENT_GUIDE.md §2.1](DEVELOPMENT_GUIDE.md#21-新增一个编辑器-policy)
- **修改文件树、Vault 或持久化**：[SUBSYSTEMS.md §2](SUBSYSTEMS.md#2-vault-文件系统与持久化internalappvault) → [DESIGN_MANUAL.md §4](DESIGN_MANUAL.md#4-浮动文件树floating-file-tree与文件系统交互)
- **修改 Desk 分屏、滑动模式或 `⌘P`**：[DESIGN_MANUAL.md §2–§3](DESIGN_MANUAL.md#2-field--desk-空间模型与三态自由布局) → [DEVELOPMENT_GUIDE.md §2.4](DEVELOPMENT_GUIDE.md#24-新增自定义-desk-窗格类型)
- **维护 Rust/Swift 原生模块与打包发布**：[SUBSYSTEMS.md §3](SUBSYSTEMS.md#3-零-cgo-原生模块架构modules) → [DEVELOPMENT_GUIDE.md §4](DEVELOPMENT_GUIDE.md#4-构建验证与发布流程)
