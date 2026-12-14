#!/usr/bin/env bash
#
# mail_go 服务安装/管理脚本（Debian/Ubuntu + systemd）
#
# 用法:
#   ./install.sh install          — 拉取当前仓库最新代码 + 构建，自动 sudo 部署/更新
#   sudo ./install.sh uninstall   — 卸载服务
#   sudo ./install.sh start       — 启动服务
#   sudo ./install.sh stop        — 停止服务
#   sudo ./install.sh restart     — 重启服务
#   sudo ./install.sh status      — 查看服务状态
#   sudo ./install.sh setup-caddy-cert [caddy数据目录]
#                                 — 配置 Caddy 证书同步（后台一键导入证书的前置）
#
# install 可选环境变量:
#   REMOTE=origin   拉取代码的 git remote（默认自动探测 origin / gitea / 唯一 remote）
#   BRANCH=main     部署分支
#   SKIP_PULL=1     跳过 git fetch/reset，直接使用当前工作区代码构建
#
# 说明:
#   - install 请用普通用户执行，不要 sudo/root 直接运行（root 会被拒绝）
#   - 拉取代码、构建前端、编译后端均以当前普通用户完成；
#     构建完成后脚本自动 sudo 提权，仅部署阶段以 root 运行
#   - 脚本直接在当前所在 git 仓库内操作，不再写死仓库地址，也不会 clone 到 /tmp
#   - 会执行 git reset --hard，服务器上未提交的改动和本地未推送提交会被丢弃
#   - 首次部署前请先手动 git clone 本仓库，再在仓库目录运行本脚本
#
set -euo pipefail

# ======================== 配置区 ========================
SERVICE_NAME="mail_go"
SERVICE_USER="mail_go"
SERVICE_DESC="MailGo - Go 邮件系统（SMTP/IMAP/POP3 + Web）"

# 目录
INSTALL_DIR="/opt/mail_go"            # 程序安装目录
DATA_DIR="/srv/mail_go"               # 数据目录（数据库+附件）
CONFIG_DIR="/etc/mail_go"             # 配置文件目录
LOG_DIR="/var/log/mail_go"            # 日志目录
PID_DIR="/run/mail_go"                # PID/Socket 目录

# systemd 服务文件路径
SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"

# 脚本位置与构建产物（脚本直接在所在仓库内拉取、构建）
ROOT_PHASE_ARG="--root-phase"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SELF="$SCRIPT_DIR/$(basename "${BASH_SOURCE[0]}")"
BUILD_OUT="$SCRIPT_DIR/bin/mail_go"

# ======================== 阶段判断 ========================
# 两阶段执行：普通用户完成拉取+构建，然后 sudo 重新进入脚本仅做部署。
if [[ "${1:-}" == "$ROOT_PHASE_ARG" ]]; then
    if [[ $EUID -ne 0 ]]; then
        echo "$ROOT_PHASE_ARG 只能由脚本内部通过 sudo 调用" >&2
        exit 1
    fi
    ROOT_PHASE=1
    shift
else
    ROOT_PHASE=0
fi

# ======================== 颜色输出 ========================
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

info()  { echo -e "${BLUE}[INFO]${NC} $*"; }
ok()    { echo -e "${GREEN}[OK]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*" >&2; exit 1; }

# ======================== 前置检查 ========================
check_root() {
    if [[ $EUID -ne 0 ]]; then
        error "此命令需要 root 权限运行，请使用 sudo"
    fi
}

# ======================== 构建阶段（普通用户） ========================
setup_build_env() {
    # 补充常见安装路径，兼容非登录 shell（/usr/local/go、go install、用户级 bin）
    export PATH="/usr/local/go/bin:${HOME}/go/bin:${HOME}/.local/bin:${PATH}"
}

hash_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print $1}'
    else
        error "缺少命令: sha256sum（或 shasum）"
    fi
}

