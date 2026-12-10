# `neue` 维护与二次开发指南

本指南面向后续维护与功能扩展，涵盖环境搭建、常见扩展的标准改动清单、测试与质量门禁、macOS/Linux 构建打包流程，以及不可破坏的架构红线。

---

## 1. 开发环境搭建

### 1.1 前置依赖
- **Go**：版本与 [`go.mod`](../go.mod) 一致（当前 `go 1.27.3`），全程使用 `CGO_ENABLED=0`。
- **可选 Rust 工具链**（`rustc` / `cargo`）：用于编译/测试 `modules/vaultcore` 与 `modules/weavonexport`；未安装时 `vaultcore` 自动降级纯 Go。
- **可选 macOS Xcode Command Line Tools**（`swiftc`）：用于编译 `modules/webhost` Swift 原生模块。

### 1.2 首次拉取与运行
```bash
go tool fetch                    # 拉取字库/词典等构建资产
CGO_ENABLED=0 go test ./...      # 运行全量 Go 测试
CGO_ENABLED=0 go run ./cmd/neue  # 开发模式启动（开启 manifest.Checked 与 autosave 校验）
```

---

## 2. 常见二次开发扩展清单（标准配方）

### 2.1 新增一个编辑器 Policy
1. 在 `internal/editor/policies/<name>/` 新建包，实现 `policy.Policy` 接口。
2. **严守 §2.1 依赖规则**（见 [imports_test.go](../internal/editor/imports_test.go)）：
   - 禁止导入 `internal/app/*`、`internal/ui/*` 或其他 `policies/*`；
   - 若需感知 `profile` 节点类型，必须在 `imports_test.go` 的 `profiled` 白名单中显式登记。
3. 在编辑器组合入口注册新 Policy，并为其命令声明 `vocab.Intent` 与 `policy.Key(...)`。
4. 在同目录补充纯无头单元测试，并运行 `go test -race ./internal/editor/...` 验证 `TestImportsFollowTheModuleTable` 通过。

### 2.2 新增一个全局设置 / 写作模式开关（如 `StripMode`）
以刚落地的 **滑动窗口模式（`PresentationStrip`）** 为标准范本：
1. **四语言本地化**：在 `locales/{en,zh-Hans,zh-Hant,ja}.json` 添加标题、描述与命令键，运行 `go tool mygo generate` 更新 `locales/catalog_gen.go`。
2. **设置模型与持久化**：
   - 若属于全局写作模式：更新 `internal/app/settings/{model.go,presentation.go,persist.go,state.go}`（`appearanceToggles` 自动将其渲染到「设置 → 外观」）；
   - 若属于工具箱或独立布尔项：参考 `CodeLineNumbers` / `Toolkit` 在 `persist.go` 添加 `omitempty` 字段确保**向后兼容旧版 `settings.json`**。
3. **命令与菜单**：在 `internal/app/keymap/command.go` 声明 `CommandID`（检查是否与现有快捷键冲突），在 `internal/ui/window/{routing.go,menu.go}` 绑定处理函数、勾选状态（`state.Checked`）与原生菜单项。
4. **单元测试**：在 `internal/app/settings/{state_test.go,persist_test.go}` 验证默认值、变更、旧 JSON 兼容性与编码往返。

### 2.3 新增一个命令与快捷键
1. 在 `internal/app/keymap/command.go` 注册 `CommandID`、归属 `Scope`（`ScopeEditing` / `ScopePages` / `ScopeLibrary` / `ScopeWindow` / `ScopeApp`）与默认 `Chord`。
   - **冲突校验**：`keymap` 测试自动检查跨命令冲突；注意 `sharesChord` 仅允许 `ScopeEditing ↔ ScopeLibrary` 及 `NewPageInFolder ↔ NewGroup` 共享按键，禁止随意放宽。
2. 在 `internal/ui/window/routing.go` 注册 `hostHandlers[id]` 与 `commandState(id, label)`。
3. **浮动文件树路由守卫**：若该命令也应在浮动文件树聚焦时可用，必须在 `internal/ui/window/file_tree_ops.go` 的 `fileTreeCommandState` 与 `handleFileTreeMenuCommand` 中显式放行；否则默认在文件树聚焦时自动禁用。
4. 在 `internal/ui/window/menu.go` 加入对应菜单栏分组。

### 2.4 新增自定义 Desk 窗格类型（如终端 / 浏览器）
1. 在 `shell.Page` 使用自定义 `Kind`（如 `"terminal"`、`"browser"`）与 `Icon`。
2. 在 `AppState` 的 `openCustomDeskPageAxis`（[terminal_pane.go](../internal/ui/window/terminal_pane.go)）创建并挂载窗格（自动遵循 `StripMode` 滑动列规则与 2D 分屏持久化）。
3. 在 `Shell.CustomPaneView` 回调中分发渲染该 `Kind` 的原生 UI，并在 `AppState.Close` 中注册清理钩子防止泄漏子进程或原生句柄。

### 2.5 修改或新增 `//mygo:native` 原生模块（Rust / Swift）
1. 在 `modules/<mod>/<mod>.go` 定义带 `//mygo:native`（若需主线程 UI 如 AppKit，附加 `//mygo:mainthread`）的 Go 接口，并在 `fallback.go` 提供纯 Go 降级实现。
2. 在 `modules/<mod>/rust/`（或 `swift/`）实现对应导出符号。
3. 重新生成绑定并自检：
   ```bash
   go tool mygo generate
   go tool mygo native check
   ```
