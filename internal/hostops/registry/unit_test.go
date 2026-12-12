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

package registry

import (
	"slices"
	"strings"
	"testing"
)

// TestRenderUnitGolden：默认 unit 与金样逐字节相同（supplychain §12.1、§17.1）。
func TestRenderUnitGolden(t *testing.T) {
	got, err := RenderUnit(UnitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, UnitName, got)
}

// unitDirectives 读出 unit 里 [段] 下的 键=值。
func unitDirectives(unit string) map[string][]string {
	out := map[string][]string{}
	section := ""
	for line := range strings.Lines(unit) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "["):
			section = strings.Trim(line, "[]")
		default:
			k, v, _ := strings.Cut(line, "=")
			out[section+"."+k] = append(out[section+"."+k], v)
		}
	}
	return out
}

// TestRenderUnitShape 逐项核对加固项与路径，不只靠金样。
func TestRenderUnitShape(t *testing.T) {
	got, err := RenderUnit(UnitOptions{BinaryPath: "/opt/zot/bin/zot", ConfigDir: "/srv/reg/etc", DataDir: "/srv/reg/data"})
	if err != nil {
		t.Fatal(err)
	}
	d := unitDirectives(string(got))
	want := map[string]string{
		"Service.User":            "matr-registry",
		"Service.Group":           "matr-registry",
		"Service.ExecStart":       "/opt/zot/bin/zot serve /srv/reg/etc/config.json",
		"Service.Restart":         "always",
		"Service.NoNewPrivileges": "yes",
		"Service.ProtectSystem":   "strict",
		"Service.ProtectHome":     "yes",
		"Service.PrivateTmp":      "yes",
		"Service.ReadWritePaths":  "/srv/reg/data",
		"Install.WantedBy":        "multi-user.target",
		"Unit.After":              "network-online.target",
		"Unit.Wants":              "network-online.target",
	}
	for k, v := range want {
		if !slices.Equal(d[k], []string{v}) {
			t.Errorf("%s = %q, want %q", k, d[k], v)
		}
	}
}

func TestRenderUnitRejects(t *testing.T) {
	for _, o := range []UnitOptions{
		{BinaryPath: "zot"},
		{ConfigDir: "/etc/matr space"},
		{DataDir: "/var/lib/$HOME"},
		{DataDir: "/var/lib/x;rm"},
		{ConfigDir: "/etc/x/"},
	} {
		if _, err := RenderUnit(o); err == nil {
			t.Errorf("RenderUnit(%+v) accepted an unsafe path", o)
		}
	}
}
