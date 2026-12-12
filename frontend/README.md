# MailGo Frontend

Vue 3 + TypeScript + Vite + Tailwind CSS 4 SPA，构建产物输出到
`../internal/web/dist`，由 Go 通过 `go:embed` 打包进二进制。

## 开发

项目根目录执行：

```bash
./dev.sh
```

脚本会启动 Vite（http://localhost:5173）和 Go 后端（http://127.0.0.1:8080），
Vite 将 `/api`、`/auth` 代理到后端。

单独启动前端：

```bash
npm install
npm run dev
```

## 构建

```bash
npm run build
```

或使用根目录 `./run.sh` 一键构建前端 + Go 二进制。

## 目录

- `src/views`：用户端与管理后台页面
- `src/components`：布局、邮件与通用组件
- `src/api`：JSON API 客户端与类型
- `src/stores`：Pinia 状态（会话、文件夹、站点配置、主题）
- `src/i18n/locales`：中文 / English / 日本語文案
