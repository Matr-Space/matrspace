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

package host

import "testing"

func TestProviderIDRoundTrip(t *testing.T) {
	const id = "3f0c8a8e-2b7d-4c55-9a51-0d6c1c7b9e10"
	pid := ProviderID(id)
	if pid != "matr-host://"+id {
		t.Fatalf("ProviderID = %q", pid)
	}
	got, err := HostIDFromProviderID(pid)
	if err != nil || got != id {
		t.Fatalf("HostIDFromProviderID(%q) = %q, %v", pid, got, err)
	}
	for _, bad := range []string{"", "matr-host://", "aws:///i-123", "matr-host://a/b"} {
		if _, err := HostIDFromProviderID(bad); err == nil {
			t.Errorf("%q 不是本 provider 的 providerID，应当报错", bad)
		}
	}
}
