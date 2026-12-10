# `neue` 产品与交互设计手册

本手册固化 `neue` 的视觉美学基准、空间交互语法与各核心界面的 UX 约束，供后续功能扩展时保持一致的“安静、克制、顺手”手感。

---

## 1. 设计总纲：Incipit 视觉基线与“零界面膨胀”

1. **克制的静止态（Rest-State Invariant）**：
   - 在单文档无悬浮的静止阅读/写作状态下，界面保持纯粹的纸面感：**零标签栏、零分割线、零常驻侧边栏**。
   - 所有新增能力必须寄生在五个既有空间载体中：**Field 分组**、**Desk 窗格**、**顶部搜索胶囊（Pill Scope）**、**边缘通道（52pt Edge Lane）** 或 **文末区域（End of Sheet）**；高频导航器（浮动文件树）则独立为可随手开关（`⌘⇧B`）的原生工具浮窗。
2. **视觉与动效语法**：
   - **双色板**：`Starfield`（暖暗色）与 `Daybreak`（暖纸亮色），支持按 Vault 根目录 `.incipit-theme.json` 覆盖语义色。
   - **语义正文色**：行内代码默认采用清冷鼠尾草绿（独立文字色 + 柔色胶囊 + 1px 细边框），高亮 `==text==` 默认采用暖金琥珀色，两者视觉对比度高且均通过带 Alpha 合成的 **WCAG 4.5:1** 校验。
   - **排版尺度**：正文默认 `17pt` 衬线阅读宽度，支持可视化首行缩进（`2em`，仅作用于普通正文段落，自动避开标题、列表、引用、代码块、数学块、表格、纯图片段和源码模式）。
   - **动效节奏**：遵循 `90ms`（微反馈）/ `200ms`（面板交叉淡入）/ `280ms`（面板展开 `MotionPanel`）/ `420ms`（Field↔Desk 舞台切换）四档时间曲线，并全局响应「减弱动效（`⌘⌥M`）」。
3. **四语言一等公民**：
   - 所有用户可见文本必须同时落入 `en`、`zh-Hans`、`zh-Hant`、`ja`，并通过 `TestNoWordsInTheCode` 守卫（UI 源码禁止硬编码英文展示文本）。

---

## 2. Field ↔ Desk 空间模型与三态自由布局

### 2.1 Field（文库）与 Desk（写作台）
- **Field（`⌘0` / Desk 双击 `Esc`）**：全局知识空间，顶部 40pt 居中搜索胶囊支持 `$in:<Vault>/<Subfolder>`、`#tag` 等组合筛选条件；已挂载 Vault 与子目录作为分组呈现，松散文件归入 `Loose`。
- **Desk**：沉浸写作台，支持普通 Markdown 文档、源码视图（`⌘E`）、嵌入式纯 Go 终端（`⌃\`` / `⌘⇧\``）与混合浏览器（`⌘⌥B`）作为平等的窗格类型共存。

### 2.2 三态自由组合布局（滑动长条 ↔ 2D 分屏 ↔ 堆叠标签）
`neue` 通过递归树 `PaneNode`（[pane.go](../internal/app/workspace/pane.go)）与 `DeskComposed()`（[desk_tree.go](../internal/ui/shell/desk_tree.go)）统一支持三种写作布局，并允许**随时自由互转**：

```mermaid
stateDiagram-v2
    [*] --> RestSingle: 单文档静止态 (零标签栏/零分割线)
    RestSingle --> SlidingStrip: 开启滑动模式(⌘⌥S) / 拖至外缘12pt / ⌘⌥D
    RestSingle --> Split2D: ⌘\ 或 ⌘⇧\ / 拖至内侧25%分屏区
    RestSingle --> TabStack: ⌘N(非滑动模式) / ⌘↵ / 拖至中央50%

    TabStack --> SlidingStrip: 拖标签至最左/右12pt落点线 / ⌘⌥D / ⌘⌥S
    TabStack --> Split2D: 拖标签至内侧25%或上下25%
    Split2D --> SlidingStrip: ⌘⌥D (一键转滑动) / ⌘⌥S (全局开启)
    SlidingStrip --> Split2D: ⌘\ / ⌘⇧\ / 拖至内侧25%或上下25%
    SlidingStrip --> TabStack: 拖标题胶囊至另一窗格中央50%
```

