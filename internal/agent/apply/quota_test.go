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

package apply

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func rl(kv ...string) corev1.ResourceList {
	out := corev1.ResourceList{}
	for i := 0; i+1 < len(kv); i += 2 {
		out[corev1.ResourceName(kv[i])] = resource.MustParse(kv[i+1])
	}
	return out
}

func TestMinHard(t *testing.T) {
	cases := []struct {
		name       string
		a, b, want corev1.ResourceList
	}{
		{"per key minimum", rl("cpu", "4", "memory", "8Gi"), rl("cpu", "2", "memory", "16Gi"), rl("cpu", "2", "memory", "8Gi")},
		{"old-only key kept", rl("cpu", "4", "pods", "10"), rl("cpu", "4"), rl("cpu", "4", "pods", "10")},
		{"new-only key added", rl("cpu", "4"), rl("cpu", "4", "pods", "10"), rl("cpu", "4", "pods", "10")},
		{"units compare by value", rl("memory", "1Gi"), rl("memory", "1000Mi"), rl("memory", "1000Mi")},
		{"empty", nil, nil, rl()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := MinHard(c.a, c.b)
			if !resourceListEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			if !resourceListEqual(MinHard(c.b, c.a), got) {
				t.Fatal("not symmetric")
			}
		})
	}
}

func TestIntersectLimits(t *testing.T) {
	container := func(max, min, def, defReq, ratio corev1.ResourceList) corev1.LimitRangeItem {
		return corev1.LimitRangeItem{Type: corev1.LimitTypeContainer, Max: max, Min: min, Default: def, DefaultRequest: defReq, MaxLimitRequestRatio: ratio}
	}
	pod := corev1.LimitRangeItem{Type: corev1.LimitTypePod, Max: rl("cpu", "8")}
	cases := []struct {
		name   string
		a, b   []corev1.LimitRangeItem
		want   []corev1.LimitRangeItem
		wantOK bool
	}{
		{name: "max smaller, min larger",
			a:      []corev1.LimitRangeItem{container(rl("cpu", "4", "memory", "4Gi"), rl("cpu", "100m"), nil, nil, nil)},
			b:      []corev1.LimitRangeItem{container(rl("cpu", "2"), rl("cpu", "200m", "memory", "64Mi"), nil, nil, nil)},
			want:   []corev1.LimitRangeItem{container(rl("cpu", "2", "memory", "4Gi"), rl("cpu", "200m", "memory", "64Mi"), nil, nil, nil)},
			wantOK: true},
		{name: "defaults from the new side, clamped into the range",
			a:      []corev1.LimitRangeItem{container(rl("cpu", "1"), nil, rl("cpu", "500m"), rl("cpu", "100m"), nil)},
			b:      []corev1.LimitRangeItem{container(rl("cpu", "2"), nil, rl("cpu", "2"), rl("cpu", "1500m"), nil)},
			want:   []corev1.LimitRangeItem{container(rl("cpu", "1"), nil, rl("cpu", "1"), rl("cpu", "1"), nil)},
			wantOK: true},
		{name: "types only on one side are kept",
			a:      []corev1.LimitRangeItem{pod},
			b:      []corev1.LimitRangeItem{container(rl("cpu", "1"), nil, nil, nil, nil)},
			want:   []corev1.LimitRangeItem{pod, container(rl("cpu", "1"), nil, nil, nil, nil)},
			wantOK: true},
		{name: "ratio takes the smaller",
			a:      []corev1.LimitRangeItem{container(nil, nil, nil, nil, rl("cpu", "4"))},
			b:      []corev1.LimitRangeItem{container(nil, nil, nil, nil, rl("cpu", "2"))},
			want:   []corev1.LimitRangeItem{container(nil, nil, nil, nil, rl("cpu", "2"))},
			wantOK: true},
		{name: "empty intersection",
			a: []corev1.LimitRangeItem{container(rl("cpu", "1"), nil, nil, nil, nil)},
			b: []corev1.LimitRangeItem{container(nil, rl("cpu", "2"), nil, nil, nil)}},
		{name: "ratio above max/min",
			a: []corev1.LimitRangeItem{container(rl("cpu", "2"), nil, nil, nil, rl("cpu", "4"))},
			b: []corev1.LimitRangeItem{container(nil, rl("cpu", "1"), nil, nil, nil)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := IntersectLimits(c.a, c.b)
			if ok != c.wantOK {
				t.Fatalf("ok = %v, want %v (got %+v)", ok, c.wantOK, got)
			}
			if ok && !limitsEqual(got, c.want) {
				t.Fatalf("got %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestStricterPSA(t *testing.T) {
	l := func(v string) map[string]string {
		if v == "" {
			return nil
		}
		return map[string]string{labelPSAEnforce: v}
	}
	cases := []struct {
		prev, next string
		want       bool
	}{
		{"baseline", "restricted", true},
		{"", "baseline", true},
		{"privileged", "baseline", true},
		{"restricted", "baseline", false},
		{"baseline", "baseline", false},
		{"baseline", "", false},
		{"bogus", "restricted", false},
		{"baseline", "bogus", false},
	}
	for _, c := range cases {
		if got := stricterPSA(l(c.prev), l(c.next)); got != c.want {
			t.Errorf("stricterPSA(%q → %q) = %v, want %v", c.prev, c.next, got, c.want)
		}
	}
}