check_build_deps() {
    local cmd missing=0
    for cmd in git go gcc node npm; do
        if ! command -v "$cmd" >/dev/null 2>&1; then
            warn "缺少命令: $cmd"
            missing=1
        fi
    done
    if [[ "$missing" -ne 0 ]]; then
        echo "  安装依赖示例（Debian/Ubuntu）:"
        echo "    sudo apt install -y git gcc build-essential"
        echo "    go:   https://go.dev/dl/（go.mod 要求 Go 1.25+）"
        echo "    node: https://nodejs.org/（package.json 要求 Node ^22.18.0 或 >=24.12.0）"
        exit 1
    fi

    local node_major node_minor
    node_major="$(node -p 'process.versions.node.split(".")[0]')"
    node_minor="$(node -p 'process.versions.node.split(".")[1]')"
    if (( node_major < 22 )) || \
        { (( node_major == 22 )) && (( node_minor < 18 )); } || \
        (( node_major == 23 )) || \
        { (( node_major == 24 )) && (( node_minor < 12 )); }; then
        warn "Node 版本 $(node -v) 不满足 ^22.18.0 || >=24.12.0，构建可能失败"
    else
        info "构建环境: $(go env GOVERSION)，Node $(node -v)"
    fi
}

# 远程名因克隆方式而异（开发机常见 gitea，服务器常见 origin），未显式指定时自动探测。
detect_remote() {
    local candidate remotes count
    for candidate in origin gitea; do
        if git remote get-url "$candidate" >/dev/null 2>&1; then
            echo "$candidate"
            return 0
        fi
    done

    remotes="$(git remote)"
    count=$(printf '%s\n' "$remotes" | sed '/^$/d' | wc -l | tr -d ' ')
    if [[ "$count" -eq 1 ]]; then
        printf '%s' "$remotes"
        return 0
    fi
    return 1
}

pull_latest() {
    REMOTE="${REMOTE:-}"
    BRANCH="${BRANCH:-main}"
    SKIP_PULL="${SKIP_PULL:-}"

    if [[ -n "$SKIP_PULL" ]]; then
        info "跳过 git 拉取（SKIP_PULL=${SKIP_PULL}），使用当前工作区代码构建"
        return 0
    fi

    if [[ -z "$REMOTE" ]]; then
        REMOTE="$(detect_remote || true)"
    fi
    if [[ -z "$REMOTE" ]]; then
        error "无法自动确定 git remote，请用 REMOTE=<name> 指定；当前可用: $(git remote | tr '\n' ' ')"
    fi
    if ! git remote get-url "$REMOTE" >/dev/null 2>&1; then
        error "git remote 不存在: ${REMOTE}（可用 REMOTE=<name> 指定，当前可用: $(git remote | tr '\n' ' ')）"
    fi

    info "拉取最新代码（${REMOTE}/${BRANCH}，强制覆盖本地修改）..."
    warn "注意: git reset --hard 会丢弃本仓库未提交的改动和本地未推送提交"

    # 注意: git reset 会把本脚本自身一起覆盖。bash 按文件偏移增量读取脚本，
    # 被改写后会继续执行旧内容。这里比对 reset 前后脚本自身的哈希，若被更新
    # 则用新版本重新执行一次（带环境变量守卫，防止死循环）。
    local self_hash_before self_hash_after
    self_hash_before="$(hash_file "$SELF")"
    git fetch "$REMOTE"
    if ! git rev-parse --verify --quiet "${REMOTE}/${BRANCH}" >/dev/null; then
        error "remote 分支不存在: ${REMOTE}/${BRANCH}，请用 BRANCH=<name> 指定"
    fi
    git reset --hard "${REMOTE}/${BRANCH}"
    self_hash_after="$(hash_file "$SELF")"

    if [[ "$self_hash_before" != "$self_hash_after" ]]; then
        if [[ -z "${MAILGO_INSTALL_REEXEC:-}" ]]; then
            info "安装脚本自身被本次 reset 更新，改用新版本重新执行 ..."
            MAILGO_INSTALL_REEXEC=1 exec bash "$SELF" install
        fi
        warn "脚本已在本次执行中被更新过一次，继续按当前版本执行"
    fi
}

