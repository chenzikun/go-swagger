#!/usr/bin/env bash
#
# 在两套依赖组合下运行同一份能力验证，确认 GoSwagger 与 Go 版本无关：
#
#   baseline  go.mod      go 1.22 + gin v1.10.1  （项目声明的最低版本）
#   forward   modern.mod  go 1.25 + gin v1.12.0  （最新依赖，前向兼容检查）
#
# gin v1.10.1 是最后一个只要求 go 1.20 的版本（v1.11.0 起要求 go 1.23，
# v1.12.0 要求 go 1.25），所以 baseline 用 go 1.22 就能覆盖。
#
# 用法:
#   ./verify.sh              # 两套都跑
#   ./verify.sh baseline
#   ./verify.sh forward
#
# forward 会切到 go1.25 工具链，驱动它的 go 必须 >= 1.21。
# 若本机默认 go 更老，用 GO_FORWARD 指定：
#   GO_FORWARD=/opt/homebrew/opt/go/bin/go ./verify.sh forward

set -euo pipefail
cd "$(dirname "$0")"

target="${1:-all}"

# minor_of 取出 go 的次版本号，例如 go1.22.6 -> 22
minor_of() {
	"$1" env GOVERSION | sed -E 's/^go[0-9]+\.([0-9]+).*/\1/'
}

run_baseline() {
	echo "===== baseline: go.mod (go 1.22 + gin v1.10.1) ====="
	if [ "$(minor_of go)" -lt 22 ]; then
		echo "跳过: $(go env GOVERSION) 低于 go1.22，无法构建本模块" >&2
		echo "用 gvm use go1.22 或其他方式切到 go1.22+ 后重试" >&2
		return 1
	fi
	go version
	rm -rf docs
	go run .
}

run_forward() {
	local gocmd="${GO_FORWARD:-go}"
	if [ "$(minor_of "$gocmd")" -lt 21 ]; then
		echo "跳过 forward: $($gocmd env GOVERSION) 不支持 GOTOOLCHAIN 自动切换（需要 >= go1.21）" >&2
		echo "用 GO_FORWARD=/path/to/newer/go ./verify.sh forward 指定一个较新的 go" >&2
		return 1
	fi

	echo "===== forward: modern.mod (go 1.25 + gin v1.12.0) ====="
	rm -rf docs
	# go env 里若设了 GONOSUMDB/GOPRIVATE=*，工具链模块会因无法校验而拒绝下载
	env -u GONOSUMDB -u GOPRIVATE GOTOOLCHAIN=go1.25.0 GOSUMDB=sum.golang.org \
		"$gocmd" run -modfile=modern.mod .
}

case "$target" in
baseline) run_baseline ;;
forward) run_forward ;;
all)
	run_baseline
	echo
	run_forward
	;;
*)
	echo "未知参数: $target（可选 baseline / forward / all）" >&2
	exit 2
	;;
esac