#### 拖拽落区精确规范（[desk_drag.go](../internal/ui/shell/desk_drag.go)）
拖动标签页、窗格标题胶囊（或按住 `⌥` 拖窗格任意位置）、或从浮动文件树跨窗拖入笔记时：

| 指针落区 | 视觉预览 | 松手结果 |
| --- | --- | --- |
| **窗格最左 / 最右外缘 `0..12pt`** | `2pt` 强调色垂直落点线（上下内缩 24pt） | **并排滑动页**（`ZoneBefore` / `ZoneAfter`）：拆出/插入为水平滑动列；若无其他 2D 分屏/多标签则自动启用 `preferStrip`，2 篇即可左右滑动 |
| **内侧左 / 右 `12pt..25%`** | 左/右半屏高亮框（圆角 10pt） | **左右固定分屏**（`ZoneSplitLeft` / `ZoneSplitRight`，带 1pt 可拖拽分割线，双击均分 `50/50`） |
| **上 / 下 `25%`** | 上/下半屏高亮框 | **上下固定分屏**（`ZoneSplitTop` / `ZoneSplitBottom`） |
| **中央 `50%` / 标题胶囊 / 标签栏** | 整窗格高亮框 | **堆叠为标签页**（`ZoneStackTab`） |
| **同一标签栏内左右拖动** | 垂直插入线 | **标签页内重排**（`ReorderDeskTab`） |

#### 全局偏好开关 vs 单次动作
- **全局滑动窗口模式（`⌘⌥S` / 设置→外观 / 视图菜单 / `⌘K`）**：持久化到 `settings.json`。开启后立即将当前已打开页面无损展平为左右滑动列，此后所有新开笔记（`⌘N`/`⌘⇧N`/文件树新建/`⌘P` `⌘↵`/`⌘⌥↵`/文件树 `⌘Click`/`⌘⌥Click`/Wikilink）及新开水平终端/浏览器均以滑动列追加。
- **单次拆出/转换（`⌘⌥D` / 标签右键「拆出为并排滑动页」）**：不改动全局设置，仅对当前堆叠标签或当前分屏生效。

---

## 3. 左下角 `⌘P` 快速切换与 `⌘⇧N` 快速新建

### 3.1 位置与原生角生长动效（[desk_scrub.go](../internal/ui/shell/desk_scrub.go)）
- 锚定于 Desk **左下角**（`Left(gutter).Bottom(gutter)`），复用原版 `desk-scrubber` 容器。
- 打开时以 `components.MotionPanel` 曲线将 `grown` 从 `0 → 1` 平滑插值：容器宽高从底部概览条尺寸线性生长至 `460*k` 宽度，圆角从 `6*k` 过渡到 `DockRadius`，背景遮罩按 `guardDim * grown` 渐暗；内容区按 `Smoothstep((grown - 0.35) / 0.65)` 渐显，关闭时反向收回概览条。
- 底部保留干净的 `scrubTrack` 列概览条（多列时高亮当前选中项对应列），**不渲染冗余的底部文字快捷键提示栏**。
- 空 Desk（0 篇文档）与 Field 视图下同样在左下角以一致动效呼出。

### 3.2 统一目标解析与防误建机制（[desk_switch.go](../internal/ui/shell/desk_switch.go)、[quick_library.go](../internal/ui/window/quick_library.go)）
- **单一 `creationTarget()` 解析顺序**：显式目录芯片 → 当前激活窗格所属 Vault 目录或 SQLite 分组 → 本次会话最近一次新建目标（`lastCreateTarget`）→ 主挂载 Vault 根目录 → SQLite Inbox。
- **双通道检索**：
  - **Fast Lane（0ms 同步）**：合并 Vault `FuzzyPaths` + SQLite 内存标题 + 文件夹（精确标题 `1000` > 前缀 `800` > 首字母 `600` > 模糊标题 `400` > 模糊路径 `200`，叠加热度与当前目录加权）。
  - **Content Lane（120ms 防抖异步）**：后台 Goroutine 检索正文并携带 `generation` 编号，结果仅**追加在分隔线下方**，绝不抢占精确标题或移动当前选中的行 ID。