build_frontend() {
    info "构建前端（Vue 3 SPA，输出到 internal/web/dist）..."
    cd "${SCRIPT_DIR}/frontend"
    if [[ -f package-lock.json ]]; then
        npm ci --no-audit --no-fund
    else
        npm install --no-audit --no-fund
    fi
    npm run build
    cd "${SCRIPT_DIR}"

    if [[ ! -f "${SCRIPT_DIR}/internal/web/dist/index.html" ]]; then
        error "前端构建未生成 internal/web/dist/index.html"
    fi
}

build_backend() {
    info "编译 Go 项目（CGO 已启用，SQLite 依赖）..."
    cd "${SCRIPT_DIR}"
    mkdir -p "${SCRIPT_DIR}/bin"
    CGO_ENABLED=1 go build -ldflags="-s -w" -o "$BUILD_OUT" .
}

do_build_install() {
    if [[ $EUID -eq 0 ]]; then
        error "请不要使用 root/sudo 执行 install；请用普通用户运行: ./install.sh install（构建完成后脚本会自动 sudo 部署）"
    fi
    [[ "$(uname -s)" == "Linux" ]] || error "本脚本仅支持 Linux（systemd）"

    info "========== 构建 ${SERVICE_NAME} =========="
    setup_build_env
    check_build_deps

    command -v sudo >/dev/null 2>&1 || error "缺少命令: sudo（部署阶段需要 sudo 提权）"

    if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
        error "当前目录不是 git 仓库: ${SCRIPT_DIR}；请先在服务器上手动 git clone 本仓库，再在仓库目录运行 ./install.sh install"
    fi
    if [[ ! -w "${SCRIPT_DIR}" ]]; then
        error "当前用户对仓库目录没有写权限: ${SCRIPT_DIR}；请确认仓库属主与运行用户一致"
    fi

    pull_latest

    build_frontend
    build_backend

    if [[ ! -x "$BUILD_OUT" ]]; then
        error "构建失败: 未生成 ${BUILD_OUT}"
    fi
    ok "构建完成: ${BUILD_OUT}"

    info "开始提权部署 ..."
    # 注意: --root-phase 之后必须带子命令 install，否则入口会在 shift 后
    # 落入无参数分支并报错退出（只传 --root-phase 无法进入部署阶段）。
    exec sudo bash "$SELF" "$ROOT_PHASE_ARG" install
}

# ======================== 用户管理 ========================
ensure_user() {
    if ! getent group "${SERVICE_USER}" >/dev/null 2>&1; then
        info "创建系统用户组 ${SERVICE_USER} ..."
        groupadd -r "${SERVICE_USER}"
    fi

    if id "${SERVICE_USER}" &>/dev/null; then
        ok "用户 ${SERVICE_USER} 已存在"
    else
        info "创建系统用户 ${SERVICE_USER} ..."
        useradd -r -g "${SERVICE_USER}" -s /usr/sbin/nologin -d "${INSTALL_DIR}" -c "${SERVICE_DESC}" "${SERVICE_USER}"
        ok "用户 ${SERVICE_USER} 创建成功"
    fi
}

# ======================== 目录管理 ========================
ensure_dirs() {
    info "检查并创建关键目录 ..."

    # 安装目录（前端产物已内嵌进二进制）
    mkdir -p "${INSTALL_DIR}"
    # 配置目录
    mkdir -p "${CONFIG_DIR}"
    # 数据目录及子目录
    mkdir -p "${DATA_DIR}/attachments"
    # 日志目录
    mkdir -p "${LOG_DIR}"
    # PID/Socket 目录
    mkdir -p "${PID_DIR}"

    # 设置所有权（每次安装都强制修正，避免旧版遗留权限问题）
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${INSTALL_DIR}"
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${DATA_DIR}"
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${LOG_DIR}"
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${PID_DIR}"
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${CONFIG_DIR}"

    # 确保目录可写
    chmod 755 "${CONFIG_DIR}" "${DATA_DIR}" "${LOG_DIR}" "${PID_DIR}" "${INSTALL_DIR}"

    ok "目录结构就绪"
}

