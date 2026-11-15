# 验证服务器上的公共环境。被其余脚本 source。
# 目录：$V03（默认 ~/validations/v03）下 src/ 是仓库副本，bin/ 是构建产物，run/ 是每次运行的输出。
export PATH=/usr/local/go/bin:$HOME/go/bin:/usr/local/bin:/usr/bin:/bin
export GOPROXY=https://goproxy.cn,direct
export GOPRIVATE=matrspace.com GONOSUMDB=matrspace.com GONOPROXY=matrspace.com
export GOFLAGS=-mod=mod GOWORK=off
# remotedialer v0.6.2 的 go.mod 写的是 go 1.27.3，仓库的 Go 1.26.1 编不了它；用模块缓存里
# 已按校验和数据库核对过的 go1.27.4 工具链（见报告“环境与版本”）。
export GOTOOLCHAIN=go1.27.4
V03=${V03:-$HOME/validations/v03}
SPIKE=$V03/src/spikes/03-tunnel
BIN=$V03/bin
PKI=$V03/pki
mkdir -p "$BIN" "$V03/run"
