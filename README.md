# SMTP Gateway

SMTP Gateway 是一个轻量、自托管的 SMTP 聚合网关。应用只需连接一个标准 SMTP 入口，网关会根据优先级、权重、额度和发件人授权选择已配置的上游 SMTP 服务。

第一版以 MySQL 为主数据库，通过 Docker Compose 部署。服务包含 SMTP 接入、管理 API 和 Vue 3 管理台，前端构建产物嵌入 Go 服务镜像。SQLite 暂未纳入第一版。

## 管理后台预览

![SMTP Gateway 管理台概览](docs/images/dashboard.jpg)

## 功能

- 标准 SMTP 收件端，支持 AUTH PLAIN 和 LOGIN、STARTTLS 与隐式 TLS。
- 多个上游 SMTP 渠道，支持连接测试、启停、每日额度、发件人授权、优先级和权重调度。
- 上游连接、信封、收件人或 SMTP 明确拒绝时自动尝试下一个可用渠道。
- 上游接受状态不明确时记录为“状态未知”并停止重试，避免因盲目切换造成重复邮件。
- 独立下游 SMTP 凭证，支持每日额度、启停和发件人授权。
- 管理员首次初始化、登录、密码哈希、签名会话 Cookie。
- 管理后台含概览、渠道、凭证、发送日志和系统设置。
- MySQL 自动建表，包含凭证发送额度和上游渠道额度的并发计数。
- 上游 SMTP 密码以 AES-GCM 加密保存。管理员密码和下游 SMTP 密码使用 bcrypt 哈希保存。
- Docker 镜像支持 `linux/amd64` 和 `linux/arm64`。

邮件内容会在内存中转发，不会写入发送日志。日志保存 SMTP 信封发件人、收件人、主题、大小、状态、时间和错误信息。

## 快速启动

需要 Docker Engine 和 Docker Compose。先准备部署目录，复制配置模板并生成首次启动使用的随机密钥：

```sh
git clone https://github.com/rodert/new-mail.git
cd new-mail
cp .env.example .env
python3 - <<'PY'
import secrets
from pathlib import Path

path = Path('.env')
values = {
    'MYSQL_PASSWORD': secrets.token_hex(32),
    'MYSQL_ROOT_PASSWORD': secrets.token_hex(32),
    'APP_SECRET': secrets.token_hex(32),
    'APP_ENCRYPTION_KEY': secrets.token_hex(32),
}
lines = path.read_text().splitlines()
for index, line in enumerate(lines):
    key, separator, value = line.partition('=')
    if separator and key in values and value.startswith('replace-with-'):
        lines[index] = f'{key}={values[key]}'
path.write_text('\n'.join(lines) + '\n')
PY
docker compose up -d
```

打开 `http://服务器地址:8080`，创建第一个管理员账号。MySQL 仅加入 Compose 内部网络，数据库文件保存在部署目录的 `data/mysql`。

若 GHCR 镜像包尚未公开，在 GitHub 仓库的 **Packages** 页面将镜像包设为公开，或先在服务器登录 GHCR。Fork 仓库需要将 `.env` 中的 `SMTP_GATEWAY_IMAGE` 改为对应镜像名。

## 启用安全 SMTP

管理后台可以在没有证书时启动，但 SMTP 认证默认只允许在 TLS 连接上进行。要向网站和应用提供可用的 SMTP AUTH，请在部署目录创建 `certs`，放入域名证书和私钥，并在 `.env` 设置容器内路径：

```dotenv
SMTP_DOMAIN=mail.example.com
TLS_CERT_FILE=/certs/fullchain.pem
TLS_KEY_FILE=/certs/privkey.pem
COOKIE_SECURE=false
```

证书域名应与 `SMTP_DOMAIN` 一致。Linux 上容器使用 UID/GID `10001` 运行，私钥需要允许该 UID 读取，例如将私钥属主设为 `10001:10001` 并使用 `640` 权限。HTTPS 反向代理管理后台时，将 `COOKIE_SECURE=true`，并通过 HTTPS 访问管理台。

更新证书文件后运行 `docker compose restart smtp-gateway`，让服务重新载入证书。

应用接入参数如下：

| 设置 | 建议值 |
| --- | --- |
| SMTP 服务器 | `.env` 中的 `SMTP_DOMAIN` |
| SMTP 端口 | `587`，STARTTLS |
| 隐式 TLS 端口 | `465` |
| 用户名 / 密码 | 管理后台创建的 SMTP 凭证 |
| SMTP 身份验证 | PLAIN 或 LOGIN |

