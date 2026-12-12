package web

// 前端构建产物（Vite 输出到 internal/web/dist）通过 go:embed 打进二进制，
// 部署时只需要单个可执行文件，不再依赖磁盘上的模板/静态目录。

import "embed"

//go:embed all:dist
var spaDist embed.FS
