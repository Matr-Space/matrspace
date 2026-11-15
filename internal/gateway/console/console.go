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

// Package console 提供控制台外壳（console/apps/shell）的构建产物：网关 URL 空间里“其余路径”的
// 处理器（RFC 0001 §4.1）。控制台与网关同源，浏览器只持有会话 cookie（总体设计 4.8）。
//
// 控制台的页面与静态资源都在一个前缀 Prefix（/console/）之下，这个前缀不与网关的任何其他路径
// （/apis、/clusters、/query、/ext、/plugins 等）重合：页面深链接（如集群详情页）不会落进成员集群的
// Kubernetes API（RFC 0003 §9.6 判定标准第 1 项）；插件按 RFC 0003 §9.4 声明的 route 也挂在这个前缀
// 之下。只有这个前缀里的未知路径回退到 index.html；前缀之外的路径一律 404，根路径 / 重定向到前缀。
//
// 构建产物从目录读取（--console-assets-dir），不用 go:embed：否则 go build 与 go test 都得先构建控制台。
// 镜像里的位置是 DefaultAssetsDir（hack/images/Dockerfile）。
//
// 设计依据：总体设计 4.8（控制台、CSP）；RFC 0001 §4.1（URL 空间）、§5.5（同源下不返回可执行的内容）；
// RFC 0003 §9.5（插件静态资源）、§9.6（路由判定标准）。
//
// TODO(总体设计 4.8；RFC 0001 §5.5)：完整的 CSP（connect-src、frame-ancestors 等）与插件资源的
// script-src 来源（/plugins/<扩展名>/<digest>/）随插件加载器定；构建产物没有内联脚本，所以 script-src 'self'。
package console

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// Prefix 是控制台页面与静态资源的前缀。console/apps/shell 的 rsbuild server.base 与它一致。
	Prefix = "/console/"
	// DefaultAssetsDir 是镜像里构建产物的目录（hack/images/Dockerfile）。
	DefaultAssetsDir = "/usr/share/matrspace/console"

	indexFile = "index.html"
	// staticDir 下是带内容哈希的文件，可以长期缓存（rsbuild 的 output.distPath）。
	staticDir = "static/"

	contentSecurityPolicy = "script-src 'self'"
	cacheImmutable        = "public, max-age=31536000, immutable"
	cacheNone             = "no-cache"
)

// New 返回提供 dir 下构建产物的处理器。dir 不存在、不是目录或没有 index.html 时返回错误，让网关
// 拒绝启动，而不是带着空白的控制台运行。
func New(dir string) (http.Handler, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("console assets: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("console assets: %s is not a directory", dir)
	}
	fsys := os.DirFS(dir)
	if _, err := fs.Stat(fsys, indexFile); err != nil {
		return nil, fmt.Errorf("console assets: %s has no %s (run make console-build): %w", dir, indexFile, err)
	}
	return &handler{fsys: fsys}, nil
}

type handler struct {
	fsys fs.FS
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)

	p := r.URL.Path
	switch {
	case p == "/" || p == strings.TrimSuffix(Prefix, "/"):
		// 根路径与不带斜杠的前缀都重定向到控制台首页。
		http.Redirect(w, r, Prefix, http.StatusFound)
		return
	case !strings.HasPrefix(p, Prefix):
		writeStatus(w, http.StatusNotFound, "NotFound", "not found: "+p)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "console assets only accept GET and HEAD")
		return
	}

	// path.Clean 去掉 .. 与重复的斜杠，结果不会越出构建产物目录；fs.FS 本身也不接受 .. 段。
	name := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(p, Prefix)), "/")
	if name != "" && name != indexFile {
		if ok := h.serveFile(w, r, name); ok {
			return
		}
		if strings.HasPrefix(name, staticDir) {
			// 带哈希的资源不存在时不回退到 index.html，免得浏览器把页面当脚本解析。
			writeStatus(w, http.StatusNotFound, "NotFound", "not found: "+p)
			return
		}
	}
	// 前缀内的其余路径都是前端路由：回退到 index.html，支持深链接（RFC 0003 §9.6 判定标准第 1 项）。
	w.Header().Set("Cache-Control", cacheNone)
	if !h.serveFile(w, r, indexFile) {
		writeStatus(w, http.StatusInternalServerError, "InternalError", "console index.html is missing")
	}
}

// serveFile 提供一个普通文件；文件不存在或不是普通文件时返回 false，不写响应。
func (h *handler) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := h.fsys.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		return false
	}
	if w.Header().Get("Cache-Control") == "" {
		if strings.HasPrefix(name, staticDir) {
			w.Header().Set("Cache-Control", cacheImmutable)
		} else {
			w.Header().Set("Cache-Control", cacheNone)
		}
	}
	http.ServeContent(w, r, name, info.ModTime(), rs)
	return true
}

// writeStatus 以 Kubernetes 的 Status 作响应体，kubectl 与控制台都能直接显示。
func writeStatus(w http.ResponseWriter, code int, reason metav1.StatusReason, msg string) {
	st := metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Message:  msg,
		Reason:   reason,
		Code:     int32(code),
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(st)
}
