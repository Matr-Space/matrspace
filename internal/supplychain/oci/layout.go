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

package oci

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/errdef"
)

// tagRE 是 distribution-spec 的标签写法。layout 里的标签也按它校验，使同一份内容在 layout 与仓库之间
// 往返时标签都合法。
var tagRE = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)

// layoutRepo 把共享 layout 里的一个 <repo> 包装成 Target：内容按 digest 共用（离线包里同一个层只存一份，
// 决定 SC-4），标签写成引用名 <repo>:<tag>，各 repo 的标签互不可见。
type layoutRepo struct {
	store *oci.Store
	repo  string
}

var _ Target = (*layoutRepo)(nil)

// IsLocal 判断 f 读的是不是本地文件：layout 端点里的 repo，或 oras-go 的 OCI layout 存储。本地读到的内容
// 比描述符短时重试也不会变好，是文件被截断或改过；远端仓库的短读可能只是连接中途断了。认不出的类型
// 按远端处理（当作可重试）。
func IsLocal(f content.Fetcher) bool {
	switch f.(type) {
	case *layoutRepo, *oci.Store, *oci.ReadOnlyStore:
		return true
	}
	return false
}

func (l *layoutRepo) Fetch(ctx context.Context, d ocispec.Descriptor) (io.ReadCloser, error) {
	return l.store.Fetch(ctx, d)
}

func (l *layoutRepo) Push(ctx context.Context, d ocispec.Descriptor, r io.Reader) error {
	return l.store.Push(ctx, d, r)
}

func (l *layoutRepo) Exists(ctx context.Context, d ocispec.Descriptor) (bool, error) {
	return l.store.Exists(ctx, d)
}

// Predecessors 用于在 layout 里发现 referrer（layout 没有 Referrers API，也不写回退标签）。
func (l *layoutRepo) Predecessors(ctx context.Context, d ocispec.Descriptor) ([]ocispec.Descriptor, error) {
	return l.store.Predecessors(ctx, d)
}

// Resolve 解析 digest 或本 repo 的标签。
func (l *layoutRepo) Resolve(ctx context.Context, reference string) (ocispec.Descriptor, error) {
	if _, err := digest.Parse(reference); err == nil {
		return l.store.Resolve(ctx, reference)
	}
	if !tagRE.MatchString(reference) {
		return ocispec.Descriptor{}, fmt.Errorf("%w: invalid tag %q", errdef.ErrInvalidReference, reference)
	}
	return l.store.Resolve(ctx, l.repo+":"+reference)
}

// Tag 给描述符打本 repo 的标签。
func (l *layoutRepo) Tag(ctx context.Context, d ocispec.Descriptor, reference string) error {
	if !tagRE.MatchString(reference) {
		return fmt.Errorf("%w: invalid tag %q", errdef.ErrInvalidReference, reference)
	}
	return l.store.Tag(ctx, d, l.repo+":"+reference)
}

// Tags 按字典序列出本 repo 的标签（last 之后的部分）。
func (l *layoutRepo) Tags(ctx context.Context, last string, fn func(tags []string) error) error {
	prefix := l.repo + ":"
	var out []string
	err := l.store.Tags(ctx, "", func(all []string) error {
		for _, t := range all {
			tag, ok := strings.CutPrefix(t, prefix)
			// 只取本 repo 的。repo 名与标签都不含冒号，<repo>: 前缀只能匹配本 repo 的引用名；
			// 多出一个冒号的是别人手工写进 index.json 的名字，不认。
			if !ok || strings.Contains(tag, ":") || (last != "" && tag <= last) {
				continue
			}
			out = append(out, tag)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return fn(out)
}
