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

package journal_test

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostagent/journal"
)

// TestJournaldMirror 用一个假的 journald 套接字收数据报，核对字段；套接字不在时本地审计照常。
func TestJournaldMirror(t *testing.T) {
	// unix 套接字路径有长度上限（macOS 104 字节），不用 t.TempDir 的长路径。
	sockDir, err := os.MkdirTemp("", "jd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s")
	l, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	m := &journal.JournaldMirror{Socket: sock}
	defer func() { _ = m.Close() }()
	j := open(t, t.TempDir(), journal.Options{Mirror: m})
	cp, err := j.Append(journal.EventReject, journal.Reject{Op: journal.Op{Sequence: 9, Type: "Bootstrap"}, Reason: "Stale"})
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64<<10)
	_ = l.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := l.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{}
	for _, ln := range strings.Split(strings.TrimSuffix(string(buf[:n]), "\n"), "\n") {
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			t.Fatalf("不是 KEY=VALUE：%q", ln)
		}
		fields[k] = v
	}
	if fields["SYSLOG_IDENTIFIER"] != "matr-hostagent" || fields["PRIORITY"] != "6" || fields["MATR_JOURNAL_SEQ"] != "1" ||
		fields["MATR_JOURNAL_EVENT"] != "reject" || fields["MATR_JOURNAL_HASH"] != cp.Hash ||
		!strings.HasPrefix(fields["MESSAGE"], `{"seq":1,`) || !strings.Contains(fields["MESSAGE"], `"reason":"Stale"`) {
		t.Fatalf("字段不对：%v", fields)
	}

	// journald 不在：只报给 OnError，本地审计照常。
	var mirrorErrs int
	gone := &journal.JournaldMirror{Socket: filepath.Join(sockDir, "missing"), OnError: func(error) { mirrorErrs++ }}
	j2 := open(t, t.TempDir(), journal.Options{Mirror: gone})
	if _, err := j2.Append(journal.EventAdmin, nil); err != nil {
		t.Fatalf("journald 不在时本地审计应照常：%v", err)
	}
	if mirrorErrs != 1 {
		t.Fatalf("OnError 被调用 %d 次，应为 1", mirrorErrs)
	}
}