- **路径语法防呆**：输入 `folder/title` 时，先按磁盘真实大小写与 NFC/NFD 精确解析；若存在同名笔记优先给出「打开」而非静默新建副本；若目录前缀仅模糊匹配，同时列出 `Create in <近似目录> (≈)` 与 `Create in <原始路径> (新建文件夹)`，绝不静默误建目录。
- **手感保护**：IME 组合输入期间屏蔽 `Enter`/`Tab`/`Esc`；提交锁（`committed` latch）防止连击双提交；仅真实指针移动才更新悬浮选中（防止列表变化导致静止鼠标误选）。

---

## 4. 浮动文件树（Floating File Tree）与文件系统交互

独立原生浮动工具窗（`⌘⇧B`），专为高密度本地 Vault 管理设计（[file_tree_window.go](../internal/ui/window/file_tree_window.go)、[file_tree_tags.go](../internal/ui/window/file_tree_tags.go)、[file_tree_ops.go](../internal/ui/window/file_tree_ops.go)、[file_tree_dnd.go](../internal/ui/window/file_tree_dnd.go)）：

1. **打开与焦点解耦（`revealMainWindow(makeKey bool)`）**：
   - 单击笔记 / `Space`：在主窗口预览打开，**不抢占文件树键盘焦点**（避免键盘上下浏览时被迫反复切窗），且不调用会遮挡浮窗的置顶操作。
   - 双击笔记 / `Enter`：打开并**将键盘焦点交给主窗口编辑器**。
   - `⌘Click` / `⌘Enter`（新标签或滑动列）、`⌘⌥Click` / `⌘⌥Enter`（分屏或滑动列）：均保持焦点在文件树。
2. **原地内联编辑与实时校验**：
   - 新建笔记（`⌘N`）/ 新建文件夹（`⌘⇧N`）在目标文件夹首行插入带键值的内联输入框；重命名（`⌘R`/`F2`）默认预选不含 `.md` 的主文件名。
   - 输入下方实时显示本地化校验错误（重名、非法字符、隐藏点前缀、超 255 字节），并允许 macOS APFS 仅改大小写的重命名（`os.SameFile`）。
3. **树内拖拽 + 500ms Spring-Loading + 跨窗移交 Desk**：
   - 树内拖拽笔记/文件夹时高亮合法目标目录，悬停在折叠目录上 **500ms 自动展开**（未落入该子树则自动收起），靠近列表上下 24px 边缘自动平滑滚动。
   - 拖出文件树窗口边界时无缝移交给 Desk 的 4 区落点预览，跨窗完成分屏、堆叠或滑动列打开。
4. **安全回收、批量确认与绑定式撤销 Toast**：
   - 删除前自动等待并刷盘脏笔记；存在未解决的外部冲突或与磁盘内容不同的 Recovery Draft 时拒绝删除并提示告警，防止数据丢失。
   - 删除包含 `≥ 50` 篇笔记的文件夹时，在行内展开二次确认条。
   - 底部 Toast 条绑定精确的 `undoID` 与文件 inode 身份（6s 撤销 / 8s 错误，**鼠标悬停暂停倒计时**），支持 `⌘Z` 撤销回收、移动与重命名。
5. **`[Files | Tags]` 双视图**：
   - `Tags` 标签页提供层级 `#a/b/c` 聚合树、AND/NOT 多维分面筛选、无标签笔记入口与实时过滤。

---

## 5. 安静型高级工具与视觉边界

- **非碰撞顶部浮动横幅**：草稿恢复、外部冲突、保存失败提示统一浮动在窗格标题与多标签栏下方，按优先级堆叠并自动调整正文顶部留白，绝不遮挡正文首行。
- **文末连接区**：`REFERENCED BY · N` 反向链接与折叠的 `Unlinked Mentions`（悬浮一键 `Link` 转为 `[[Wikilink]]`）自然收尾于文档末尾。
- **独立 Toolkit 设置页（「多样化 / Toolkit」）**：集中管理 CLI 软链与 Agent Guide 复制、终端 Shell/字体/关闭确认、浏览器阅读偏好/登录态/书签栏、以及全局代码块行号开关。
- **不主动抢焦点的分屏悬停**：鼠标划过非激活分屏仅提供轻微亮度提升（`columnDim = 0.55 → columnHover = 0.72`），绝不抢夺键盘焦点；仅点击或键盘方向切换（`⌃⌘←→↑↓`）才转移焦点。
