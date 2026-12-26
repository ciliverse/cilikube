# CiliKube for Linux

Run the bundle on the matching architecture as an unprivileged user. The archive contains a static Go server with SQLite, the compiled console, the authorization model and the two built-in plugins. Install `helm` and `kubectl` separately if you need their CLI-backed operations. No cluster is imported when the server starts.

Verify the archive using `SHA256SUMS` from the [release](https://github.com/ciliverse/cilikube/releases) before extracting. From the extracted directory, create the two keys **once** and keep a private backup. Use the same keys for every restart and upgrade.

```bash
umask 077
keys="$HOME/.cilikube-server.env"
if [ ! -e "$keys" ]; then
  printf 'JWT_SECRET=%s\nENCRYPTION_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 16)" > "$keys"
fi
set -a
. "$keys"
set +a
./bin/cilikube --config configs/config.yaml
```

Open <http://127.0.0.1:8080>. For a fresh database sign in with `admin` / `12345678` and change the password immediately. The default listener is loopback only. For remote access, use an SSH tunnel or a TLS reverse proxy that supports WebSockets and unbuffered event streams. Check `/ready` and `/api/v1/system/version`. The default AI provider is simulated. Only enable a real provider after reviewing what will be sent.

Before upgrading, stop the old instance and back up the database, `uploads/` if present, configuration and keys. Extract to a fresh directory. Keep the data and keys together and review new defaults. A rollback after schema migration requires the matching pre-upgrade database. Keep SQLite to one process.

## 中文

选用与主机架构相符的压缩包，在解压前用发布页的 `SHA256SUMS` 核对文件。解压后用普通用户进入目录，执行上面的命令。首次生成的密钥保存在 `~/.cilikube-server.env`，重启或升级时沿用原密钥。按需另装 Helm 和 kubectl。

浏览器打开 <http://127.0.0.1:8080>，全新安装的初始账号为 `admin`，密码为 `12345678`，首次登录需立即修改。默认只监听本机，AI 使用模拟数据，不会自动导入集群。升级前停服并备份数据库、上传文件、配置与密钥。发生数据库迁移后，回退时需要同时还原匹配的数据库。SQLite 只运行一个实例。
