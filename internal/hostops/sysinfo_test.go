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

package hostops

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestProbeSystem(t *testing.T) {
	kernel := &fstest.MapFile{Data: []byte("6.8.0-45-generic\n")}
	dir := &fstest.MapFile{Mode: fs.ModeDir}
	for _, tc := range []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{"v2", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "sys/fs/cgroup/cgroup.controllers": &fstest.MapFile{}}, CgroupV2},
		{"hybrid", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "sys/fs/cgroup/unified/cgroup.controllers": &fstest.MapFile{}}, CgroupHybrid},
		{"v1", fstest.MapFS{"proc/sys/kernel/osrelease": kernel, "sys/fs/cgroup": dir}, CgroupV1},
		{"unknown", fstest.MapFS{"proc/sys/kernel/osrelease": kernel}, CgroupUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, err := ProbeSystem(tc.fsys)
			if err != nil {
				t.Fatal(err)
			}
			if info.KernelVersion != "6.8.0-45-generic" || info.CgroupVersion != tc.want {
				t.Fatalf("得到 %+v，期望内核 6.8.0-45-generic、cgroup %s", info, tc.want)
			}
		})
	}

	if _, err := ProbeSystem(fstest.MapFS{}); err == nil {
		t.Fatal("没有 /proc 时应当报错")
	}
}

func TestSystemInfoCheckOnLinux(t *testing.T) {
	c := SystemInfoCheck{
		GOOS: "linux",
		FS: fstest.MapFS{
			"proc/sys/kernel/osrelease":        &fstest.MapFile{Data: []byte("5.14.0-427.el9.x86_64\n")},
			"sys/fs/cgroup/cgroup.controllers": &fstest.MapFile{},
		},
	}
	res := c.Run(context.Background())
	if res.Status != StatusInfo || res.Details["cgroupVersion"] != CgroupV2 || res.Details["kernelVersion"] != "5.14.0-427.el9.x86_64" {
		t.Fatalf("结果不对：%+v", res)
	}
}

func TestSystemInfoCheckUnsupportedOS(t *testing.T) {
	res := SystemInfoCheck{GOOS: "darwin"}.Run(context.Background())
	if res.Status != StatusUnsupported || !strings.Contains(res.Message, "只支持 Linux") {
		t.Fatalf("非 Linux 应给出清楚的不支持提示：%+v", res)
	}
}

func TestPreflightRunAndPrint(t *testing.T) {
	p := Preflight{Checks: []Check{SystemInfoCheck{GOOS: "darwin"}}}
	results := p.Run(context.Background())
	if len(results) != 1 || Blocked(results) {
		t.Fatalf("不支持的系统不应阻断：%+v", results)
	}
	var buf bytes.Buffer
	if err := Print(&buf, results); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "[Unsupported] system-info") {
		t.Fatalf("输出不对：%q", buf.String())
	}
	if !Blocked([]Result{{Status: StatusFail}}) {
		t.Fatal("有 Fail 时应当阻断")
	}
}
