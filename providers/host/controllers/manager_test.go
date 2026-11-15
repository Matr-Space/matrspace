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

package controllers

import (
	"flag"
	"testing"
)

func TestOptionsBindFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := DefaultOptions()
	opts.BindFlags(fs)
	if err := fs.Parse([]string{"--leader-elect", "--health-probe-bind-address=:9081"}); err != nil {
		t.Fatal(err)
	}
	if !opts.LeaderElection || opts.HealthProbeBindAddress != ":9081" {
		t.Fatalf("参数没有生效：%+v", opts)
	}
	if opts.MetricsBindAddress != DefaultMetricsBindAddress || opts.LeaderElectionID != DefaultLeaderElectionID {
		t.Fatalf("默认值不对：%+v", opts)
	}
}