# ======================== 部署文件（root） ========================
deploy_files() {
    info "部署文件到 ${INSTALL_DIR} ..."

    # 停止服务（如果正在运行），避免替换正在使用的二进制
    if systemctl is-active --quiet "${SERVICE_NAME}" 2>/dev/null; then
        info "停止运行中的服务 ..."
        systemctl stop "${SERVICE_NAME}"
    fi

    # 备份旧二进制，启动失败时便于回滚
    if [[ -x "${INSTALL_DIR}/mail_go" ]]; then
        cp -p "${INSTALL_DIR}/mail_go" "${INSTALL_DIR}/mail_go.prev"
    fi

    # 复制二进制
    install -m 0755 "${BUILD_OUT}" "${INSTALL_DIR}/mail_go"

    # 前端构建产物已由 go:embed 打包进二进制，无需复制模板/静态目录。

    # 配置文件由程序首次启动时自动生成 + 缺失项自动补全，脚本不干预
    if [[ -f "${CONFIG_DIR}/mail_go.toml" ]]; then
        info "保留现有配置文件: ${CONFIG_DIR}/mail_go.toml"
    else
        info "配置文件不存在，程序首次启动将自动生成"
    fi

    # 设置安装目录所有权
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${INSTALL_DIR}"

    ok "文件部署完成"
}

# ======================== systemd 服务 ========================
install_service() {
    info "创建 systemd 服务文件 ..."

    cat > "${SERVICE_FILE}" <<EOF
[Unit]
Description=${SERVICE_DESC}
After=network.target
Wants=network.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
WorkingDirectory=${INSTALL_DIR}
ExecStart=${INSTALL_DIR}/mail_go
ExecReload=/bin/kill -HUP \$MAINPID
Restart=on-failure
RestartSec=5
LimitNOFILE=65536

# 日志输出到 journald
StandardOutput=journal
StandardError=journal
SyslogIdentifier=${SERVICE_NAME}

# 安全加固：专用低权用户运行，无需额外文件系统沙箱
# ProtectSystem=strict/full 会阻止写入 /etc 和 /opt 等目录，
# 导致配置文件和 unix socket 无法创建，得不偿失
ProtectHome=true
NoNewPrivileges=true

# 环境变量
Environment=GIN_MODE=release

# MailGo 需要绑定 25/465/143/993/110/995 等特权端口
# 取消限制，允许非 root 绑定低端口号（需内核支持）
# 或使用: sysctl net.ipv4.ip_unprivileged_port_start=0
AmbientCapabilities=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
EOF

    chmod 644 "${SERVICE_FILE}"
    systemctl daemon-reload
    ok "systemd 服务文件已创建"
}

