// Package anpbin 不含代码，只固定上游 apiserver-network-proxy 的版本，供 scripts/build.sh 构建其二进制。
// 两个空白导入让 go mod tidy 保留对两个模块的直接要求：上游 go.mod 里把 konnectivity-client
// replace 到本仓库目录，作为依赖时这个 replace 不生效，所以要显式要求与 server 同一版本。
package anpbin

import (
	_ "sigs.k8s.io/apiserver-network-proxy/konnectivity-client/pkg/client"
	_ "sigs.k8s.io/apiserver-network-proxy/pkg/server"
)