端口映射可分别通过 `SMTP_STARTTLS_PORT` 和 `SMTP_TLS_PORT` 调整。`2525` 是可选 SMTP 入口，同样支持 STARTTLS。明文认证默认关闭，不要在公网部署时开启 `ALLOW_INSECURE_AUTH`。

## 上游渠道与发件人授权

在“渠道管理”中添加 SMTP 主机、端口、加密方式及上游账号。支持 `STARTTLS`、隐式 `TLS / SSL` 和无加密连接。无加密方式仅适用于可信网络中的上游服务。

数值较小的优先级先尝试。同一优先级内可以使用系统设置中的加权或轮询策略。渠道和下游凭证均可配置逗号分隔的发件人地址，也可使用 `*@example.com` 格式授权域名。空白授权列表表示该对象没有额外的发件人限制。

上游错误发生在邮件正文传输完成、最终 DATA 响应到达之前时，网关会停止自动故障切换并将结果记为“状态未知”。SMTP 服务商可能已经接收了邮件，重新投递存在重复发送的可能。

## Docker 配置

| 变量 | 用途 | 默认值 |
| --- | --- | --- |
| `HTTP_PORT` | 管理后台和 API 主机端口 | `8080` |
| `SMTP_PORT` | SMTP 主机端口 | `2525` |
| `SMTP_STARTTLS_PORT` | STARTTLS 主机端口 | `587` |
| `SMTP_TLS_PORT` | 隐式 TLS 主机端口 | `465` |
| `MYSQL_PASSWORD` | 应用数据库账号密码 | 必填 |
| `MYSQL_ROOT_PASSWORD` | MySQL root 密码 | 必填 |
| `APP_SECRET` | 管理员会话签名密钥 | 必填，至少 32 字符 |
| `APP_ENCRYPTION_KEY` | 上游密码加密密钥 | 必填，至少 32 字符 |
| `SMTP_DOMAIN` | SMTP 服务的 EHLO/HELO 域名 | `localhost` |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | 容器内证书和私钥路径 | 空，TLS 未启用 |
| `SMTP_MAX_MESSAGE_BYTES` | 单封邮件大小上限 | `26214400` |
| `SMTP_MAX_RECIPIENTS` | 单封邮件收件人数上限 | `100` |
| `ALLOW_INSECURE_AUTH` | 允许无 TLS 连接进行 AUTH | `false` |
| `COOKIE_SECURE` | 管理 Cookie 是否仅经 HTTPS 发送 | `false` |

`APP_ENCRYPTION_KEY` 必须长期保存。更换此密钥会导致数据库中已有的上游密码无法解密。部署目录中的 `.env`、`data/mysql` 和证书私钥请自行备份。

检查服务状态与日志：

```sh
docker compose ps
docker compose logs -f smtp-gateway
```

升级到已发布的默认分支镜像：

```sh
docker compose pull
docker compose up -d
```

## GitHub Actions 与镜像版本

`.github/workflows/docker-image.yml` 在每次 push 时构建并推送 `linux/amd64` 与 `linux/arm64` 镜像至 GitHub Container Registry。工作流使用仓库自带的 `GITHUB_TOKEN`，并授予 `packages: write` 权限。

镜像版本格式为 `vYYYYMMDD.<run_number>-<short_sha>`，日期按对应 commit 的 UTC 提交日期生成，版本同时包含工作流运行序号和 commit 短 SHA。默认分支仍指向该次 commit 时才会更新 `latest` 标签。其他 commit 保留带版本号的镜像标签。

如果 GHCR 仓库设置了限制，首次发布后在 **Packages** 页面检查镜像包的可见性，并设置为公开。随后用户即可按快速启动步骤拉取镜像。

## 本地构建

```sh
docker build -t smtp-gateway:local .
```

镜像构建阶段会安装前端依赖、构建 Vue 管理台并将静态资源嵌入 Go 二进制。

## 技术选型

- Go、Gin、`emersion/go-smtp`、GORM
- MySQL 8.4
- Vue 3、Vite、Element Plus、Lucide
- Docker Compose、GitHub Actions、GitHub Container Registry

## 许可

项目采用 MIT License，详见 [LICENSE](LICENSE)。
