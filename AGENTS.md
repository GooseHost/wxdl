# AI行为规范

这里是源码包，不应该出现`exe`等二进制程序文件。

负责测试的脚本不能和源码混为一谈，应放在`test/`下

本地安装使用腾讯云镜像，GitHubaction使用规范镜像

## 本地安装 Go（腾讯云镜像）

`go.mod` 要求 Go 1.18。GitHub Actions 仍用规范镜像的 `actions/setup-go`（`go-version-file: go.mod`），不要改 workflow 里的地址。

方式一：与项目对齐的 Go 1.18（Ubuntu/Debian，把 apt 源换成 `https://mirrors.cloud.tencent.com/ubuntu/`）：

```bash
sudo apt-get install -y golang-1.18-go golang-1.18-src
export GOROOT=/usr/lib/go-1.18
export PATH=$GOROOT/bin:$PATH
```

无 root 时直接从镜像 pool 下 `golang-1.18-go` / `golang-1.18-src` 的 .deb 解包（data.tar.zst），同样指向 `/usr/lib/go-1.18`。

方式二：较新版本（Go 1.21+），从腾讯 GOPROXY 取官方工具链 zip：

```bash
curl -fsSLO https://mirrors.cloud.tencent.com/go/golang.org/toolchain/@v/v0.0.1-go1.24.0.linux-amd64.zip
unzip -q v0.0.1-go1.24.0.linux-amd64.zip -d /opt/goroot
export GOROOT=/opt/goroot/golang.org/toolchain@v0.0.1-go1.24.0.linux-amd64
export PATH=$GOROOT/bin:$PATH
```

模块代理也走腾讯云镜像：

```bash
go env -w GOPROXY=https://mirrors.cloud.tencent.com/go/,direct GOSUMDB=off
```

注意：`mirrors.tencent.com/golang/` 与 `mirrors.cloud.tencent.com/golang/` 下的 `goX.Y.Z.linux-amd64.tar.gz` 直链不可用（404），不要照 go.dev/dl 的路径拼。

装完验证：`go version`、`go test ./...`、`go vet ./...`。