4. 同时运行 Go 测试与原生单元测试（例如 `cargo test --manifest-path modules/vaultcore/rust/Cargo.toml`）。

### 2.6 新增或修改多语言文案
1. **同步更新全部 4 个目录**：`locales/en.json`（源语言，带 `@key` description）、`locales/zh-Hans.json`、`locales/zh-Hant.json`、`locales/ja.json`。
2. 运行 `go tool mygo generate` 重新生成 `locales/catalog_gen.go`。
3. 运行 `go test ./locales/...` 验证四语言参数占位符一致且通过 `TestNoWordsInTheCode`。

---

## 3. 测试、竞态与基准验证体系

```bash
# 1. 核心包竞态测试（推荐每次改动必跑）
go test -race ./internal/app/vault/... ./internal/app/workspace/... ./internal/app/settings/... ./internal/app/keymap/... ./locales/...

# 2. UI 关键回归竞态测试
go test -race -run "TestSwitcher|TestCompose|TestDrag|TestStripMode|TestRound5|TestEscape" ./internal/ui/shell/...
go test -race -run "TestSlidingStripMode|TestDetachTabToStrip|TestRound7|TestCommands|TestMenu" ./internal/ui/window/...

# 3. 编辑器依赖与全量 Go 测试
go test ./internal/editor/...
CGO_ENABLED=0 go test ./...

# 4. Rust 原生模块测试与性能基准
cargo test --manifest-path modules/vaultcore/rust/Cargo.toml
cargo test --manifest-path modules/weavonexport/rust/Cargo.toml
go test -bench=BenchmarkVaultCore -benchmem ./modules/vaultcore/...
```

> [!TIP]
> `internal/ui/shell` 全量 `-race` 套件包含大量帧级动画沉降测试，完整运行耗时较长（需 `-timeout=40m`）；日常开发建议先跑定向 `-run` 竞态子集 + 非 race 全量 `go test ./...`，发版前再执行完整回归。

---

## 4. 构建、验证与发布流程

### 4.1 构建签名版 macOS `neue.app`
```bash
go tool mygo build -platform darwin/arm64 -skip-dmg -o dist
```

### 4.2 发布前二进制与签名门禁
```bash
# 1. 验证架构与动态库依赖（不得包含本机临时 rpath）
file dist/darwin-arm64/neue.app/Contents/MacOS/neue
otool -L dist/darwin-arm64/neue.app/Contents/MacOS/neue

# 2. 验证 Mach-O 8 字节对齐（load command cmdsize & section offset % 8 == 0）
otool -l dist/darwin-arm64/neue.app/Contents/MacOS/neue | grep -E "cmdsize|offset"

# 3. 严格深度签名校验
codesign --verify --deep --strict --verbose=2 dist/darwin-arm64/neue.app
```

### 4.3 安装到本机 `~/Applications/neue.app`
```bash
./packaging/install-macos.sh
# 或手动使用 ditto（保留符号链接与扩展属性）并复验签名：
rm -rf ~/Applications/neue.app && ditto dist/darwin-arm64/neue.app ~/Applications/neue.app
codesign --verify --deep --strict --verbose=2 ~/Applications/neue.app
```

### 4.4 Linux / Nix 构建
Linux 打包与开发 Shell 定义在 [`flake.nix`](../flake.nix) 与 [`nix/package.nix`](../nix/package.nix)，`internal/app/vault` 等平台相关文件已拆分 `_unix`/`_darwin`/`_linux`/`_windows`/`_other` 构建标签，改动系统调用时务必交叉编译验证：
```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./internal/app/vault/...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./internal/app/vault/...
```

---

## 5. 架构红线（"Do Not Break" 清单）

维护或重构任何模块前，请确认不违背以下 8 条核心不变量：

1. **零 cgo 与纯 Go 降级**：绝不引入 `import "C"`；任何 Rust/Swift 原生能力不可用时必须无崩溃降级。
2. **编辑器绝对无头**：`internal/editor/**` 绝不依赖 `internal/app/*` 或 `internal/ui/*`，`TestImportsFollowTheModuleTable` 必须恒绿。
3. **静止态视觉纯净**：单文档无悬浮时保持零标签栏、零分割线、零硬编码英文文案（`TestNoWordsInTheCode`）。
4. **不污染用户 Vault**：所有 `PageKey`、草稿、回收站、布局与索引元数据一律存放在 `<AppDataDir>`，绝不在用户 Vault 内生成私有隐藏数据库。
5. **锁顺序与无数据丢失**：Vault 严格遵守 `treeMu → pathLock → mu`；涉及删除/移动/重命名前必须刷盘脏笔记并尊重外部冲突与恢复草稿（`draftPending` / 差异 Draft）。
6. **窗口快捷键隔离**：浮动文件树拥有焦点时，未在白名单中的主窗口命令一律禁用，防止穿透误操作后台文档；`Escape` 消费必须先判断目标组件是否可见/聚焦（避免提前调用 `c.Shortcut(0, ui.KeyEscape)` 吞键）。
7. **分屏与单点焦点克制**：鼠标悬停非激活分屏绝不抢键盘焦点；文件树单击/空格预览绝不抢夺文件树键盘焦点，且不遮挡浮窗。
8. **四语言一致**：任何用户可见文案必须在 `en`/`zh-Hans`/`zh-Hant`/`ja` 四份目录同步补齐并通过 `go test ./locales/...`。