# ======================== 健康检查 ========================
# 读取 /etc/mail_go/mail_go.toml 中 [web] 段的 addr，默认 :8080
toml_web_addr() {
    local cfg="${CONFIG_DIR}/mail_go.toml"
    [[ -f "$cfg" ]] || return 0

    awk '
        /^[[:space:]]*\[web\][[:space:]]*$/ { in_web=1; next }
        in_web && /^[[:space:]]*\[/ { exit }
        in_web {
            line=$0
            sub(/^[[:space:]]+/, "", line)
            if (line ~ /^addr[[:space:]]*=/) {
                sub(/^addr[[:space:]]*=[[:space:]]*/, "", line)
                sub(/[[:space:]]*#.*/, "", line)
                gsub(/"/, "", line)
                gsub(/\047/, "", line)
                sub(/[[:space:]]+$/, "", line)
                print line
                exit
            }
        }
    ' "$cfg"
}

health_check() {
    local addr port host
    addr="$(toml_web_addr)"
    [[ -n "$addr" ]] || addr=":8080"

    port="${addr##*:}"
    if ! [[ "$port" =~ ^[0-9]+$ ]]; then
        warn "无法解析 Web 监听地址: ${addr}，跳过健康检查"
        return 0
    fi
    if [[ "$port" -eq 0 ]]; then
        warn "Web 端口为 0，跳过健康检查"
        return 0
    fi

    case "$addr" in
        :*|0.0.0.0:*|"[::]:"*) host="127.0.0.1" ;;
        *) host="${addr%:*}" ;;
    esac
    [[ -n "$host" ]] || host="127.0.0.1"

    if ! command -v curl >/dev/null 2>&1; then
        warn "未安装 curl，跳过健康检查"
        return 0
    fi

    info "健康检查: http://${host}:${port}/api/health"
    local attempt
    for ((attempt = 0; attempt < 30; attempt++)); do
        if curl -fsS --max-time 2 "http://${host}:${port}/api/health" >/dev/null 2>&1; then
            ok "健康检查通过"
            return 0
        fi
        sleep 1
    done

    warn "健康检查未通过（30 秒）"
    return 1
}

print_rollback_hint() {
    if [[ -x "${INSTALL_DIR}/mail_go.prev" ]]; then
        echo "可回滚到上一版本："
        echo "  sudo cp ${INSTALL_DIR}/mail_go.prev ${INSTALL_DIR}/mail_go && sudo systemctl restart ${SERVICE_NAME}"
    fi
}

print_install_summary() {
    echo ""
    info "========== 安装完成 =========="
    echo "  程序目录: ${INSTALL_DIR}"
    echo "  配置文件: ${CONFIG_DIR}/mail_go.toml"
    echo "  数据目录: ${DATA_DIR}"
    echo "  附件目录: ${DATA_DIR}/attachments"
    echo "  日志目录: ${LOG_DIR}"
    echo "  服务管理: systemctl {start|stop|restart|status} ${SERVICE_NAME}"
    echo "  查看日志: journalctl -u ${SERVICE_NAME} -f"
    echo ""
    echo "  默认监听端口:"
    echo "    SMTP  25 / 465(TLS)    IMAP  143 / 993(TLS)"
    echo "    POP3  110 / 995(TLS)   Web   :8080"
    echo ""
    echo "  初始管理员: admin@example.com"
    echo "  初始密码由程序首次启动时随机生成，查看方式:"
    echo "    journalctl -u ${SERVICE_NAME} -n 100 | grep 初始密码"
    echo ""
    warn "⚠ 请登录后立即修改初始密码！"
}

# ======================== 安装主流程（部署阶段） ========================
do_install_deploy() {
    info "========== 部署 ${SERVICE_NAME} =========="
    check_root
    [[ "$(uname -s)" == "Linux" ]] || error "本脚本仅支持 Linux（systemd）"
    command -v systemctl >/dev/null 2>&1 || error "未找到 systemctl，本脚本仅支持 systemd 系统"
    if [[ ! -x "$BUILD_OUT" ]]; then
        error "未找到构建产物 ${BUILD_OUT}，请以普通用户运行: ./install.sh install"
    fi

    # 1. 创建用户
    ensure_user

    # 2. 创建目录
    ensure_dirs

    # 3. 部署文件
    deploy_files

    # 4. 安装服务
    install_service

    # 5. 启动并设置开机自启
    info "启动服务 ..."
    systemctl enable --quiet "${SERVICE_NAME}"
    if ! systemctl restart "${SERVICE_NAME}"; then
        warn "服务启动失败，最近日志："
        journalctl -u "${SERVICE_NAME}" -n 60 --no-pager 2>/dev/null || true
        print_rollback_hint
        exit 1
    fi

    local active=0 attempt
    for ((attempt = 0; attempt < 15; attempt++)); do
        if systemctl is-active --quiet "${SERVICE_NAME}"; then
            active=1
            break
        fi
        sleep 1
    done
    if [[ "$active" -ne 1 ]]; then
        warn "服务未保持运行，最近日志："
        journalctl -u "${SERVICE_NAME}" -n 60 --no-pager 2>/dev/null || true
        print_rollback_hint
        exit 1
    fi
    ok "服务启动成功"

    # 6. 健康检查
    if ! health_check; then
        warn "服务健康检查未通过，最近日志："
        journalctl -u "${SERVICE_NAME}" -n 60 --no-pager 2>/dev/null || true
        print_rollback_hint
        exit 1
    fi

    # 7. 配置 Caddy 证书同步（若检测到 Caddy），供后台一键导入使用
    setup_caddy_if_available

    print_install_summary
}

# ======================== Caddy 证书同步 ========================
# mail_go 后台有一键“从 Caddy 获取证书”功能：从 Caddy 的证书存储读取
# 域名证书与私钥并导入邮件服务。Caddy 证书目录默认仅 caddy 用户可读
# （0700/0600），且证书续期后文件会被替换（权限重置），因此安装一个
# root 权限的 systemd path/timer 同步任务，把 Caddy 证书树镜像到
# mail_go 可读的 <storage>/tls/caddy 目录，续期后自动更新；
# 同时授予 ACL 作为直接读取的兜底。用法: sudo ./install.sh setup-caddy-cert [caddy数据目录]

# 探测 Caddy 数据目录（包含 certificates/ 子目录的那个目录）
find_caddy_data_dir() {
    local candidates=(
        "/var/lib/caddy/.local/share/caddy"
        "/root/.local/share/caddy"
        "/home/caddy/.local/share/caddy"
    )
    local d
    for d in "${candidates[@]}"; do
        if [[ -d "${d}/certificates" ]]; then
            echo "${d}"
            return 0
        fi
    done
    # systemd 服务可能配置了自定义 HOME
    local home
    home=$(systemctl show caddy -p Environment --value 2>/dev/null | grep -oP '(?<=HOME=)[^ ]+' || true)
    if [[ -n "${home}" && -d "${home}/.local/share/caddy/certificates" ]]; then
        echo "${home}/.local/share/caddy"
        return 0
    fi
    return 1
}

# 用 ACL 授予 mail_go 用户读取 Caddy 证书的权限（幂等，兜底用：
# 续期后 caddy 以 0600 重建文件，ACL 可能失效，靠同步任务保障）
setup_caddy_acls() {
    local data_dir="${1:-$(find_caddy_data_dir 2>/dev/null || true)}"
    [[ -n "${data_dir}" ]] || return 1
    local certs_dir="${data_dir}/certificates"
    [[ -d "${certs_dir}" ]] || return 1

    command -v setfacl &>/dev/null || return 1

    # 各级父目录需要 x（遍历）权限
    local p="${data_dir}"
    while [[ "${p}" != "/" ]]; do
        setfacl -m "u:${SERVICE_USER}:x" "${p}" 2>/dev/null
        p="$(dirname "${p}")"
    done
    setfacl -R -m "u:${SERVICE_USER}:rX" "${certs_dir}" 2>/dev/null
    setfacl -R -m "d:u:${SERVICE_USER}:rX" "${certs_dir}" 2>/dev/null
    return 0
}

# 安装证书同步脚本 + systemd path/timer 单元，并立即同步一次
install_caddy_sync() {
    local data_dir="$1"
    local sync_script="/usr/local/sbin/mailgo-caddy-cert-sync.sh"
    local sync_dir="${DATA_DIR}/tls/caddy"
    local certs_dir="${data_dir}/certificates"

    # 同步脚本（把数据目录固化进去）
    cat > "${sync_script}" <<EOF
#!/usr/bin/env bash
# MailGo - 将 Caddy 证书存储镜像到 mail_go 可读目录（root 运行，
# 由 mailgo-caddy-sync.{path,timer} 触发），供后台一键导入使用。
set -euo pipefail
SRC="${certs_dir}"
SYNC="${sync_dir}"
[[ -d "\${SRC}" ]] || exit 0
mkdir -p "\${SYNC}"
rm -rf "\${SYNC}/.certs.tmp"
cp -a "\${SRC}" "\${SYNC}/.certs.tmp"
chown -R "${SERVICE_USER}:${SERVICE_USER}" "\${SYNC}/.certs.tmp"
chmod -R u+rwX,go-rwx "\${SYNC}/.certs.tmp"
rm -rf "\${SYNC}/certificates"
mv "\${SYNC}/.certs.tmp" "\${SYNC}/certificates"
EOF
    chmod 700 "${sync_script}"

    cat > /etc/systemd/system/mailgo-caddy-sync.service <<EOF
[Unit]
Description=MailGo - 同步 Caddy 证书到 mail_go TLS 目录
After=network.target

[Service]
Type=oneshot
ExecStart=${sync_script}
EOF

    cat > /etc/systemd/system/mailgo-caddy-sync.path <<EOF
[Unit]
Description=MailGo - 监视 Caddy 证书目录变化并触发同步

[Path]
PathChanged=${certs_dir}
PathChanged=${certs_dir}/*/*
Unit=mailgo-caddy-sync.service

[Install]
WantedBy=multi-user.target
EOF

    cat > /etc/systemd/system/mailgo-caddy-sync.timer <<EOF
[Unit]
Description=MailGo - 定期同步 Caddy 证书（开机 + 每日兜底）

[Timer]
OnBootSec=1min
OnUnitActiveSec=1d
Unit=mailgo-caddy-sync.service

[Install]
WantedBy=timers.target
EOF

    systemctl daemon-reload
    systemctl enable --now mailgo-caddy-sync.path mailgo-caddy-sync.timer >/dev/null
    systemctl start mailgo-caddy-sync.service
    return 0
}

setup_caddy_if_available() {
    local caddy_data
    caddy_data="$(find_caddy_data_dir 2>/dev/null || true)"
    if [[ -z "${caddy_data}" ]]; then
        return 0
    fi

    info "检测到 Caddy（${caddy_data}），配置证书同步任务 ..."
    if install_caddy_sync "${caddy_data}"; then
        ok "Caddy 证书同步已配置（后台可一键导入证书）"
    else
        warn "Caddy 证书同步配置失败，可稍后手动执行: sudo bash ${SELF} setup-caddy-cert"
    fi
    # ACL 兜底（失败不影响使用）
    if command -v setfacl &>/dev/null; then
        setup_caddy_acls "${caddy_data}" || true
    fi
}

do_setup_caddy_cert() {
    check_root
    local data_dir="${2:-}"
    if [[ -z "${data_dir}" ]]; then
        data_dir="$(find_caddy_data_dir || true)"
        if [[ -z "${data_dir}" ]]; then
            error "未检测到 Caddy 数据目录（/var/lib/caddy 等），请手动指定: sudo bash ${SELF} setup-caddy-cert <caddy数据目录>"
        fi
        info "检测到 Caddy 数据目录: ${data_dir}"
    elif [[ ! -d "${data_dir}/certificates" ]]; then
        error "目录 ${data_dir} 下未找到 certificates/ 子目录，请确认传入的是 Caddy 数据目录"
    fi

    info "安装证书同步任务（systemd path + timer，续期后自动同步）..."
    install_caddy_sync "${data_dir}"
    ok "证书同步任务已安装并完成首次同步"

    if command -v setfacl &>/dev/null && setup_caddy_acls "${data_dir}"; then
        ok "已授予 ${SERVICE_USER} 用户直接读取 Caddy 证书的 ACL 权限（兜底）"
    else
        warn "未配置 ACL 兜底（不影响使用，同步镜像始终可读）"
    fi

    ok "现在可在管理后台“编辑域名”页点击“从 Caddy 获取证书”一键导入"
}

# ======================== 卸载 ========================
do_uninstall() {
    info "========== 卸载 ${SERVICE_NAME} =========="
    check_root

    # 停止服务
    if systemctl is-active --quiet "${SERVICE_NAME}" 2>/dev/null; then
        systemctl stop "${SERVICE_NAME}"
        info "服务已停止"
    fi

    # 禁用开机自启
    if systemctl is-enabled --quiet "${SERVICE_NAME}" 2>/dev/null; then
        systemctl disable "${SERVICE_NAME}"
        info "已禁用开机自启"
    fi

    # 删除服务文件
    if [[ -f "${SERVICE_FILE}" ]]; then
        rm -f "${SERVICE_FILE}"
        systemctl daemon-reload
        info "服务文件已删除"
    fi

    # 询问是否删除数据
    echo ""
    warn "以下目录包含运行数据，是否删除？"
    echo "  [1] ${INSTALL_DIR}  (程序文件)"
    echo "  [2] ${DATA_DIR}     (数据库+附件)"
    echo "  [3] ${CONFIG_DIR}   (配置文件)"
    echo "  [4] ${LOG_DIR}      (日志)"
    echo "  [0] 全部保留（默认）"
    echo "  [a] 全部删除"
    echo ""
    read -rp "请选择 [0/a/组合如 14]: " choice

    case "${choice:-0}" in
        0)
            info "保留所有数据目录"
            ;;
        a|A)
            rm -rf "${INSTALL_DIR}" "${DATA_DIR}" "${CONFIG_DIR}" "${LOG_DIR}"
            info "所有数据目录已删除"
            ;;
        *)
            [[ "${choice}" == *1* ]] && rm -rf "${INSTALL_DIR}" && info "已删除 ${INSTALL_DIR}"
            [[ "${choice}" == *2* ]] && rm -rf "${DATA_DIR}" && info "已删除 ${DATA_DIR}"
            [[ "${choice}" == *3* ]] && rm -rf "${CONFIG_DIR}" && info "已删除 ${CONFIG_DIR}"
            [[ "${choice}" == *4* ]] && rm -rf "${LOG_DIR}" && info "已删除 ${LOG_DIR}"
            ;;
    esac

    # 删除用户（如果没有其他依赖）
    if id "${SERVICE_USER}" &>/dev/null; then
        read -rp "是否删除系统用户 ${SERVICE_USER}？[y/N]: " del_user
        if [[ "${del_user}" =~ ^[Yy]$ ]]; then
            userdel "${SERVICE_USER}"
            info "用户 ${SERVICE_USER} 已删除"
        fi
    fi

    ok "卸载完成"
}

# ======================== 服务控制 ========================
do_start() {
    check_root
    systemctl start "${SERVICE_NAME}"
    sleep 1
    if systemctl is-active --quiet "${SERVICE_NAME}"; then
        ok "服务已启动"
    else
        error "服务启动失败，查看日志: journalctl -u ${SERVICE_NAME} -n 50"
    fi
}

do_stop() {
    check_root
    systemctl stop "${SERVICE_NAME}"
    ok "服务已停止"
}

do_restart() {
    check_root
    systemctl restart "${SERVICE_NAME}"
    sleep 1
    if systemctl is-active --quiet "${SERVICE_NAME}"; then
        ok "服务已重启"
    else
        error "服务重启失败，查看日志: journalctl -u ${SERVICE_NAME} -n 50"
    fi
}

do_status() {
    systemctl status "${SERVICE_NAME}" --no-pager || true
}

# ======================== 入口 ========================
case "${1:-}" in
    install)
        if [[ $ROOT_PHASE -eq 1 ]]; then
            do_install_deploy
        else
            do_build_install
        fi
        ;;
    uninstall)         do_uninstall         ;;
    start)             do_start             ;;
    stop)              do_stop              ;;
    restart)           do_restart           ;;
    status)            do_status            ;;
    setup-caddy-cert)  do_setup_caddy_cert  ;;
    *)
        if [[ $ROOT_PHASE -eq 1 ]]; then
            error "${ROOT_PHASE_ARG} 仅用于脚本内部部署阶段，请勿手动调用"
        fi
        echo "用法:"
        echo "  ./install.sh install          — 拉取当前仓库最新代码+构建，自动 sudo 部署/更新"
        echo "  sudo ./install.sh uninstall   — 卸载服务（可选保留数据）"
        echo "  sudo ./install.sh start       — 启动服务"
        echo "  sudo ./install.sh stop        — 停止服务"
        echo "  sudo ./install.sh restart     — 重启服务"
        echo "  sudo ./install.sh status      — 查看服务状态"
        echo "  sudo ./install.sh setup-caddy-cert [caddy数据目录]"
        echo "                                — 配置 Caddy 证书同步（后台“从 Caddy 获取证书”的前置条件）"
        echo ""
        echo "install 可选环境变量:"
        echo "  REMOTE=origin   拉取代码的 git remote（默认自动探测）"
        echo "  BRANCH=main     部署分支"
        echo "  SKIP_PULL=1     跳过 git 拉取，使用当前工作区代码构建"
        exit 1
        ;;
esac
