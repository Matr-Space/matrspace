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

package gateway

import (
	"errors"
	"flag"

	"matrspace.com/matrspace/internal/assertion"
)

// minAssertionMaxBytes 是 --assertion-max-bytes 的下限：比它小时连只有几个组的普通断言都签不出来。
const minAssertionMaxBytes = 4 << 10

// AssertionOptions 是集群断言的签发参数（v0.3.0 计划 §3.1；决定 K-4）。
type AssertionOptions struct {
	// AssertionMaxBytes 是一枚断言（Matr-Assertion 头的值）的字节上限：组按目标裁剪之后仍超过它的
	// 请求以 403 拒绝，不发往成员集群。
	AssertionMaxBytes int
}

func (o *AssertionOptions) setDefaults() { o.AssertionMaxBytes = assertion.DefaultMaxBytes }

func (o *AssertionOptions) bindFlags(fs *flag.FlagSet) {
	fs.IntVar(&o.AssertionMaxBytes, "assertion-max-bytes", o.AssertionMaxBytes,
		"一枚集群断言的字节上限；组按目标裁剪之后仍超过它的请求以 403 拒绝")
}

func (o *AssertionOptions) validate() error {
	if o.AssertionMaxBytes < minAssertionMaxBytes {
		return errors.New("--assertion-max-bytes must be at least 4096")
	}
	return nil
}
