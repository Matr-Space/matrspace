/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package requestinfo_test

import (
	"bufio"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/validate/content"

	"matrspace.com/matrspace/internal/requestinfo"
)

// FuzzClassify 检查分类的不变式（go test 只跑种子；冒烟用 go test -run '^$' -fuzz FuzzClassify）：
//
//   - 与 kube-apiserver 一致：服务端能读进来的请求行，Parse 的结果与 apiserver 的解析器相同；
//   - 升级请求要么是 Upgrade，要么报错，绝不落成 Normal 或 Stream（否则会绕过长连接的约束）；
//   - Upgrade 只给规范形态的 pods exec/attach/portforward，Stream 只给 watch 与 pods/log；
//   - 不是升级的请求，Classify 与 Parse 同时成功或同时失败；结果是确定的。
func FuzzClassify(f *testing.F) {
	for _, tc := range corpus {
		for _, up := range []struct{ conn, upgrade string }{
			{"", ""}, {"Upgrade", "websocket"}, {"keep-alive, upgrade", "SPDY/3.1"}, {"Upgrade", "h2c"}, {"", "websocket"},
		} {
			f.Add(tc.method, tc.target, up.conn, up.upgrade)
		}
	}
	resolver := apiserverResolver()
	f.Fuzz(func(t *testing.T, method, target, conn, upgrade string) {
		h := http.Header{}
		if conn != "" {
			h.Set("Connection", conn)
		}
		if upgrade != "" {
			h.Set("Upgrade", upgrade)
		}
		c, err := requestinfo.Classify(method, target, h)
		c2, err2 := requestinfo.Classify(method, target, h)
		if !reflect.DeepEqual(c, c2) || (err == nil) != (err2 == nil) {
			t.Fatalf("结果不确定：%+v %v / %+v %v", c, err, c2, err2)
		}
		info, perr := requestinfo.Parse(method, target)

		// 与 apiserver 对照：只比较 origin-form 的目标（调用方去掉前缀后总是这种形态；* 与绝对形式
		// 服务端也收，但不会传给 Parse），且 net/http 服务端读进来的目标恰是整个 target。
		if req, rerr := http.ReadRequest(bufio.NewReader(strings.NewReader(
			method + " " + target + " HTTP/1.1\r\nHost: apiserver\r\n\r\n"))); rerr == nil &&
			strings.HasPrefix(target, "/") && req.RequestURI == target {
			want, werr := resolver.NewRequestInfo(req)
			if (werr == nil) != (perr == nil) || (want != nil && !reflect.DeepEqual(want, info)) {
				t.Fatalf("与 apiserver 不一致：apiserver %+v %v，Parse %+v %v", want, werr, info, perr)
			}
		}

		if !requestinfo.IsUpgrade(h) {
			if (err == nil) != (perr == nil) {
				t.Fatalf("非升级请求：Classify 错误 %v，Parse 错误 %v", err, perr)
			}
			if c.Kind == requestinfo.Upgrade || c.Protocol != "" || c.TTY {
				t.Fatalf("非升级请求被判成升级：%+v", c)
			}
		} else if err == nil && c.Kind != requestinfo.Upgrade {
			t.Fatalf("升级请求落成了 %s：%+v", c.Kind, c)
		}
		if err != nil {
			if c.Kind != requestinfo.Normal || c.Protocol != "" || c.Subresource != "" || c.TTY {
				t.Fatalf("出错时只应带 Info：%+v", c)
			}
			if requestinfo.IsUpgrade(h) && perr == nil && !errors.Is(err, requestinfo.ErrUnsupportedUpgrade) {
				t.Fatalf("可解析的升级请求只应报 ErrUnsupportedUpgrade：%v", err)
			}
			return
		}
		if !reflect.DeepEqual(c.Info, info) {
			t.Fatalf("Classify 的 Info 与 Parse 不同：%+v vs %+v", c.Info, info)
		}
		in := c.Info
		switch c.Kind {
		case requestinfo.Upgrade:
			u, _ := url.ParseRequestURI(target)
			ok := (method == http.MethodGet || method == http.MethodPost) &&
				(c.Protocol == requestinfo.WebSocket || c.Protocol == requestinfo.SPDY) &&
				strings.EqualFold(h.Get("Upgrade"), string(c.Protocol)) &&
				in.IsResourceRequest && in.APIPrefix == "api" && in.APIGroup == "" && in.APIVersion == "v1" &&
				in.Resource == "pods" && len(in.Parts) == 3 && c.Subresource == in.Subresource &&
				(c.Subresource == "exec" || c.Subresource == "attach" || c.Subresource == "portforward") &&
				in.Namespace != "" && in.Name != "" &&
				len(content.IsPathSegmentName(in.Namespace)) == 0 && len(content.IsPathSegmentName(in.Name)) == 0 &&
				u != nil && u.RawPath == "" && !requestinfo.IsProxySubresource(in)
			if !ok {
				t.Fatalf("不合规的 Upgrade：%+v %+v", c, in)
			}
			if c.TTY && c.Subresource == "portforward" {
				t.Fatalf("端口转发不应有 tty：%+v", c)
			}
		case requestinfo.Stream:
			if in.Verb != "watch" && (c.Subresource != "log" || in.Resource != "pods" || in.APIGroup != "") {
				t.Fatalf("不合规的 Stream：%+v %+v", c, in)
			}
		case requestinfo.Normal:
			if in.Verb == "watch" || c.Subresource != "" {
				t.Fatalf("watch 不应是 Normal：%+v %+v", c, in)
			}
		default:
			t.Fatalf("未知的类别 %d", c.Kind)
		}
	})
}
